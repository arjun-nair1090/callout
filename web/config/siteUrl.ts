// The site's public address, for link-preview tags in index.html that must
// be absolute. A production build has to be told it (VITE_SITE_URL): a
// guessed domain could belong to someone else and serve every preview.

export const DEV_SITE_URL = 'http://localhost:5173'

export function resolveSiteUrl(command: 'build' | 'serve', mode: string, value: string | undefined): string {
  const v = value?.trim() ?? ''
  if (v === '') {
    if (command === 'build' && mode === 'production') {
      throw new Error(
        'VITE_SITE_URL is not set. Production builds need the site\'s public https address for link previews, e.g. VITE_SITE_URL=https://<your-project>.pages.dev',
      )
    }
    return DEV_SITE_URL
  }
  return absoluteUrl('VITE_SITE_URL', v)
}

// absoluteUrl checks that v (already trimmed) is an absolute http(s) URL and
// returns it without a trailing slash; name is the variable it came from.
export function absoluteUrl(name: string, v: string): string {
  let url: URL
  try {
    url = new URL(v)
  } catch {
    throw new Error(`${name} must be an absolute http(s) URL, got ${JSON.stringify(v)}.`)
  }
  if (url.protocol !== 'https:' && url.protocol !== 'http:') {
    throw new Error(`${name} must be an absolute http(s) URL, got ${JSON.stringify(v)}.`)
  }
  return v.replace(/\/+$/, '')
}

export function injectSiteUrl(html: string, url: string): string {
  return html.replaceAll('%SITE_URL%', url)
}
