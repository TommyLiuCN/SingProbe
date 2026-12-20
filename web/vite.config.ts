import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react()],
  server: {
    proxy: {
      '/api/v1': {
        target: process.env.SINGPROBE_API || 'http://127.0.0.1:9000',
        ws: true,
        changeOrigin: false,
      },
    },
  },
})
