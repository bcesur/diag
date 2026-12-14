import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// https://vite.dev/config/
export default defineConfig({
  plugins: [react()],
  envDir: '..',
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      // changeOrigin stays unset so the service's same-origin check sees matching Origin and Host
      // a web app served from a different origin than the service also needs the service to allow that origin (websocket.AcceptOptions.OriginPatterns)
      // shortcut: dev proxy skips the server-cert check; a deployed web app connects straight to wss:// with a public certificate
      '/tech': { target: 'https://localhost:8444', ws: true, secure: false },
    },
  },
})
