import type { CSSProperties } from 'react'
import palette from './bandPalette.json'
import { formatBloat, formatMs, formatPct, shownBloat, shownMs, shownPct } from './format'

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
  return bandOf(metric, metric === 'loss' ? a.lossPct : metric === 'ping' ? a.medianMs : a.bloatMs)
}

const SHOWN: Record<Metric, (v: number) => number> = { loss: shownPct, ping: shownMs, bloat: shownBloat }

// bandOf classifies a single measured value, e.g. one test's loss. It bands
// the value as displayed, so the number, its colour and its word agree.
export function bandOf(metric: Metric, value: number): Exclude<Band, 'nodata'> {
  const [clean, minor, bad] = LIMITS[metric]
  const v = SHOWN[metric](value)
  if (v < clean) return 'clean'
  if (v < minor) return 'minor'
  if (v < bad) return 'bad'
  return 'severe'
}

const GRADE_BAND: Record<string, Band> = { 'A+': 'clean', A: 'clean', B: 'minor', C: 'bad', D: 'severe', F: 'severe' }

// gradeBand gives a lag-under-load grade the band of its bloat range.
export function gradeBand(grade: string): Band {
  return GRADE_BAND[grade] ?? 'nodata'
}

// Okabe-Ito based, readable on the dark background and distinguishable with
// common colour-vision deficiencies; the words carry the meaning too. The
// palette lives in bandPalette.json so the Open Graph image script shares it.
export const BAND_COLORS: Record<Band, string> = palette.fill

// Text versions of the band colours: the same hues, lightened where a fill
// colour is too dark for small text on the panels.
export const BAND_TEXT: Record<Band, string> = palette.text

// bandVar passes a band's colours to CSS as --band (fills) and --band-text.
export function bandVar(b: Band): CSSProperties {
  return { '--band': BAND_COLORS[b], '--band-text': BAND_TEXT[b] } as CSSProperties
}

export const DATA_BANDS = ['clean', 'minor', 'bad', 'severe'] as const

type DataBand = (typeof DATA_BANDS)[number]

export const METRIC_LABEL: Record<Metric, string> = {
  loss: 'Packet loss',
  ping: 'Ping',
  bloat: 'Lag under load',
}

// Each band in words, so colour is never the only cue.
export const BAND_WORD: Record<Metric, Record<DataBand, string>> = {
  loss: { clean: 'Clean', minor: 'Minor', bad: 'Bad', severe: 'Severe' },
  ping: { clean: 'Fast', minor: 'OK', bad: 'Slow', severe: 'Very slow' },
  bloat: { clean: 'A+ / A', minor: 'B', bad: 'C', severe: 'D / F' },
}

const BAND_RANGE: Record<Metric, Record<DataBand, string>> = {
  loss: { clean: 'under 0.5%', minor: '0.5–1%', bad: '1–3%', severe: '3% or more' },
  ping: { clean: 'under 30 ms', minor: '30–60 ms', bad: '60–100 ms', severe: '100 ms or more' },
  bloat: { clean: 'under 30 ms', minor: '30–60 ms', bad: '60–200 ms', severe: '200 ms or more' },
}

// Legend labels for clean, minor, bad and severe, e.g. "Fast: under 30 ms".
export const METRIC_LEGEND = Object.fromEntries(
  (Object.keys(BAND_WORD) as Metric[]).map((m) => [m, DATA_BANDS.map((b) => `${BAND_WORD[m][b]}: ${BAND_RANGE[m][b]}`)]),
) as Record<Metric, string[]>

export const NODATA_LABEL = 'Not enough data'

export function bandWord(metric: Metric, b: Band): string {
  return b === 'nodata' ? NODATA_LABEL : BAND_WORD[metric][b]
}

// metricText formats an aggregate's value for a metric, e.g. "1.2% loss".
export function metricText(metric: Metric, a: Agg): string {
  if (band(metric, a) === 'nodata') return NODATA_LABEL.toLowerCase()
  if (metric === 'loss') return `${formatPct(a.lossPct)} loss`
  if (metric === 'ping') return `${formatMs(a.medianMs)} ping`
  return `${formatBloat(a.bloatMs)} under load`
}
