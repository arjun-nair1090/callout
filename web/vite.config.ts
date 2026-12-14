import react from '@vitejs/plugin-react'
import { loadEnv } from 'vite'
import { defineConfig } from 'vitest/config'
import { resolveApiBase } from './config/apiBase.ts'
import { injectSiteUrl, resolveSiteUrl } from './config/siteUrl.ts'

export default defineConfig(({ command, mode }) => {
  // VITE_SITE_URL and VITE_API_BASE may come from the environment or a .env file.
  const env = { ...loadEnv(mode, process.cwd(), 'VITE_'), ...process.env }
  const site = resolveSiteUrl(command, mode, env.VITE_SITE_URL)
  const apiBase = resolveApiBase(command, mode, env.VITE_API_BASE)
  return {
    define: { 'import.meta.env.VITE_API_BASE': JSON.stringify(apiBase) },
    plugins: [react(), { name: 'callout-site-url', transformIndexHtml: (html: string) => injectSiteUrl(html, site) }],
    test: {
      environment: 'jsdom',
      setupFiles: ['./src/test-setup.ts'],
    },
  }
})
