import { useEffect, useRef, useState } from 'react'
import { getHeatmap } from '../lib/api'
import type { ConnType, HeatmapRow, MapCell, MapWindow } from '../lib/api'
import { METRIC_LABEL } from '../lib/bands'
import type { Metric } from '../lib/bands'
import { formatMs, formatPct } from '../lib/format'
import HourHeatmap from './HourHeatmap'

type Props = {
  state: string
  cells: MapCell[] // this state's cells; isp '' is the total
  metric: Metric
  window: MapWindow
  conn: ConnType | ''
  pending?: boolean // newer map data is loading; these numbers may be stale
  onClose: () => void
}

type Heat = { key: string; rows: HeatmapRow[] } | { key: string; error: true }

function Value({ ok, text }: { ok: boolean; text: string }) {
  if (ok) return <td>{text}</td>
  return (
    <td className="is-thin">
      <span aria-hidden="true">–</span>
      <span className="sr-only">not enough data</span>
    </td>
  )
}

// StatePanel shows one state's ISPs and their hourly heatmap.
export default function StatePanel({ state, cells, metric, window, conn, pending = false, onClose }: Props) {
  const key = `${state}|${window}|${conn}`
  const [heat, setHeat] = useState<Heat | null>(null)
  const heading = useRef<HTMLHeadingElement>(null)

  useEffect(() => {
    heading.current?.focus()
  }, [state])

  useEffect(() => {
    const ctrl = new AbortController()
    getHeatmap(state, { window, conn }, undefined, undefined, ctrl.signal).then(
      (r) => {
        if (!ctrl.signal.aborted) setHeat({ key, rows: r.rows })
      },
      () => {
        if (!ctrl.signal.aborted) setHeat({ key, error: true })
      },
    )
    return () => ctrl.abort()
  }, [key, state, window, conn])

  const total = cells.find((c) => c.isp === '')
  const isps = cells.filter((c) => c.isp !== '').sort((a, b) => b.tests - a.tests || a.isp.localeCompare(b.isp))
  const current = heat?.key === key ? heat : null

  return (
    <section className="state-panel" aria-labelledby="state-panel-title">
      <div className="state-panel-head">
        <h2 id="state-panel-title" ref={heading} tabIndex={-1}>
          {state}
        </h2>
        <button type="button" className="link-button" onClick={onClose}>
          Close
        </button>
      </div>
      {!total ? (
        <p className="muted">No tests from {state} for these filters yet.</p>
      ) : (
        <>
          <p className="muted">
            {total.tests} {total.tests === 1 ? 'test' : 'tests'} from {total.testers}{' '}
            {total.testers === 1 ? 'person' : 'people'}
          </p>
          {isps.length > 0 && (
            <div className={pending ? 'table-wrap is-pending' : 'table-wrap'}>
              <table className="isp-table" aria-label={`ISPs in ${state}`} aria-busy={pending}>
                <thead>
                  <tr>
                    <th scope="col">ISP</th>
                    <th scope="col">Tests</th>
                    <th scope="col">Loss</th>
                    <th scope="col">Ping</th>
                    <th scope="col">Jitter</th>
                    <th scope="col">Lag under load</th>
                  </tr>
                </thead>
                <tbody>
                  {isps.map((c) => (
                    <tr key={c.isp}>
                      <th scope="row">{c.isp}</th>
                      <td>{c.tests}</td>
                      <Value ok={c.enough} text={formatPct(c.lossPct)} />
                      <Value ok={c.enough} text={formatMs(c.medianMs)} />
                      <Value ok={c.enough} text={formatMs(c.jitterMs)} />
                      <Value ok={c.bloatEnough} text={`+${formatMs(c.bloatMs)}`} />
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <p className="footnote">
            – not enough data yet: numbers appear after 5 tests from 3 different people (lag under load counts only
            tests with the busy-line check).
          </p>
        </>
      )}
      <h3>{METRIC_LABEL[metric]} by hour</h3>
      {!current ? (
        <p className="muted" aria-live="polite">
          Loading…
        </p>
      ) : 'error' in current ? (
        <p className="muted" role="alert">
          Couldn't load the hourly view. Try again later.
        </p>
      ) : (
        <HourHeatmap rows={current.rows} metric={metric} />
      )}
    </section>
  )
}
