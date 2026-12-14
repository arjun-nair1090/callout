import type { ConnType } from './api'

export function formatMs(n: number): string {
  return `${Math.round(n)} ms`
}

export function formatPct(n: number): string {
  return `${n.toFixed(1)}%`
}

// The busy-line phase uses 50–300 MB, so it is off by default on mobile data.
export function defaultLoadFor(c: ConnType): boolean {
  return c !== 'mobile'
}
