import { useEffect, useRef, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import RttChart from '../components/RttChart'
import type { ConnType, PhaseName } from '../lib/api'
import { defaultLoadFor, formatMs, formatPct } from '../lib/format'
import { runTest, type Progress } from '../lib/runTest'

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
// the server's own numbers. Ping and spikes use the idle phase, like the
// result. Probes sent in the last round trip are not counted as lost yet.
function liveStats(p: Progress) {
  const idle = p.points.filter((pt) => pt.phase === 'idle').map((pt) => pt.rtt)
  const med = median(idle)
  const spikes = Number.isNaN(med) ? 0 : idle.filter((r) => r > med + SPIKE_MS).length
  const finished = p.total > 0 && p.done >= p.total
  const inFlight = finished ? 0 : Math.min(p.done, Number.isNaN(med) ? 1 : Math.ceil(med / PROBE_INTERVAL_MS) + 1)
  const settled = p.done - inFlight
  const loss = settled > 0 ? (Math.max(0, settled - p.points.length) / settled) * 100 : 0
  const loaded = p.phase === 'idle' ? NaN : median(p.points.filter((pt) => pt.phase === p.phase).map((pt) => pt.rtt))
  return { median: med, spikes, loss, loaded }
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
  const abortRef = useRef<AbortController | null>(null)

  // Leaving the page stops a running test and its load.
  useEffect(() => () => abortRef.current?.abort(), [])

  const running = status.kind === 'running'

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
    const out = await runTest(conn, load, setProgress, { signal: ctrl.signal })
    if (ctrl.signal.aborted) return
    abortRef.current = null
    if (out.kind === 'done') navigate(`/r/${out.testId}`)
    else if (out.kind === 'udp-blocked') setStatus({ kind: 'udp-blocked' })
    else setStatus({ kind: 'error', message: out.message })
  }

  const stats = progress ? liveStats(progress) : null

  return (
    <main className="page test-page">
      <h1>How's your connection to Mumbai, where Indian game servers are?</h1>
      <p className="lede">A 30-second test of ping, jitter and packet loss over UDP, the way games talk.</p>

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
          <strong>Busy-line test:</strong> checks lag while your line is busy (adds 20 s, uses ~50–300 MB)
        </span>
      </label>

      <button type="button" className="start" disabled={!conn || running} onClick={start}>
        Start test
      </button>

      {status.kind === 'udp-blocked' && (
        <p className="notice" role="alert">
          {UDP_BLOCKED}
        </p>
      )}
      {status.kind === 'error' && (
        <p className="notice is-error" role="alert">
          {status.message}
        </p>
      )}

      {running && (
        <section className="live" aria-live="polite">
          <div className="live-head">
            <span className={`phase phase-${progress?.phase ?? 'idle'}`}>
              {progress ? PHASE_LABEL[progress.phase] : 'Connecting to Mumbai…'}
            </span>
            {progress && progress.total > 0 && (
              <progress max={progress.total} value={progress.done} aria-label="Test progress" />
            )}
          </div>
          <RttChart points={progress?.points ?? []} total={progress?.total ?? 0} />
          {stats && (
            <dl className="stats">
              <div>
                <dt>Median ping</dt>
                <dd>{Number.isNaN(stats.median) ? '–' : formatMs(stats.median)}</dd>
              </div>
              <div>
                <dt>Loss so far</dt>
                <dd>{formatPct(stats.loss)}</dd>
              </div>
              <div>
                <dt>Spikes</dt>
                <dd>{stats.spikes}</dd>
              </div>
              {!Number.isNaN(stats.loaded) && (
                <div>
                  <dt>Ping under load</dt>
                  <dd>{formatMs(stats.loaded)}</dd>
                </div>
              )}
            </dl>
          )}
        </section>
      )}
    </main>
  )
}
