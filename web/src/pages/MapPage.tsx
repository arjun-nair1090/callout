import { useEffect, useMemo, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import IndiaMap from '../components/IndiaMap'
import StatePanel from '../components/StatePanel'
import { getMap } from '../lib/api'
import type { ConnType, MapCell, MapWindow } from '../lib/api'
import { BAND_COLORS, DATA_BANDS, METRIC_LABEL, METRIC_LEGEND, NODATA_LABEL, band, metricText } from '../lib/bands'
import type { Band, Metric } from '../lib/bands'
import { STATES } from '../lib/states'

const METRICS: Metric[] = ['loss', 'ping', 'bloat']
const NO_CELLS: MapCell[] = []
const STATE_OPTIONS = [...STATES].sort((a, b) => a.localeCompare(b))

type Loaded = { key: string; cells: MapCell[] } | { key: string; error: true }

function Legend({ metric }: { metric: Metric }) {
  const items: [Band, string][] = [
    ...DATA_BANDS.map((b, i): [Band, string] => [b, METRIC_LEGEND[metric][i]]),
    ['nodata', NODATA_LABEL],
  ]
  return (
    <ul className="legend" aria-label={`Legend: ${METRIC_LABEL[metric]}`}>
      {items.map(([b, label]) => (
        <li key={b}>
          <span className="legend-swatch" style={{ backgroundColor: BAND_COLORS[b] }} aria-hidden="true" />
          {label}
        </li>
      ))}
    </ul>
  )
}

export default function MapPage() {
  const [metric, setMetric] = useState<Metric>('loss')
  // Seven days by default: early on, 24 hours rarely has enough tests to
  // colour a state.
  const [timeWindow, setTimeWindow] = useState<MapWindow>('7d')
  const [conn, setConn] = useState<ConnType | ''>('')
  const [isp, setIsp] = useState('')
  const [selected, setSelected] = useState<string | null>(null)
  const [hovered, setHovered] = useState<string | null>(null)
  const [loaded, setLoaded] = useState<Loaded | null>(null)
  const stateSelect = useRef<HTMLSelectElement>(null)

  const key = `${timeWindow}|${conn}`
  useEffect(() => {
    const ctrl = new AbortController()
    getMap({ window: timeWindow, conn }, undefined, undefined, ctrl.signal).then(
      (r) => setLoaded({ key, cells: r.cells }),
      () => {
        if (!ctrl.signal.aborted) setLoaded({ key, error: true })
      },
    )
    return () => ctrl.abort()
  }, [key, timeWindow, conn])

  // Keep showing the previous data, marked as updating, while a new filter loads.
  const cells = loaded && 'cells' in loaded ? loaded.cells : NO_CELLS
  const failed = loaded?.key === key && 'error' in loaded
  const pending = loaded?.key !== key
  const updating = pending && loaded !== null

  const isps = useMemo(() => {
    const names = new Set(cells.filter((c) => c.isp !== '').map((c) => c.isp))
    if (isp) names.add(isp)
    return [...names].sort((a, b) => a.localeCompare(b))
  }, [cells, isp])

  // The cell that colours each state: its total, or the chosen ISP's cell.
  const shown = useMemo(() => {
    const m = new Map<string, MapCell>()
    for (const c of cells) if (c.isp === isp) m.set(c.state, c)
    return m
  }, [cells, isp])

  const bands = useMemo(() => {
    const out: Record<string, Band> = {}
    for (const [state, c] of shown) out[state] = band(metric, c)
    return out
  }, [shown, metric])

  const hoveredCell = hovered ? shown.get(hovered) : undefined
  const filtered = conn !== '' || isp !== ''
  const empty = !pending && !failed && (filtered ? shown.size === 0 : cells.length === 0)
  // Tests exist but no state has reached the threshold yet, so the whole
  // map is grey: say why, and how many tests there are so far.
  const totals = cells.filter((c) => c.isp === '')
  const thin = !pending && !failed && totals.length > 0 && !totals.some((c) => c.enough)
  const testsSoFar = totals.reduce((n, c) => n + c.tests, 0)

  function closePanel() {
    setSelected(null)
    stateSelect.current?.focus()
  }

  return (
    <main className="page page-wide">
      <h1>Map</h1>
      <p className="lede">
        Packet loss, ping and lag under load to Mumbai, where Indian game servers are, by state and ISP.
      </p>

      <div className="map-controls">
        <div className="segmented" role="group" aria-label="Metric">
          {METRICS.map((m) => (
            <button key={m} type="button" aria-pressed={metric === m} onClick={() => setMetric(m)}>
              {METRIC_LABEL[m]}
            </button>
          ))}
        </div>
        <div className="filters">
          <select aria-label="Time window" value={timeWindow} onChange={(e) => setTimeWindow(e.target.value as MapWindow)}>
            <option value="24h">Last 24 hours</option>
            <option value="7d">Last 7 days</option>
          </select>
          <select aria-label="Connection" value={conn} onChange={(e) => setConn(e.target.value as ConnType | '')}>
            <option value="">All connections</option>
            <option value="wifi">Wi-Fi</option>
            <option value="cable">Cable</option>
            <option value="mobile">Mobile data</option>
          </select>
          <select aria-label="ISP" value={isp} onChange={(e) => setIsp(e.target.value)}>
            <option value="">All ISPs</option>
            {isps.map((name) => (
              <option key={name} value={name}>
                {name}
              </option>
            ))}
          </select>
          <select
            ref={stateSelect}
            aria-label="State"
            value={selected ?? ''}
            onChange={(e) => setSelected(e.target.value || null)}
          >
            <option value="">Choose a state…</option>
            {STATE_OPTIONS.map((name) => (
              <option key={name} value={name}>
                {name}
              </option>
            ))}
          </select>
        </div>
      </div>

      {failed && (
        <p className="notice is-error" role="alert">
          Couldn't load the map. Check your connection and try again.
        </p>
      )}
      {empty &&
        (filtered ? (
          <p className="notice">No tests match these filters yet.</p>
        ) : (
          <p className="notice">
            No tests yet. Be the first: <Link to="/">run a test</Link>.
          </p>
        ))}
      {thin && !empty && (
        <p className="notice">
          States colour in once they have 5 tests from 3 different people. {testsSoFar}{' '}
          {testsSoFar === 1 ? 'test' : 'tests'} so far — <Link to="/">run one</Link> and share Callout.
        </p>
      )}
      <p className="map-status" role="status">
        {updating ? 'Updating…' : ''}
      </p>

      <div className="map-layout">
        <div className={updating ? 'map-area is-pending' : 'map-area'} aria-busy={updating}>
          <IndiaMap bands={bands} selected={selected} onSelect={setSelected} onHover={setHovered} />
          <p className="map-readout">
            {hovered
              ? `${hovered}: ${hoveredCell ? metricText(metric, hoveredCell) : 'no tests'}`
              : 'Tap or click a state for ISPs and hours.'}
          </p>
          <Legend metric={metric} />
        </div>
        {selected && (
          <StatePanel
            state={selected}
            cells={cells.filter((c) => c.state === selected)}
            metric={metric}
            window={timeWindow}
            conn={conn}
            pending={updating}
            onClose={closePanel}
          />
        )}
      </div>
    </main>
  )
}
