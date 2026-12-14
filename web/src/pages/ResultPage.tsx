import { Fragment, useEffect, useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import GradeBadge from '../components/GradeBadge'
import { ApiError, getTest } from '../lib/api'
import type { ConnType, LoadResult, LoadSkip, TestResult } from '../lib/api'
import { DATA_BANDS, METRIC_LABEL, bandOf, bandVar, bandWord, gradeBand } from '../lib/bands'
import type { Band, Metric } from '../lib/bands'
import { formatBloat, formatMs, formatPct } from '../lib/format'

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

// The ISP name the server stores when it can't tell the ISP.
const UNKNOWN_ISP = 'Unknown ISP'

// hasPeerGroup reports whether the test is compared with others: it needs an
// Indian state and a known ISP.
function hasPeerGroup(t: TestResult): boolean {
  return t.onMap && t.state !== '' && t.isp !== '' && t.isp !== UNKNOWN_ISP
}

// peerGroup names who the test is compared with: the same ISP on the same
// class of connection, mobile data or broadband (Wi-Fi and cable).
function peerGroup(t: TestResult): string {
  return `${t.isp} ${t.connType === 'mobile' ? 'mobile' : 'broadband'}`
}

// BandStat is one headline number, marked with its band in colour and words.
function BandStat({ label, text, metric, value }: { label: string; text: string; metric: Metric; value: number }) {
  const b = bandOf(metric, value)
  return (
    <div className="band-stat" data-band={b} style={bandVar(b)}>
      <dt>{label}</dt>
      <dd>
        <span className="num">{text}</span>
        <span className="band-word">{bandWord(metric, b)}</span>
      </dd>
    </div>
  )
}

// Bars compares idle and loaded ping on one scale. Idle is banded as ping;
// each loaded bar by the lag the load adds, like the grade.
function Bars({ idle, load }: { idle: number; load: LoadResult }) {
  const rows = [
    { key: 'idle', label: 'Idle', ms: idle, band: bandOf('ping', idle) },
    { key: 'download', label: 'While downloading', ms: load.downMedianMs, band: bandOf('bloat', load.downMedianMs - idle) },
    { key: 'upload', label: 'While uploading', ms: load.upMedianMs, band: bandOf('bloat', load.upMedianMs - idle) },
  ]
  const max = Math.max(...rows.map((r) => r.ms), 1)
  return (
    <ul className="load-bars">
      {rows.map((r) => (
        <li key={r.key} data-band={r.band} style={bandVar(r.band)}>
          <span className="load-bar-label">{r.label}</span>
          <span className="load-bar-track">
            <span className="load-bar-fill" style={{ width: `${(r.ms / max) * 100}%` }} />
          </span>
          <span className="load-bar-value num">{formatMs(r.ms)}</span>
        </li>
      ))}
    </ul>
  )
}

// heroBand is what the result leads with: the lag-under-load grade, or
// without one, the worse of loss and ping.
function heroBand(t: TestResult): { band: Band; metric: Metric | null } {
  if (t.load) return { band: gradeBand(t.load.grade), metric: null }
  const loss = bandOf('loss', t.lossPct)
  const ping = bandOf('ping', t.medianMs)
  return DATA_BANDS.indexOf(loss) >= DATA_BANDS.indexOf(ping)
    ? { band: loss, metric: 'loss' }
    : { band: ping, metric: 'ping' }
}

function HeroPlate({ t }: { t: TestResult }) {
  if (t.load) {
    return (
      <div className="hero-plate">
        <GradeBadge grade={t.load.grade} />
        <span className="plate-caption num">{formatBloat(t.load.bloatMs)} under load</span>
      </div>
    )
  }
  const { band: b, metric } = heroBand(t)
  const m = metric ?? 'loss'
  return (
    <div className="hero-plate">
      <span className="plate plate-word" role="img" data-band={b} style={bandVar(b)} aria-label={`${METRIC_LABEL[m]}: ${bandWord(m, b)}`}>
        {bandWord(m, b)}
      </span>
      <span className="plate-caption">{METRIC_LABEL[m]}</span>
    </div>
  )
}

function LagUnderLoad({ t }: { t: TestResult }) {
  const { load } = t
  return (
    <section className="result-section hud load-section">
      <h2>Lag under load</h2>
      {load ? (
        <>
          <Bars idle={t.medianMs} load={load} />
          {(load.downLossPct > 0 || load.upLossPct > 0) && (
            <p className="load-loss">
              Loss under load: {formatPct(load.downLossPct)} downloading, {formatPct(load.upLossPct)} uploading
            </p>
          )}
          <p className="secondary">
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
  const hero = heroBand(t).band
  return (
    <main className="page page-wide result-page">
      <div className="result-grid">
        <div className="result-main">
          <section className="hero hud" data-band={hero} style={bandVar(hero)}>
            <HeroPlate t={t} />
            <div className="hero-body">
              <p className="verdict">{t.verdict.text}</p>
              <h1>
                {/* Each part wraps as a whole, so "Wi-Fi" never splits at its hyphen. */}
                {[t.isp, t.state, CONN_LABEL[t.connType], formatWhen(t.createdAt)].filter(Boolean).map((part, i) => (
                  <Fragment key={i}>
                    {i > 0 && ' · '}
                    <span className="nowrap">{part}</span>
                  </Fragment>
                ))}
              </h1>
              <div className="result-actions">
                <button type="button" className="start" onClick={copyLink}>
                  {copy === 'copied' ? 'Copied' : 'Copy link to send your ISP'}
                </button>
                {copy === 'failed' && <span role="status">Couldn't copy. Copy the link from your address bar.</span>}
                <Link to="/">Run another test</Link>
              </div>
            </div>
          </section>

          <dl className="stats big-stats hud">
            <BandStat label="Loss" text={formatPct(t.lossPct)} metric="loss" value={t.lossPct} />
            <BandStat label="Median ping" text={formatMs(t.medianMs)} metric="ping" value={t.medianMs} />
            <div className="minor-stat">
              <dt>Jitter</dt>
              <dd>
                <span className="num">{formatMs(t.jitterMs)}</span>
              </dd>
            </div>
            <div className="minor-stat">
              <dt>Spikes</dt>
              <dd>
                <span className="num">{t.spikes}</span>
              </dd>
            </div>
          </dl>

          {hasPeerGroup(t) && (
            <p className="peer-line">
              {t.peer.enough
                ? `Others on ${peerGroup(t)} in ${t.state}, in the 24 h before this test: loss ${formatPct(t.peer.lossPct)}, ping ${formatMs(t.peer.medianMs)} (${t.peer.tests} tests)`
                : `Not enough tests on ${peerGroup(t)} in ${t.state} yet to compare.`}
            </p>
          )}

          {!t.onMap && (
            <p className="notice">
              We couldn't place this test on the map (no Indian state found for your connection), but your numbers
              above are real.
            </p>
          )}
        </div>

        <LagUnderLoad t={t} />
      </div>
    </main>
  )
}
