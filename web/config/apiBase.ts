// The API server's address. A production build has to be told it
// (VITE_API_BASE): falling back to localhost would ship a site whose every
// test fails.

import { absoluteUrl } from './siteUrl.ts'

export const DEV_API_BASE = 'http://localhost:8080'

export function resolveApiBase(command: 'build' | 'serve', mode: string, value: string | undefined): string {
  const v = value?.trim() ?? ''
  if (v === '') {
    if (command === 'build' && mode === 'production') {
      throw new Error(
        'VITE_API_BASE is not set. Production builds need the API server\'s https address, e.g. VITE_API_BASE=https://<your-name>.duckdns.org',
      )
    }
    return DEV_API_BASE
  }
  return absoluteUrl('VITE_API_BASE', v)
}
