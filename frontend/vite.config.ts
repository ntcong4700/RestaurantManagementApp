import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

// The API has no CORS headers, so the browser must see UI and API on one origin.
const proxy = { '/api': { target: process.env.API_PROXY_TARGET ?? 'http://127.0.0.1:8080' } }

export default defineConfig({
  plugins: [react()],
  server: { port: 5173, strictPort: true, proxy },
  preview: { port: 4173, strictPort: true, proxy },
  test: { environment: 'jsdom', include: ['src/**/*.test.ts'] },
})
