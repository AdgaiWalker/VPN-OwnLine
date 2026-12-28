#!/usr/bin/env node
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { build, createServer } from "vite";
import { h } from "preact";
import renderToString from "preact-render-to-string";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const UI_ROOT = path.resolve(__dirname, "..");
const REPO_ROOT = path.resolve(UI_ROOT, "..");
const WEB_APP_ROOT = path.join(UI_ROOT, "apps", "web");
const OUT_DIR = path.join(REPO_ROOT, "web");
const OUT_ASSETS_DIR = path.join(OUT_DIR, "assets");

const FAVICON =
  "data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 32 32'%3E%3Crect width='32' height='32' rx='8' fill='%23111827'/%3E%3Cpath d='M9 11.5C6.5 11.5 4.8 13.4 4.8 16C4.8 18.6 6.5 20.5 9 20.5C12.8 20.5 15.6 16 16 16C16.4 16 19.2 20.5 23 20.5C25.5 20.5 27.2 18.6 27.2 16C27.2 13.4 25.5 11.5 23 11.5C19.2 11.5 16.4 16 16 16C15.6 16 12.8 11.5 9 11.5Z' fill='none' stroke='%23fff' stroke-width='2.6' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E";

const CADDY_ENTRIES = [
  {
    name: "dashboard",
    outFile: "index.html",
    lang: "zh-CN",
    title: "长青 · 个人专线控制台",
    extraMeta: '<meta name="referrer" content="no-referrer">',
    componentPath: "/src/pages/DashboardApp.tsx",
    componentExport: "DashboardApp",
    entryFile: path.join(WEB_APP_ROOT, "src", "entries", "dashboard.tsx"),
    manifestKey: "src/entries/dashboard.tsx",
    icons: [
      "activity",
      "alert",
      "arrow-left",
      "check",
      "chevron-down",
      "copy",
      "download",
      "external-link",
      "eye",
      "eye-off",
      "globe",
      "hard-drive",
      "home",
      "lock",
      "mail",
      "message-square",
      "plus",
      "qr",
      "refresh",
      "server",
      "settings",
      "shield",
      "smartphone",
      "upload",
      "user",
      "x",
      "zap",
      "pencil",
      "trash-2",
      "power",
      "wifi",
      "monitor",
      "link",
      "chevron-right",
      "gauge",
      "more-horizontal",
    ],
  },
  {
    name: "change-password",
    outFile: "change-password.html",
    lang: "en",
    title: "Account Settings · Evergreen",
    extraMeta: '<meta name="referrer" content="no-referrer">',
    componentPath: "/src/pages/ChangePasswordApp.tsx",
    componentExport: "ChangePasswordApp",
    entryFile: path.join(WEB_APP_ROOT, "src", "entries", "change-password.tsx"),
    manifestKey: "src/entries/change-password.tsx",
    icons: ["lock", "user", "chevron-down", "arrow-left", "eye", "eye-off"],
  },
];

const EMBED_ENTRIES = [
  {
    name: "local-vault",
    outFile: "local-vault.html",
    lang: "zh-CN",
    title: "长青 · 本机安全凭据输入",
    extraMeta: "",
    componentPath: "/src/pages/LocalVaultApp.tsx",
    componentExport: "LocalVaultApp",
    entryFile: path.join(WEB_APP_ROOT, "src", "entries", "local-vault.tsx"),
    icons: ["lock", "shield", "check", "eye", "eye-off"],
  },
  {
    name: "local-setup",
    outFile: "local-setup.html",
    lang: "zh-CN",
    title: "长青",
    extraMeta: "",
    componentPath: "/src/pages/LocalSetupApp.tsx",
    componentExport: "LocalSetupApp",
    entryFile: path.join(WEB_APP_ROOT, "src", "entries", "local-setup.tsx"),
    icons: [
      "zap",
      "server",
      "arrow-left",
      "terminal",
      "cloud",
      "shield",
      "check",
      "copy",
      "qr",
      "refresh",
      "external-link",
      "eye",
      "eye-off",
    ],
  },
];

