import { fileURLToPath } from 'node:url'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

export default defineConfig(({ mode }) => ({
  plugins: [vue()],
  ...(mode === 'login' && {
    root: fileURLToPath(new URL('./login', import.meta.url)),
    base: '/login/',
    build: { outDir: fileURLToPath(new URL('./dist/login', import.meta.url)), emptyOutDir: true },
  }),
  server: {
    fs: { allow: [fileURLToPath(new URL('.', import.meta.url)), fileURLToPath(new URL('../shared/formats/media-formats.json', import.meta.url))] },
    proxy: { '/api': { target: 'http://127.0.0.1:8787', ws: true } },
  },
}))
