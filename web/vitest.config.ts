import { defineConfig } from 'vitest/config'

export default defineConfig({
  test: {
    environment: 'jsdom',
    include: ['src/**/__tests__/**/*.test.ts'],
    coverage: {
      provider: 'v8',
      include: ['src/utils/**/*.ts', 'src/themes/**/*.ts', 'src/api/client.ts'],
      exclude: ['src/**/__tests__/**'],
      reporter: ['text', 'json-summary'],
    },
  },
})
