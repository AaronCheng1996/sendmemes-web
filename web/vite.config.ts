import vue from '@vitejs/plugin-vue'
import { defineConfig } from 'vite'

const server = 'http://127.0.0.1:8095'

export default defineConfig({
  plugins: [vue()],
  server: { port: 5174, proxy: { '/api': server, '/media': server } },
})
