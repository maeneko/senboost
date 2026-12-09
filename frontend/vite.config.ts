import { resolve } from 'node:path'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import wails from '@wailsio/runtime/plugins/vite'

// https://vitejs.dev/config/
export default defineConfig(({ mode }) => {
  const lab = mode === 'lab'

  return {
    server: {
      host: '127.0.0.1',
      port: Number(process.env.WAILS_VITE_PORT) || 9245,
      strictPort: true,
    },
    plugins: [react(), wails('./bindings')],
    resolve: lab
      ? {
          alias: [
            // The browser lab replaces the Wails transport and the generated
            // services with in-memory mocks. Production keeps the real modules.
            { find: /^@wailsio\/runtime$/, replacement: resolve(__dirname, 'src/lab/mock/runtime.ts') },
            {
              find: '../bindings/github.com/maeneko/senboost/internal/app/services',
              replacement: resolve(__dirname, 'src/lab/mock/services.ts'),
            },
            {
              find: '../../bindings/github.com/maeneko/senboost/internal/app/services',
              replacement: resolve(__dirname, 'src/lab/mock/services.ts'),
            },
          ],
        }
      : undefined,
    build: {
      rollupOptions: {
        input: {
          main: resolve(__dirname, 'index.html'),
          setup: resolve(__dirname, 'setup.html'),
        },
      },
    },
  }
})
