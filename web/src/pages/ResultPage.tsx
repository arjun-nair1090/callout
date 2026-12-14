import { useEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import GradeBadge from '../components/GradeBadge'
import { ApiError, getTest } from '../lib/api'
import type { ConnType, LoadResult, LoadSkip, TestResult } from '../lib/api'
import { formatMs, formatPct } from '../lib/format'

const CONN_LABEL: Record<ConnType, string> = { wifi: 'Wi-Fi', cable: 'Cable', mobile: 'Mobile data' }

const dateFmt = new Intl.DateTimeFormat('en-IN', {
  timeZone: 'Asia/Kolkata',
  day: 'numeric',
  month: 'short',
  year: 'numeric',
  hour: 'numeric',
  minute: '2-digit',
  hour12: true,
})

function formatWhen(iso: string): string {
  const d = new Date(iso)
  return Number.isNaN(d.getTime()) ? '' : `${dateFmt.format(d)} IST`
}

const SKIP_TEXT: Record<Exclude<LoadSkip, '' | 'off'>, string> = {
  busy: "Skipped: the server was running someone else's busy-line test. Try again in a minute.",
  budget: 'Paused for the rest of this month (free bandwidth budget used up).',
  disabled: 'Not available right now.',
}

function Bars({ idle, load }: { idle: number; load: LoadResult }) {
  const rows = [
    { key: 'idle', label: 'Idle', ms: idle },
    { key: 'download', label: 'While downloading', ms: load.downMedianMs },
    { key: 'upload', label: 'While uploading', ms: load.upMedianMs },
  ]
  const max = Math.max(...rows.map((r) => r.ms), 1)
  return (
    <ul className="load-bars">
      {rows.map((r) => (
        <li key={r.key}>
          <span className="load-bar-label">{r.label}</span>
          <span className="load-bar-track">
            <span className={`load-bar-fill rtt-${r.key}`} style={{ width: `${(r.ms / max) * 100}%` }} />
          </span>
          <span className="load-bar-value">{formatMs(r.ms)}</span>
        </li>
      ))}
    </ul>
  )
}

function LagUnderLoad({ t }: { t: TestResult }) {
  const { load } = t
  return (
    <section className="result-section">
      <h2>Lag under load</h2>
      {load ? (
        <>
          <GradeBadge grade={load.grade} />
          <Bars idle={t.medianMs} load={load} />
          {(load.downLossPct > 0 || load.upLossPct > 0) && (
            <p>
              Loss under load: {formatPct(load.downLossPct)} downloading, {formatPct(load.upLossPct)} uploading
            </p>
          )}
          <p className="lede">
            ~{Math.round(load.downMbps)} Mbps down · ~{Math.round(load.upMbps)} Mbps up
          </p>
        </>
      ) : t.loadSkip === 'off' ? (
        <p>
          Busy-line test was off. <Link to={`/?conn=${t.connType}&load=1`}>Run again with it</Link>
        </p>
      ) : t.loadSkip === '' ? (
        <p>No busy-line result for this test.</p>
      ) : (
        SKIP_TEXT[t.loadSkip] && <p>{SKIP_TEXT[t.loadSkip]}</p>
      )}
    </section>
  )
}

type State = { status: 'loading' } | { status: 'notfound' } | { status: 'error'; message: string } | { status: 'ok'; t: TestResult }

// Keyed by id so a different test never shows another test's numbers.
export default function ResultPage() {
  const { id = '' } = useParams()
  return <ResultView key={id} id={id} />
}

type CopyState = 'idle' | 'copied' | 'failed'

function ResultView({ id }: { id: string }) {
  const [state, setState] = useState<State>({ status: 'loading' })
  const [copy, setCopy] = useState<CopyState>('idle')

  useEffect(() => {
    if (copy === 'idle') return
    const timer = setTimeout(() => setCopy('idle'), 2000)
    return () => clearTimeout(timer)
  }, [copy])

  useEffect(() => {
    const ctrl = new AbortController()
    getTest(id, undefined, undefined, ctrl.signal).then(
      (t) => setState({ status: 'ok', t }),
      (e: unknown) => {
        if (ctrl.signal.aborted) return
        if (e instanceof ApiError && e.status === 404) setState({ status: 'notfound' })
        else setState({ status: 'error', message: e instanceof ApiError ? e.message : "Couldn't reach the server. Try again." })
      },
    )
    return () => ctrl.abort()
  }, [id])

  async function copyLink() {
    try {
      await navigator.clipboard.writeText(location.href)
      setCopy('copied')
    } catch {
      setCopy('failed')
    }
  }

  if (state.status === 'loading') {
    return (
      <main className="page">
        <p className="lede">Loading…</p>
      </main>
    )
  }
  if (state.status === 'notfound') {
    return (
      <main className="page">
        <h1>This test doesn't exist.</h1>
        <p className="lede">
          <Link to="/">Run a test</Link>
        </p>
      </main>
    )
  }
  if (state.status === 'error') {
    return (
      <main className="page">
        <p className="notice is-error" role="alert">
          {state.message}
        </p>
      </main>
    )
  }

  const t = state.t
  return (
    <main className="page">
      <h1>
        {[t.isp, t.state, CONN_LABEL[t.connType], formatWhen(t.createdAt)].filter(Boolean).join(' · ')}
      </h1>

      <dl className="stats big-stats">
        <div>
          <dt>Loss</dt>
          <dd>{formatPct(t.lossPct)}</dd>
        </div>
        <div>
          <dt>Median ping</dt>
          <dd>{formatMs(t.medianMs)}</dd>
        </div>
        <div>
          <dt>Jitter</dt>
          <dd>{formatMs(t.jitterMs)}</dd>
        </div>
        <div>
          <dt>Spikes</dt>
          <dd>{t.spikes}</dd>
        </div>
      </dl>

      <LagUnderLoad t={t} />

      <p className="peer-line">
        {t.peer.enough
          ? `Others on ${t.isp} in ${t.state}, last 24 h: loss ${formatPct(t.peer.lossPct)}, ping ${formatMs(t.peer.medianMs)} (${t.peer.tests} tests)`
          : `Not enough tests on ${t.isp} in ${t.state} yet to compare.`}
      </p>

      {!t.onMap && (
        <p className="notice">
          We couldn't place this test on the map (no Indian state found for your connection), but your numbers above are
          real.
        </p>
      )}

      <p className="verdict">{t.verdict.text}</p>

      <div className="result-actions">
        <button type="button" className="start" onClick={copyLink}>
          {copy === 'copied' ? 'Copied' : 'Copy link to send your ISP'}
        </button>
        {copy === 'failed' && <span role="status">Couldn't copy. Copy the link from your address bar.</span>}
        <Link to="/">Run another test</Link>
      </div>
    </main>
  )
}
