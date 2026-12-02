import { defineConfig } from 'vite'
import { svelte } from '@sveltejs/vite-plugin-svelte'

export default defineConfig({
  plugins: [svelte()],
  server: {
    // In dev, the game node runs on :8080 and Vite proxies the socket to it.
    proxy: { '/ws': { target: 'ws://localhost:8080', ws: true } },
  },
})
