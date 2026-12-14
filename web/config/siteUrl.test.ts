// @vitest-environment node
import { describe, expect, it } from 'vitest'
import { DEV_SITE_URL, injectSiteUrl, resolveSiteUrl } from './siteUrl.ts'

describe('resolveSiteUrl', () => {
  it('uses VITE_SITE_URL without a trailing slash', () => {
    expect(resolveSiteUrl('build', 'production', 'https://callout.example/')).toBe('https://callout.example')
    expect(resolveSiteUrl('build', 'production', 'https://callout.example//')).toBe('https://callout.example')
    expect(resolveSiteUrl('serve', 'development', ' https://callout.example ')).toBe('https://callout.example')
  })

  it('fails a production build without it', () => {
    expect(() => resolveSiteUrl('build', 'production', undefined)).toThrow(/VITE_SITE_URL/)
    expect(() => resolveSiteUrl('build', 'production', '  ')).toThrow(/VITE_SITE_URL/)
  })

  it('rejects anything but an absolute http(s) URL', () => {
    expect(() => resolveSiteUrl('build', 'production', 'callout.example')).toThrow(/VITE_SITE_URL/)
    expect(() => resolveSiteUrl('build', 'production', 'ftp://callout.example')).toThrow(/VITE_SITE_URL/)
  })

  it('falls back to the local dev server outside production builds', () => {
    expect(resolveSiteUrl('serve', 'development', undefined)).toBe(DEV_SITE_URL)
    expect(resolveSiteUrl('serve', 'test', '')).toBe(DEV_SITE_URL)
    expect(resolveSiteUrl('serve', 'production', undefined)).toBe(DEV_SITE_URL) // vite preview
  })
})

describe('injectSiteUrl', () => {
  it('replaces every %SITE_URL%', () => {
    expect(injectSiteUrl('<a href="%SITE_URL%/og.png"><b>%SITE_URL%</b>', 'https://x.example')).toBe(
      '<a href="https://x.example/og.png"><b>https://x.example</b>',
    )
  })
})
