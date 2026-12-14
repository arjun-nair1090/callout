import { formatMs, formatPct } from './format'

export type Metric = 'loss' | 'ping' | 'bloat'

export type Band = 'clean' | 'minor' | 'bad' | 'severe' | 'nodata'

type Agg = { enough: boolean; lossPct: number; medianMs: number; bloatEnough: boolean; bloatMs: number }

// Upper bounds (exclusive) of clean, minor and bad; anything above is severe.
const LIMITS: Record<Metric, [number, number, number]> = {
  loss: [0.5, 1, 3], // % packets lost
  ping: [30, 60, 100], // ms median idle ping
  bloat: [30, 60, 200], // ms added under load: A+/A, B, C, D/F
}

// band classifies an aggregate for a metric; `nodata` when the cell is below
// the publication threshold (bloat has its own threshold).
export function band(metric: Metric, a: Agg): Band {
  if (metric === 'bloat' ? !a.bloatEnough : !a.enough) return 'nodata'
  const v = metric === 'loss' ? a.lossPct : metric === 'ping' ? a.medianMs : a.bloatMs
  const [clean, minor, bad] = LIMITS[metric]
  if (v < clean) return 'clean'
  if (v < minor) return 'minor'
  if (v < bad) return 'bad'
  return 'severe'
}

// Okabe-Ito based, readable on the dark background and distinguishable with
// common colour-vision deficiencies; the legend labels carry the meaning too.
export const BAND_COLORS: Record<Band, string> = {
  clean: '#56b4e9',
  minor: '#f0e442',
  bad: '#e69f00',
  severe: '#d55e00',
  nodata: '#3a4354',
}

export const DATA_BANDS = ['clean', 'minor', 'bad', 'severe'] as const

export const METRIC_LABEL: Record<Metric, string> = {
  loss: 'Packet loss',
  ping: 'Ping',
  bloat: 'Lag under load',
}

// Legend labels for clean, minor, bad and severe.
export const METRIC_LEGEND: Record<Metric, string[]> = {
  loss: ['Clean: under 0.5%', 'Minor: 0.5–1%', 'Bad: 1–3%', 'Severe: 3% or more'],
  ping: ['Fast: under 30 ms', 'OK: 30–60 ms', 'Slow: 60–100 ms', 'Very slow: 100 ms or more'],
  bloat: ['A+ / A: under 30 ms', 'B: 30–60 ms', 'C: 60–200 ms', 'D / F: 200 ms or more'],
}

export const NODATA_LABEL = 'Not enough data'

// metricText formats an aggregate's value for a metric, e.g. "1.2% loss".
export function metricText(metric: Metric, a: Agg): string {
  if (band(metric, a) === 'nodata') return NODATA_LABEL.toLowerCase()
  if (metric === 'loss') return `${formatPct(a.lossPct)} loss`
  if (metric === 'ping') return `${formatMs(a.medianMs)} ping`
  return `+${formatMs(a.bloatMs)} under load`
}
