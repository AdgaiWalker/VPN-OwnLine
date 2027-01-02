import { defineConfig } from "vitest/config";

export default defineConfig({
  esbuild: {
    jsx: "automatic",
    jsxImportSource: "preact",
  },
  test: {
    include: [
      "apps/*/src/**/__tests__/**/*.test.{ts,tsx,mjs}",
    ],
    setupFiles: ["./vitest.setup.ts"],
    environment: "happy-dom",
    testTimeout: 15000,
  },
});
