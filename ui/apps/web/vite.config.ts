import { defineConfig } from "vite";

export default defineConfig({
  esbuild: {
    jsx: "automatic",
    jsxImportSource: "preact",
    jsxDev: false,
  },
  build: {
    outDir: "dist",
    sourcemap: false,
  },
});
