import path from 'node:path'
import { fileURLToPath } from 'node:url'

import { defineConfig } from '@rsbuild/core'
import { pluginReact } from '@rsbuild/plugin-react'
import { pluginTailwindcss } from '@rsbuild/plugin-tailwindcss'

const projectDirectory = path.dirname(fileURLToPath(import.meta.url))

export default defineConfig({
  plugins: [pluginReact(), pluginTailwindcss({ optimize: false })],
  source: { entry: { index: './src/main.tsx' } },
  resolve: { alias: { '@': path.resolve(projectDirectory, './src') } },
  html: { template: './index.html' },
  server: {
    host: '0.0.0.0',
    proxy: {
      '/api': {
        target: process.env.SERVICE_STATUS_API_URL || 'http://localhost:3000',
        changeOrigin: true,
      },
    },
  },
  output: {
    assetPrefix: '/',
    distPath: { root: 'dist', js: 'assets/js', css: 'assets/css', image: 'assets/images', font: 'assets/fonts', media: 'assets/media', wasm: 'assets/wasm', svg: 'assets/svg' },
  },
})