async function prerenderAll() {
  const server = await createServer({
    root: WEB_APP_ROOT,
    logLevel: "silent",
    server: { middlewareMode: true, hmr: false },
    appType: "custom",
    esbuild: {
      jsx: "automatic",
      jsxImportSource: "preact",
      jsxDev: false,
    },
  });
  try {
    const iconMod = await server.ssrLoadModule("/../../packages/ui-kit/src/components/IconSprite.ts");
    const renderIconSpriteHtml = iconMod.renderIconSpriteHtml;
    const map = new Map();
    for (const spec of [...CADDY_ENTRIES, ...EMBED_ENTRIES]) {
      const mod = await server.ssrLoadModule(spec.componentPath);
      const Comp = mod[spec.componentExport];
      map.set(spec.name, {
        ssrBody: renderToString(h(Comp, null)),
        sprite: renderIconSpriteHtml(spec.icons),
      });
    }
    return map;
  } finally {
    await server.close();
  }
}

function collectManifestAssets(manifest, key, visited = new Set(), out = { css: new Set(), imports: new Set() }) {
  if (visited.has(key)) return out;
  visited.add(key);
  const entry = manifest[key];
  if (!entry) return out;
  for (const css of entry.css || []) out.css.add(css);
  for (const imp of entry.imports || []) {
    const impEntry = manifest[imp];
    if (impEntry?.file) out.imports.add(impEntry.file);
    collectManifestAssets(manifest, imp, visited, out);
  }
  return out;
}

async function buildCaddyMultiEntry(prerenderedMap) {
  const tmpDir = path.join(WEB_APP_ROOT, ".tmp-build-caddy");
  fs.rmSync(tmpDir, { recursive: true, force: true });

  await build({
    root: WEB_APP_ROOT,
    mode: "production",
    base: "/",
    logLevel: "silent",
    esbuild: {
      jsx: "automatic",
      jsxImportSource: "preact",
      jsxDev: false,
      drop: ["debugger"],
      legalComments: "none",
    },
    build: {
      outDir: tmpDir,
      emptyOutDir: true,
      sourcemap: false,
      minify: "esbuild",
      cssMinify: true,
      target: "es2022",
      manifest: true,
      cssCodeSplit: true,
      rollupOptions: {
        input: Object.fromEntries(CADDY_ENTRIES.map((e) => [e.name, e.entryFile])),
        output: {
          format: "es",
          entryFileNames: "assets/[name]-[hash].js",
          chunkFileNames: "assets/[name]-[hash].js",
          assetFileNames: "assets/[name]-[hash][extname]",
          manualChunks(id) {
            if (id.includes("node_modules/preact") || id.includes("node_modules/@preact")) {
              return "vendor-preact";
            }
            return undefined;
          },
        },
      },
    },
  });

  const manifestPath = path.join(tmpDir, ".vite", "manifest.json");
  const manifest = JSON.parse(fs.readFileSync(manifestPath, "utf8"));
  const assetsTmpDir = path.join(tmpDir, "assets");
  const assetFiles = new Map();
  for (const fname of fs.readdirSync(assetsTmpDir).sort()) {
    const full = path.join(assetsTmpDir, fname);
    if (!fs.statSync(full).isFile()) continue;
    const content = fs.readFileSync(full, "utf8");
    if (fname.endsWith(".js") && (content.includes("fileName:") || content.includes(REPO_ROOT))) {
      throw new Error(`assets/${fname} leaked development JSX metadata or host path`);
    }
    assetFiles.set(fname, content);
  }

  const htmlOutputs = new Map();
  for (const spec of CADDY_ENTRIES) {
    const entry = manifest[spec.manifestKey];
    if (!entry) throw new Error(`Manifest missing ${spec.manifestKey}`);
    const deps = collectManifestAssets(manifest, spec.manifestKey);
    const cssTags = [...deps.css]
      .sort()
      .map((href) => `<link rel="stylesheet" href="/${href}">`);
    const preloadTags = [...deps.imports]
      .sort()
      .map((href) => `<link rel="modulepreload" href="/${href}">`);
    const prerendered = prerenderedMap.get(spec.name);
    const html = [
      "<!doctype html>",
      `<html lang="${spec.lang}">`,
      "<head>",
      '<meta charset="utf-8">',
      '<meta name="viewport" content="width=device-width,initial-scale=1">',
      '<meta name="color-scheme" content="light dark">',
      ...(spec.extraMeta ? [spec.extraMeta] : []),
      `<link rel="icon" type="image/svg+xml" href="${FAVICON}">`,
      `<title>${spec.title}</title>`,
      ...cssTags,
      ...preloadTags,
      "</head>",
      "<body>",
      prerendered.sprite,
      `<div id="root">${prerendered.ssrBody}</div>`,
      `<script type="module" src="/${entry.file}"></script>`,
      "</body>",
      "</html>",
      "",
    ]
      .join("\n")
      .replace(/\r\n/g, "\n");
    htmlOutputs.set(spec.outFile, html);
  }

  fs.rmSync(tmpDir, { recursive: true, force: true });
  return { htmlOutputs, assetFiles };
}

