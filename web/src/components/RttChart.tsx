import type { PhaseName } from '../lib/api'

type Point = { rtt: number; phase: PhaseName }

type Props = {
  points: Point[]
  // Expected number of probes, so the line fills the chart as the test runs.
  total: number
}

const W = 600
const H = 180
const PAD = { top: 10, right: 8, bottom: 6, left: 36 }

// niceMax rounds the y-axis ceiling up to a readable value (at least 50 ms).
function niceMax(v: number): number {
  const steps = [50, 100, 150, 200, 300, 400, 600, 800, 1000]
  return steps.find((s) => s >= v) ?? Math.ceil(v / 500) * 500
}

// runs splits the points into consecutive same-phase runs. Each run's line
// starts at the previous run's last point so it stays continuous; first is
// the run's own first point, unique per run.
function runs(points: Point[]): { phase: PhaseName; first: number; idx: number[] }[] {
  const out: { phase: PhaseName; first: number; idx: number[] }[] = []
  points.forEach((p, i) => {
    const last = out[out.length - 1]
    if (last && last.phase === p.phase) last.idx.push(i)
    else out.push({ phase: p.phase, first: i, idx: i > 0 ? [i - 1, i] : [i] })
  })
  return out
}

export default function RttChart({ points, total }: Props) {
  const n = Math.max(total, points.length, 2)
  const top = niceMax(Math.max(0, ...points.map((p) => p.rtt)) * 1.1)
  const iw = W - PAD.left - PAD.right
  const ih = H - PAD.top - PAD.bottom
  const x = (i: number) => PAD.left + (i / (n - 1)) * iw
  const y = (rtt: number) => PAD.top + ih - (Math.min(rtt, top) / top) * ih
  const ticks = [0, top / 2, top]

  return (
    <svg className="rtt-chart" viewBox={`0 0 ${W} ${H}`} role="img" aria-label="Ping over time">
      {ticks.map((t) => (
        <g key={t}>
          <line className="rtt-grid" x1={PAD.left} x2={W - PAD.right} y1={y(t)} y2={y(t)} />
          <text className="rtt-tick" x={PAD.left - 6} y={y(t)} textAnchor="end" dominantBaseline="middle">
            {t}
          </text>
        </g>
      ))}
      {runs(points).map((r) => (
        <polyline
          key={r.first}
          data-phase={r.phase}
          className={`rtt-line rtt-${r.phase}`}
          points={r.idx.map((i) => `${x(i).toFixed(1)},${y(points[i].rtt).toFixed(1)}`).join(' ')}
        />
      ))}
    </svg>
  )
}
