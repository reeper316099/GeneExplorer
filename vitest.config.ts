// Vitest runs the UI's unit and property tests in Node (CI only; building and running the app needs no Node).
import { defineConfig } from 'vitest/config';

export default defineConfig({
  test: {
    environment: 'node',
    include: ['tests/**/*.test.ts'],
    exclude: ['node_modules/**'],
    coverage: {
      provider: 'v8',
      include: ['src/core/**', 'src/ui/**'],
      reporter: ['text', 'json-summary'],
      reportsDirectory: 'scratch/coverage',
    },
  },
});