async function buildSingleEntry(spec, prerendered) {
  const tmpDir = path.join(WEB_APP_ROOT, `.tmp-build-${spec.name}`);
  fs.rmSync(tmpDir, { recursive: true, force: true });

  await build({
    root: WEB_APP_ROOT,
    mode: "production",
    logLevel: "silent",
    esbuild: {
      jsx: "automatic",
      jsxImportSource: "preact",
      jsxDev: false,
      drop: ["debugger"],
      legalComments: "none",
    },
    build: {
      outDir: tmpDir,
      emptyOutDir: true,
      sourcemap: false,
      minify: "esbuild",
      cssMinify: true,
      target: "es2022",
      cssCodeSplit: false,
      assetsInlineLimit: 100000000,
      rollupOptions: {
        input: spec.entryFile,
        output: {
          format: "iife",
          inlineDynamicImports: true,
          entryFileNames: "bundle.js",
          assetFileNames: "bundle.[ext]",
        },
      },
    },
  });

  const jsCode = fs.readFileSync(path.join(tmpDir, "bundle.js"), "utf8").trim();
  const cssPath = path.join(tmpDir, "bundle.css");
  const cssCode = fs.existsSync(cssPath) ? fs.readFileSync(cssPath, "utf8").trim() : "";
  fs.rmSync(tmpDir, { recursive: true, force: true });

  if (jsCode.includes("fileName:") || jsCode.includes(REPO_ROOT)) {
    throw new Error(`${spec.outFile} leaked development JSX metadata or host path`);
  }

  const html = [
    "<!doctype html>",
    `<html lang="${spec.lang}">`,
    "<head>",
    '<meta charset="utf-8">',
    '<meta name="viewport" content="width=device-width,initial-scale=1">',
    '<meta name="color-scheme" content="light dark">',
    ...(spec.extraMeta ? [spec.extraMeta] : []),
    `<link rel="icon" type="image/svg+xml" href="${FAVICON}">`,
    `<title>${spec.title}</title>`,
    `<style>${cssCode}</style>`,
    "</head>",
    "<body>",
    prerendered.sprite,
    `<div id="root">${prerendered.ssrBody}</div>`,
    `<script>${jsCode}</script>`,
    "</body>",
    "</html>",
    "",
  ].join("\n");

  return html.replace(/\r\n/g, "\n");
}

async function buildBackupCryptoGlobal() {
  const tmpDir = path.join(WEB_APP_ROOT, ".tmp-build-backup-crypto");
  fs.rmSync(tmpDir, { recursive: true, force: true });
  const entry = path.join(UI_ROOT, "packages", "core-sdk", "src", "domain", "backup-crypto.ts");

  await build({
    root: WEB_APP_ROOT,
    mode: "production",
    logLevel: "silent",
    esbuild: { drop: ["debugger"], legalComments: "none" },
    build: {
      outDir: tmpDir,
      emptyOutDir: true,
      sourcemap: false,
      minify: "esbuild",
      target: "es2022",
      lib: {
        entry,
        name: "OwnlineBackupCrypto",
        formats: ["iife"],
        fileName: () => "backup-crypto.js",
      },
    },
  });

  const rawCode = fs.readFileSync(path.join(tmpDir, "backup-crypto.js"), "utf8").replace(/\r\n/g, "\n").trim();
  const code = `${rawCode}\nif(typeof globalThis!=="undefined"){globalThis.OwnlineBackupCrypto=OwnlineBackupCrypto;}\n`;
  fs.rmSync(tmpDir, { recursive: true, force: true });
  return code;
}

