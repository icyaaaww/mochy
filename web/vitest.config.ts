import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vitest/config'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  plugins: [vue()],
  test: {
    environment: 'jsdom',
    // Reuses one jsdom per worker via node:vm instead of a fresh environment
    // per file, which dominated the run.
    pool: 'vmThreads',
    // A worker restarts between files above this. The default share, RAM /
    // (cores - 1), adds up past the 8GB runner once the main process counts.
    poolOptions: { vmThreads: { memoryLimit: '1.5GB' } },
    include: ['src/**/*.test.ts'],
    exclude: ['node_modules', 'dist', 'e2e'],
    restoreMocks: true,
    clearMocks: true,
    mockReset: true,
    isolate: true,
    setupFiles: ['./src/test/setup.ts'],
    testTimeout: 10000,
    hookTimeout: 10000,
    coverage: {
      provider: 'v8',
      reporter: ['text', 'json', 'html', 'lcov'],
      reportsDirectory: './coverage',
      include: ['src/**/*.{ts,vue}'],
      exclude: [
        'src/**/*.test.ts',
        'src/**/*.spec.ts',
        'src/test/**',
        'src/dev/**',
        'src/main.ts',
        'src/vite-env.d.ts',
        'src/**/*.d.ts',
      ],
      // CI runs with coverage, so these fail a change that adds a lot of untested code. They
      // sit 2-3 points under what the suite measured when they were set (87.7 / 81.7 / 88.0 /
      // 87.7 on 2026-11-07); raise them as coverage grows.
      thresholds: {
        lines: 85,
        functions: 79,
        branches: 85,
        statements: 85,
      },
    },
  },
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
})
