import { describe, expect, it } from 'vitest'
import { defaultLoadFor, formatMs, formatPct } from './format'

describe('format', () => {
  it('formats milliseconds rounded', () => {
    expect(formatMs(24)).toBe('24 ms')
    expect(formatMs(23.6)).toBe('24 ms')
    expect(formatMs(0)).toBe('0 ms')
  })

  it('formats percentages with one decimal', () => {
    expect(formatPct(3.2)).toBe('3.2%')
    expect(formatPct(0)).toBe('0.0%')
    expect(formatPct(12.345)).toBe('12.3%')
  })

  it('defaults busy-line on for Wi-Fi and cable, off for mobile data', () => {
    expect(defaultLoadFor('wifi')).toBe(true)
    expect(defaultLoadFor('cable')).toBe(true)
    expect(defaultLoadFor('mobile')).toBe(false)
  })
})
