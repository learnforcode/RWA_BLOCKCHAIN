import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/v1': 'http://127.0.0.1:8080',
      '/market': 'http://127.0.0.1:8084',
    },
  },
  test: {
    environment: 'node',
  },
})
