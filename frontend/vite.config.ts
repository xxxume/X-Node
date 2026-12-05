import { defineConfig, type Plugin } from 'vite'
import vue from '@vitejs/plugin-vue'
import { resolve } from 'node:path'
import { rmSync } from 'node:fs'

// 构建前清理旧 assets，避免带 hash 的历史文件持续堆积进 embed 目录。
function cleanAssets(): Plugin {
  return {
    name: 'xnode-clean-assets',
    buildStart() {
      rmSync(resolve(__dirname, '../internal/panel/web/assets'), { recursive: true, force: true })
    },
  }
}

// 开发环境下把 /admin/* 与 /portal/* 重写到对应入口，保持浏览器地址不变，
// 这样前端路由 base 与生产环境（后端 SPA 回退）一致。
function spaDevFallback(): Plugin {
  return {
    name: 'xnode-spa-dev-fallback',
    configureServer(server) {
      server.middlewares.use((req, _res, next) => {
        const url = req.url || ''
        const path = url.split('?')[0]
        const isAsset = /\.[a-zA-Z0-9]+$/.test(path)
        if (!isAsset && path.startsWith('/admin/')) {
          req.url = '/admin.html'
        } else if (!isAsset && path === '/admin') {
          req.url = '/admin.html'
        } else if (path.startsWith('/portal/')) {
          req.url = '/portal.html'
        } else if (path === '/portal') {
          req.url = '/portal.html'
        }
        next()
      })
    },
  }
}

export default defineConfig({
  plugins: [vue(), spaDevFallback(), cleanAssets()],
  base: '/',
  resolve: {
    alias: { '@': resolve(__dirname, 'src') },
  },
  build: {
    outDir: resolve(__dirname, '../internal/panel/web'),
    emptyOutDir: false,
    rollupOptions: {
      input: {
        admin: resolve(__dirname, 'admin.html'),
        portal: resolve(__dirname, 'portal.html'),
      },
    },
  },
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://127.0.0.1:8080',
      '/sub': 'http://127.0.0.1:8080',
      '/healthz': 'http://127.0.0.1:8080',
    },
  },
})
