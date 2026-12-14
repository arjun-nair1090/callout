import type { ConnType } from './api'

export function formatMs(n: number): string {
  return `${Math.round(n)} ms`
}

// formatBloat shows lag added under load rounded down, so it never reads as
// the next grade up (4.7 ms is A+, shown as +4 ms, not +5).
export function formatBloat(n: number): string {
  return `+${Math.floor(Math.max(0, n))} ms`
}

export function formatPct(n: number): string {
  return `${n.toFixed(1)}%`
}

// The busy-line phase uses 50–300 MB, so it is off by default on mobile data.
export function defaultLoadFor(c: ConnType): boolean {
  return c !== 'mobile'
}