async function main() {
  const checkOnly = process.argv.includes("--check");
  const prerenderedMap = await prerenderAll();
  process.env.NODE_ENV = "production";

  // Pass 1: Caddy multi-entry shared build (index.html + change-password.html + web/assets/*.{js,css})
  const caddy = await buildCaddyMultiEntry(prerenderedMap);
  if (checkOnly) {
    for (const [outFile, html] of caddy.htmlOutputs.entries()) {
      const target = path.join(OUT_DIR, outFile);
      const cur = fs.existsSync(target) ? fs.readFileSync(target, "utf8").replace(/\r\n/g, "\n") : "";
      if (cur !== html) {
        console.error(`FAIL [ui-caddy] ${outFile} is out of sync with ui/ sources.`);
        process.exitCode = 1;
      }
    }
    const existingAssets = fs.existsSync(OUT_ASSETS_DIR)
      ? fs
          .readdirSync(OUT_ASSETS_DIR)
          .filter((f) => (f.endsWith(".js") || f.endsWith(".css")) && fs.statSync(path.join(OUT_ASSETS_DIR, f)).isFile())
          .sort()
      : [];
    const expectedAssets = [...caddy.assetFiles.keys()].sort();
    if (JSON.stringify(existingAssets) !== JSON.stringify(expectedAssets)) {
      console.error(`FAIL [ui-caddy] web/assets/*.{js,css} mismatch: got ${existingAssets.join(", ")} want ${expectedAssets.join(", ")}`);
      process.exitCode = 1;
    }
    for (const [fname, content] of caddy.assetFiles.entries()) {
      const target = path.join(OUT_ASSETS_DIR, fname);
      const cur = fs.existsSync(target) ? fs.readFileSync(target, "utf8") : "";
      if (cur !== content) {
        console.error(`FAIL [ui-caddy] web/assets/${fname} content mismatch.`);
        process.exitCode = 1;
      }
    }
  } else {
    fs.mkdirSync(OUT_ASSETS_DIR, { recursive: true });
    // Prune stale top-level hashed .js/.css while preserving subdirectories like assets/icons/
    for (const entry of fs.readdirSync(OUT_ASSETS_DIR)) {
      const full = path.join(OUT_ASSETS_DIR, entry);
      if (fs.statSync(full).isFile() && (entry.endsWith(".js") || entry.endsWith(".css"))) {
        fs.unlinkSync(full);
      }
    }
    for (const [fname, content] of caddy.assetFiles.entries()) {
      const target = path.join(OUT_ASSETS_DIR, fname);
      fs.writeFileSync(target, content, "utf8");
      console.log(`Built ${target} (${Buffer.byteLength(content, "utf8")} B)`);
    }
    for (const [outFile, html] of caddy.htmlOutputs.entries()) {
      const target = path.join(OUT_DIR, outFile);
      fs.writeFileSync(target, html, "utf8");
      console.log(`Built ${target} (${Buffer.byteLength(html, "utf8")} B)`);
    }
  }

  // Pass 2: Standalone single-file HTML entries for Go //go:embed
  for (const spec of EMBED_ENTRIES) {
    const html = await buildSingleEntry(spec, prerenderedMap.get(spec.name));
    const target = path.join(OUT_DIR, spec.outFile);
    if (checkOnly) {
      const cur = fs.existsSync(target) ? fs.readFileSync(target, "utf8").replace(/\r\n/g, "\n") : "";
      if (cur !== html) {
        console.error(`FAIL [ui-singlefile] ${spec.outFile} is out of sync with ui/ sources.`);
        process.exitCode = 1;
      }
    } else {
      fs.writeFileSync(target, html, "utf8");
      console.log(`Built ${target} (${Buffer.byteLength(html, "utf8")} B)`);
    }
  }

  // Pass 3: Standalone web/backup-crypto.js
  const backupCryptoCode = await buildBackupCryptoGlobal();
  const backupTarget = path.join(OUT_DIR, "backup-crypto.js");
  if (checkOnly) {
    const cur = fs.existsSync(backupTarget) ? fs.readFileSync(backupTarget, "utf8").replace(/\r\n/g, "\n") : "";
    if (cur !== backupCryptoCode) {
      console.error("FAIL [ui-backup-crypto] web/backup-crypto.js is out of sync with ui/ sources.");
      process.exitCode = 1;
    }
  } else {
    fs.writeFileSync(backupTarget, backupCryptoCode, "utf8");
    console.log(`Built ${backupTarget} (${Buffer.byteLength(backupCryptoCode, "utf8")} B)`);
  }

  if (checkOnly && !process.exitCode) {
    console.log("OK: All Vite/Preact web entries and shared Caddy assets are up to date.");
  }
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
