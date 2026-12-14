import type { ConnType } from './api'

// The values as displayed. Bands are taken from these, so a number never
// shows in one band with the colour and word of the next (29.6 ms reads
// "30 ms", so it is banded as 30).
export function shownMs(n: number): number {
  return Math.round(n)
}

// Lag added under load is rounded down, so it never reads as the next grade
// up (4.7 ms is A+, shown as +4 ms, not +5).
export function shownBloat(n: number): number {
  return Math.floor(Math.max(0, n))
}

export function shownPct(n: number): number {
  return Number(n.toFixed(1))
}

export function formatMs(n: number): string {
  return `${shownMs(n)} ms`
}

export function formatBloat(n: number): string {
  return `+${shownBloat(n)} ms`
}

export function formatPct(n: number): string {
  return `${n.toFixed(1)}%`
}

// The busy-line phase loads the line at full speed for 20 s, up to ~1 GB or
// more on fast fibre, so it is off by default on mobile data.
export function defaultLoadFor(c: ConnType): boolean {
  return c !== 'mobile'
}
