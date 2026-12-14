// @vitest-environment node
import { describe, expect, it } from 'vitest'
import { DEV_API_BASE, resolveApiBase } from './apiBase.ts'

describe('resolveApiBase', () => {
  it('uses VITE_API_BASE without a trailing slash', () => {
    expect(resolveApiBase('build', 'production', 'https://callout.example/')).toBe('https://callout.example')
    expect(resolveApiBase('serve', 'development', ' http://localhost:8081 ')).toBe('http://localhost:8081')
  })

  it('fails a production build without it', () => {
    expect(() => resolveApiBase('build', 'production', undefined)).toThrow(/VITE_API_BASE/)
    expect(() => resolveApiBase('build', 'production', ' ')).toThrow(/VITE_API_BASE/)
  })

  it('rejects anything but an absolute http(s) URL', () => {
    expect(() => resolveApiBase('build', 'production', 'callout.example')).toThrow(/VITE_API_BASE/)
    expect(() => resolveApiBase('build', 'production', 'ws://callout.example')).toThrow(/VITE_API_BASE/)
  })

  it('falls back to the local server outside production builds', () => {
    expect(resolveApiBase('serve', 'development', undefined)).toBe(DEV_API_BASE)
    expect(resolveApiBase('serve', 'test', '')).toBe(DEV_API_BASE)
  })
})
