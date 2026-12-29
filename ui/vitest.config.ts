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
    environment: "happy-dom",
  },
});
