import { useEffect, useRef, useState } from 'react'
import type { RefObject } from 'react'
import type { PhaseName } from '../lib/api'
import { PHASE_NAME } from '../lib/phases'
import type { PlanStep } from '../lib/phases'

type Point = { rtt: number; phase: PhaseName }

type Props = {
  points: Point[]
  // Expected number of probes, so the line fills the chart as the test runs.
  total: number
  // The test's phases in order; each gets a labelled region.
  plan?: PlanStep[]
}

// The chart is drawn at its real width, so text stays legible on phones.
const DEFAULT_W = 600
const PAD = { top: 24, right: 8, bottom: 6, left: 36 }

// Region labels shorten when a region is too narrow for the full name.
const SHORT_NAME: Record<PhaseName, string> = { idle: 'Idle', download: 'Down', upload: 'Up' }
const MIN_FULL_LABEL = 72

function useWidth(ref: RefObject<HTMLDivElement | null>): number {
  const [w, setW] = useState(DEFAULT_W)
  useEffect(() => {
    const el = ref.current
    if (!el || typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(([e]) => setW(Math.max(240, Math.round(e.contentRect.width))))
    ro.observe(el)
    return () => ro.disconnect()
  }, [ref])
  return w
}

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

export default function RttChart({ points, total, plan = [] }: Props) {
  const box = useRef<HTMLDivElement>(null)
  const W = useWidth(box)
  const H = W < 480 ? 200 : 240
  const n = Math.max(total, points.length, 2)
  const top = niceMax(Math.max(0, ...points.map((p) => p.rtt)) * 1.1)
  const iw = W - PAD.left - PAD.right
  const ih = H - PAD.top - PAD.bottom
  const x = (i: number) => PAD.left + (i / (n - 1)) * iw
  const y = (rtt: number) => PAD.top + ih - (Math.min(rtt, top) / top) * ih
  const ticks = [0, top / 2, top]
  const current = points[points.length - 1]?.phase

  // Each region starts where the probes of the phases before it end.
  const regions = plan.map((step, i) => {
    const start = plan.slice(0, i).reduce((sum, s) => sum + s.probes, 0)
    return { ...step, x0: x(start), x1: x(Math.min(start + step.probes, n - 1)) }
  })

  return (
    <div ref={box} className="rtt-chart-box">
      <svg className="rtt-chart" viewBox={`0 0 ${W} ${H}`} role="img" aria-label="Ping over time">
        {regions.map((r, i) => (
          <g key={r.phase} className={`rtt-region rtt-region-${r.phase}${r.phase === current ? ' is-current' : ''}`}>
            <rect className="rtt-region-fill" x={r.x0} y={PAD.top} width={Math.max(0, r.x1 - r.x0)} height={ih} />
            {i > 0 && <line className="rtt-region-edge" x1={r.x0} x2={r.x0} y1={4} y2={H - PAD.bottom} />}
            <text className="rtt-region-label" x={r.x0 + 6} y={15}>
              {r.x1 - r.x0 < MIN_FULL_LABEL ? SHORT_NAME[r.phase] : PHASE_NAME[r.phase]}
            </text>
          </g>
        ))}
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
    </div>
  )
}
