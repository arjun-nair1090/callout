import react from '@vitejs/plugin-react'
import { loadEnv } from 'vite'
import type { Plugin } from 'vite'
import { defineConfig } from 'vitest/config'

// Link previews need absolute URLs, so index.html's %SITE_URL% becomes the
// site's public address (VITE_SITE_URL, from the environment or a .env file).
const DEFAULT_SITE_URL = 'https://callout.pages.dev'

function siteUrl(url: string): Plugin {
  return {
    name: 'callout-site-url',
    transformIndexHtml: (html) => html.replaceAll('%SITE_URL%', url),
  }
}

export default defineConfig(({ mode }) => {
  const env = { ...loadEnv(mode, process.cwd(), 'VITE_'), ...process.env }
  const site = (env.VITE_SITE_URL || DEFAULT_SITE_URL).replace(/\/+$/, '')
  return {
    plugins: [react(), siteUrl(site)],
    test: {
      environment: 'jsdom',
      setupFiles: ['./src/test-setup.ts'],
    },
  }
})
