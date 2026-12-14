import { useEffect, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import IndiaMap from '../components/IndiaMap'
import StatePanel from '../components/StatePanel'
import { getMap } from '../lib/api'
import type { ConnType, MapCell, MapWindow } from '../lib/api'
import { BAND_COLORS, DATA_BANDS, METRIC_LABEL, METRIC_LEGEND, NODATA_LABEL, band, metricText } from '../lib/bands'
import type { Band, Metric } from '../lib/bands'

const METRICS: Metric[] = ['loss', 'ping', 'bloat']
const NO_CELLS: MapCell[] = []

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
  const [timeWindow, setTimeWindow] = useState<MapWindow>('24h')
  const [conn, setConn] = useState<ConnType | ''>('')
  const [isp, setIsp] = useState('')
  const [selected, setSelected] = useState<string | null>(null)
  const [hovered, setHovered] = useState<string | null>(null)
  const [loaded, setLoaded] = useState<Loaded | null>(null)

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

  // Keep showing the previous data while a new filter loads.
  const cells = loaded && 'cells' in loaded ? loaded.cells : NO_CELLS
  const failed = loaded?.key === key && 'error' in loaded
  const pending = loaded?.key !== key

  const isps = useMemo(() => {
    const names = new Set(cells.filter((c) => c.isp !== '').map((c) => c.isp))
    if (isp) names.add(isp)
    return [...names].sort((a, b) => a.localeCompare(b))
  }, [cells, isp])

  const states = useMemo(() => [...new Set(cells.map((c) => c.state))].sort((a, b) => a.localeCompare(b)), [cells])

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
          <select aria-label="State" value={selected ?? ''} onChange={(e) => setSelected(e.target.value || null)}>
              <option value="">Choose a state…</option>
              {states.map((name) => (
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
      {!pending && !failed && cells.length === 0 && (
        <p className="notice">
          No tests yet. Be the first: <Link to="/">run a test</Link>.
        </p>
      )}

      <div className="map-layout">
        <div className="map-area">
          <IndiaMap bands={bands} selected={selected} onSelect={setSelected} onHover={setHovered} />
          <p className="map-readout" aria-live="polite">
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
            onClose={() => setSelected(null)}
          />
        )}
      </div>
    </main>
  )
}
