import type { HeatmapRow } from '../lib/api'
import { BAND_COLORS, METRIC_LABEL, band, metricText } from '../lib/bands'
import type { Metric } from '../lib/bands'

const HOURS = Array.from({ length: 24 }, (_, h) => h)

function hourLabel(h: number): string {
  return `${String(h).padStart(2, '0')}:00`
}

// HourHeatmap shows one row per ISP and one column per IST hour, coloured by
// the active metric's band.
export default function HourHeatmap({ rows, metric }: { rows: HeatmapRow[]; metric: Metric }) {
  if (rows.length === 0) return <p className="muted">No hourly results for these filters yet.</p>

  const byIsp = new Map<string, Map<number, HeatmapRow>>()
  for (const r of rows) {
    if (!byIsp.has(r.isp)) byIsp.set(r.isp, new Map())
    byIsp.get(r.isp)!.set(r.hour, r)
  }
  const isps = [...byIsp.keys()].sort((a, b) => a.localeCompare(b))

  return (
    <div className="heatmap-wrap">
      <table className="heatmap" aria-label={`${METRIC_LABEL[metric]} by hour of day (IST)`}>
        <thead>
          <tr>
            <th scope="col">
              <span className="sr-only">ISP</span>
            </th>
            {HOURS.map((h) => (
              <th key={h} scope="col" aria-label={hourLabel(h)}>
                {h % 6 === 0 ? h : ''}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {isps.map((isp) => {
            const hours = byIsp.get(isp)!
            return (
              <tr key={isp}>
                <th scope="row">{isp}</th>
                {HOURS.map((h) => {
                  const r = hours.get(h)
                  const b = r ? band(metric, r) : 'nodata'
                  const text = `${hourLabel(h)} IST: ${r ? metricText(metric, r) : 'no tests'}`
                  return (
                    <td key={h} style={{ backgroundColor: BAND_COLORS[b] }} title={`${isp}, ${text}`}>
                      <span className="sr-only">{text}</span>
                    </td>
                  )
                })}
              </tr>
            )
          })}
        </tbody>
      </table>
      <p className="heatmap-axis muted">Hour of day, IST</p>
    </div>
  )
}
