import { useEffect, useRef, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import RttChart from '../components/RttChart'
import type { ConnType, PhaseName } from '../lib/api'
import { bandOf, bandVar, bandWord } from '../lib/bands'
import type { Metric } from '../lib/bands'
import { defaultLoadFor, formatMs, formatPct } from '../lib/format'
import { PHASE_NAME } from '../lib/phases'
import type { PlanStep } from '../lib/phases'
import { runTest, type Progress, type TestOutcome } from '../lib/runTest'

const CONN_OPTIONS: { value: ConnType; label: string; hint: string }[] = [
  { value: 'wifi', label: 'Wi-Fi', hint: 'Wireless to your router' },
  { value: 'cable', label: 'Cable', hint: 'Ethernet into the router' },
  { value: 'mobile', label: 'Mobile data', hint: '4G or 5G' },
]

const PHASE_LABEL: Record<PhaseName, string> = {
  idle: 'Measuring idle ping',
  download: 'Loading download',
  upload: 'Loading upload',
}

const UDP_BLOCKED =
  'UDP is blocked on this network (common on college and office Wi-Fi). Games will struggle here too. Try mobile data or another network.'

const PROBE_INTERVAL_MS = 50
const SPIKE_MS = 50
// Probes in the idle phase, and warm-up probes at the start of each loaded
// phase that the server leaves out of its numbers (server probe.DefaultConfig).
const IDLE_PROBES = 600
const LOAD_WARMUP = 20

const MSG_START_FAILED = 'Something went wrong starting the test. Try again.'
const MSG_KEEP_OPEN = 'Keep this tab open until the test finishes.'

// The abort reason when the tab is hidden mid-test. Browsers throttle or stop
// a hidden tab, so its unanswered probes would read as packet loss; the test
// is stopped instead, which closes the connection so nothing is stored.
const HIDDEN = 'hidden'

type Status = { kind: 'ready' } | { kind: 'running' } | { kind: 'udp-blocked' } | { kind: 'error'; message: string }

function parseConn(v: string | null): ConnType | null {
  return v === 'wifi' || v === 'cable' || v === 'mobile' ? v : null
}

function median(xs: number[]): number {
  if (xs.length === 0) return NaN
  const s = [...xs].sort((a, b) => a - b)
  const m = s.length >> 1
  return s.length % 2 ? s[m] : (s[m - 1] + s[m]) / 2
}

// liveStats is a rough running summary for the page; the result page shows
// the server's own numbers. Ping, loss and spikes use the idle phase only,
// like the result.
function liveStats(p: Progress) {
  const idle = p.points.filter((pt) => pt.phase === 'idle').map((pt) => pt.rtt)
  const med = median(idle)
  const spikes = Number.isNaN(med) ? 0 : idle.filter((r) => r > med + SPIKE_MS).length
  // Probes sent in the last round trip may still be answered, so they don't
  // count as lost yet. Only an idle-only test's final report settles them:
  // once a loaded phase starts, late idle echoes are labelled with that phase
  // (see runTest), so the loss stays at its end-of-idle estimate.
  const idleSent = Math.min(p.done, IDLE_PROBES)
  const settledAll = p.total > 0 && p.total <= IDLE_PROBES && p.done >= p.total
  const inFlight = settledAll
    ? 0
    : Math.min(idleSent, Number.isNaN(med) ? 1 : Math.ceil(med / PROBE_INTERVAL_MS) + 1)
  const settled = idleSent - inFlight
  const loss = settled > 0 ? (Math.max(0, settled - idle.length) / settled) * 100 : 0
  const loaded =
    p.phase === 'idle'
      ? NaN
      : median(
          p.points
            .filter((pt) => pt.phase === p.phase)
            .slice(LOAD_WARMUP)
            .map((pt) => pt.rtt),
        )
  return { median: med, spikes, loss, loaded }
}

// plan lays out the test's phases from its probe total: idle first, then
// download and upload when the busy-line phase runs.
function plan(total: number): PlanStep[] {
  if (total <= IDLE_PROBES) return [{ phase: 'idle', probes: total }]
  const loaded = (total - IDLE_PROBES) / 2
  return [
    { phase: 'idle', probes: IDLE_PROBES },
    { phase: 'download', probes: loaded },
    { phase: 'upload', probes: loaded },
  ]
}

// LiveStat is one running readout, marked with its band in colour and words
// once there is a value.
function LiveStat({ label, text, metric, value, className = '' }: {
  label: string
  text: string
  metric?: Metric
  value?: number
  className?: string
}) {
  const b = metric && value !== undefined && !Number.isNaN(value) ? bandOf(metric, value) : null
  return (
    <div className={`${b ? 'band-stat ' : ''}${className}`} data-band={b ?? undefined} style={b ? bandVar(b) : undefined}>
      <dt>{label}</dt>
      <dd>
        <span className="num">{text}</span>
        {b && metric && <span className="band-word">{bandWord(metric, b)}</span>}
      </dd>
    </div>
  )
}

// PhaseSteps shows the planned phases. Steps from `ran` on were skipped
// (the busy-line was refused mid-test); `current` is -1 once all have run.
function PhaseSteps({ steps, current, ran }: { steps: PlanStep[]; current: number; ran: number }) {
  return (
    <ol className="phase-steps" aria-label="Test phases">
      {steps.map((s, i) => {
        const skipped = i >= ran
        const state = skipped ? ' is-skipped' : i < current || current < 0 ? ' is-done' : ''
        return (
          <li
            key={s.phase}
            className={`phase-step phase-${s.phase}${state}`}
            aria-current={i === current ? 'step' : undefined}
          >
            <span className="phase-step-name">{PHASE_NAME[s.phase]}</span>
            <span className="phase-step-time num">
              {skipped ? 'Skipped' : `${Math.round((s.probes * PROBE_INTERVAL_MS) / 1000)} s`}
            </span>
          </li>
        )
      })}
    </ol>
  )
}

export default function TestPage() {
  const navigate = useNavigate()
  const [params] = useSearchParams()
  const [conn, setConn] = useState<ConnType | null>(() => parseConn(params.get('conn')))
  // An explicit ?load= counts as the user's choice.
  const [loadTouched, setLoadTouched] = useState(() => params.get('load') === '1' || params.get('load') === '0')
  const [load, setLoad] = useState(() => {
    const p = params.get('load')
    if (p === '1' || p === '0') return p === '1'
    const c = parseConn(params.get('conn'))
    return c ? defaultLoadFor(c) : false
  })
  const [status, setStatus] = useState<Status>({ kind: 'ready' })
  const [progress, setProgress] = useState<Progress | null>(null)
  // The largest probe total reported: the plan as first announced. A smaller
  // total later means the server skipped the busy-line phases.
  const [plannedTotal, setPlannedTotal] = useState(0)
  const abortRef = useRef<AbortController | null>(null)

  // Leaving the page stops a running test and its load.
  useEffect(() => () => abortRef.current?.abort(), [])

  const running = status.kind === 'running'

  // Hiding the tab (switching apps on a phone) stops a running test.
  useEffect(() => {
    if (!running) return
    const onVisibility = () => {
      if (document.visibilityState === 'hidden') abortRef.current?.abort(HIDDEN)
    }
    document.addEventListener('visibilitychange', onVisibility)
    return () => document.removeEventListener('visibilitychange', onVisibility)
  }, [running])

  const pickConn = (c: ConnType) => {
    setConn(c)
    if (!loadTouched) setLoad(defaultLoadFor(c))
  }

  const start = async () => {
    if (!conn || running) return
    const ctrl = new AbortController()
    abortRef.current = ctrl
    setStatus({ kind: 'running' })
    setProgress(null)
    setPlannedTotal(0)
    const onProgress = (p: Progress) => {
      setProgress(p)
      setPlannedTotal((t) => Math.max(t, p.total))
    }
    let out: TestOutcome
    try {
      out = await runTest(conn, load, onProgress, { signal: ctrl.signal })
    } catch {
      out = { kind: 'error', message: MSG_START_FAILED }
    }
    if (ctrl.signal.aborted && ctrl.signal.reason === HIDDEN) {
      abortRef.current = null
      setStatus({ kind: 'error', message: MSG_KEEP_OPEN })
      return
    }
    if (ctrl.signal.aborted) return
    abortRef.current = null
    if (out.kind === 'done') navigate(`/r/${out.testId}`)
    else if (out.kind === 'udp-blocked') setStatus({ kind: 'udp-blocked' })
    else setStatus({ kind: 'error', message: out.message })
  }

  const stats = progress ? liveStats(progress) : null
  const steps = progress && progress.total > 0 ? plan(plannedTotal) : []
  // The phases that run: fewer than planned once the server cut the total.
  const runSteps = progress && progress.total > 0 ? plan(progress.total) : []
  const phase = progress?.phase ?? 'idle'
  // After a cut, the phases that ran are all done once every probe is sent.
  const finishedEarly = runSteps.length < steps.length && progress !== null && progress.done >= progress.total

  return (
    <main className="page test-page">
      <h1>How's your connection to Mumbai, where Indian game servers are?</h1>
      <p className="lede">
        A 30-second test (50 seconds with the busy-line check) of ping, jitter and packet loss over UDP, the way
        games talk.
      </p>

      <fieldset className="conn-picker" disabled={running}>
        <legend>How is this device connected?</legend>
        <div className="conn-cards">
          {CONN_OPTIONS.map((o) => (
            <label key={o.value} className={`conn-card${conn === o.value ? ' is-selected' : ''}`}>
              <input
                type="radio"
                name="conn"
                value={o.value}
                checked={conn === o.value}
                onChange={() => pickConn(o.value)}
              />
              <span className="conn-label">{o.label}</span>
              <span className="conn-hint">{o.hint}</span>
            </label>
          ))}
        </div>
      </fieldset>

      <label className="busy-line">
        <input
          type="checkbox"
          checked={load}
          disabled={running}
          onChange={(e) => {
            setLoad(e.target.checked)
            setLoadTouched(true)
          }}
        />
        <span>
          <strong>Busy-line test:</strong> checks lag while your line is busy (adds 20 s, uses up to ~1 GB or more on fast fibre)
        </span>
      </label>

      <button type="button" className="start" disabled={!conn || running} onClick={start}>
        Start test
      </button>
      <p className="start-note">Keep this tab open while it runs. Switching away stops the test.</p>

      {status.kind === 'udp-blocked' && (
        <p className="notice is-warn" role="alert">
          {UDP_BLOCKED}
        </p>
      )}
      {status.kind === 'error' && (
        <p className="notice is-error" role="alert">
          {status.message}
        </p>
      )}

      {running && (
        <section className={`live hud phase-${phase}`} aria-live="polite">
          <div className="live-head">
            <span className={`phase phase-${phase}`}>
              <span className="live-dot" aria-hidden="true" />
              {progress ? PHASE_LABEL[progress.phase] : 'Connecting to Mumbai…'}
            </span>
            {progress && progress.total > 0 && (
              <progress max={progress.total} value={progress.done} aria-label="Test progress" />
            )}
          </div>
          {steps.length > 0 && (
            <PhaseSteps
              steps={steps}
              ran={runSteps.length}
              current={finishedEarly ? -1 : Math.max(0, steps.findIndex((s) => s.phase === phase))}
            />
          )}
          {stats && (
            <dl className="stats live-stats">
              <LiveStat
                className="live-ping"
                label="Median ping"
                text={Number.isNaN(stats.median) ? '–' : formatMs(stats.median)}
                metric="ping"
                value={stats.median}
              />
              <LiveStat label="Loss so far" text={formatPct(stats.loss)} metric="loss" value={stats.loss} />
              <LiveStat label="Spikes" text={String(stats.spikes)} />
              {!Number.isNaN(stats.loaded) && <LiveStat label="Ping under load" text={formatMs(stats.loaded)} />}
            </dl>
          )}
          <RttChart points={progress?.points ?? []} total={progress?.total ?? 0} plan={runSteps} />
        </section>
      )}
    </main>
  )
}
