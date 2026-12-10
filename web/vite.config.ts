/// <reference types="vitest/config" />
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'

// The server's paths, sent to a local `outpost --dev` as the tunnel sends them in production
// (AGENTS.md "Deploying the web client"): the API and both sockets, the install script and the agent downloads.
// `vite preview` (a production build) proxies the same way.
const server = 'http://127.0.0.1:8080'
export default defineConfig({
  plugins: [react(), tailwindcss()],
  // The design rules test reads the stylesheet's colours. Without this Vitest gives tests an empty stylesheet.
  test: { css: { include: /src\/index\.css/ } },
  server: {
    proxy: {
      '/api': { target: server, ws: true },
      '/install.sh': server,
      '/install.ps1': server,
      '/download/': server,
    },
  },
})
