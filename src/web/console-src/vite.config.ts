/**
 * Vite 构建与 Vitest 测试配置：
 * - 生产构建以 /console/ 为公共前缀，输出至 ../console/dist 供 Go go:embed 打包；
 * - 开发态将 /console/api/* 与 /healthz 代理到本地 Go 服务（127.0.0.1:7864）。
 */
import path from 'node:path';
import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

export default defineConfig({
  base: '/console/',
  resolve: {
    alias: {
      '@': path.resolve(__dirname, 'src'),
    },
  },
  plugins: [react()],
  build: {
    outDir: '../console/dist',
    emptyOutDir: true,
    assetsDir: 'assets',
    rollupOptions: {
      output: {
        manualChunks: {
          react: ['react', 'react-dom'],
          antd: ['antd', '@ant-design/icons'],
        },
      },
    },
  },
  server: {
    port: 5173,
    proxy: {
      '/console/api': 'http://127.0.0.1:7864',
      '/healthz': 'http://127.0.0.1:7864',
    },
  },
  test: {
    environment: 'jsdom',
    globals: true,
    testTimeout: 30000,
    maxWorkers: 2,
    setupFiles: ['./src/test/setup.ts'],
    coverage: {
      provider: 'v8',
      include: ['src/**/*.{ts,tsx}'],
      exclude: ['src/main.tsx', 'src/vite-env.d.ts', 'src/types/**', 'src/test/**', 'src/api/generated/**'],
      thresholds: {
        statements: 90,
        branches: 90,
        perFile: true,
      },
    },
  },
});
