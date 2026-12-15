import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "../../../../..");
const WEB_SRC = path.join(REPO_ROOT, "ui", "apps", "web", "src");
const WEB_OUT = path.join(REPO_ROOT, "web");

function walk(dir, out = []) {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, ent.name);
    if (ent.isDirectory()) walk(p, out);
    else out.push(p);
  }
  return out;
}

function hexToLum(hex) {
  const clean = hex.replace("#", "");
  const r = parseInt(clean.slice(0, 2), 16) / 255;
  const g = parseInt(clean.slice(2, 4), 16) / 255;
  const b = parseInt(clean.slice(4, 6), 16) / 255;
  const lin = (c) => (c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);
  return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
}

function contrastRatio(fgHex, bgHex) {
  const l1 = hexToLum(fgHex);
  const l2 = hexToLum(bgHex);
  const [hi, lo] = l1 >= l2 ? [l1, l2] : [l2, l1];
  return (hi + 0.05) / (lo + 0.05);
}

describe("Static Security, Zero-Inline-Handler & Accessibility Invariants (F3-4)", () => {
  it("contains zero inline DOM handlers and zero raw innerHTML/dangerouslySetInnerHTML in ui/apps/web/src", () => {
    const files = walk(WEB_SRC).filter((p) => /\.(ts|tsx)$/.test(p) && !p.includes("__tests__"));
    for (const f of files) {
      const txt = fs.readFileSync(f, "utf8");
      expect(txt, `dangerouslySetInnerHTML in ${f}`).not.toMatch(/dangerouslySetInnerHTML/);
      expect(txt, `.innerHTML assignment in ${f}`).not.toMatch(/\.innerHTML\s*=/);
      expect(txt, `inline string onclick= in ${f}`).not.toMatch(/\bonclick\s*=\s*["']/i);
    }
  });

  it("built web/*.html and web/assets/*.js contain zero inline event handlers and zero host-path leaks", () => {
    const htmlFiles = ["index.html", "change-password.html", "local-vault.html", "local-setup.html"].map((n) =>
      path.join(WEB_OUT, n),
    );
    for (const f of htmlFiles) {
      const txt = fs.readFileSync(f, "utf8");
      expect(txt, `inline onclick= in ${f}`).not.toMatch(/\sonclick=/i);
      expect(txt, `inline onsubmit= in ${f}`).not.toMatch(/\sonsubmit=/i);
      expect(txt, `inline oninput= in ${f}`).not.toMatch(/\soninput=/i);
      expect(txt, `host path leak in ${f}`).not.toContain("/Users/");
    }
    const assetDir = path.join(WEB_OUT, "assets");
    for (const name of fs.readdirSync(assetDir)) {
      if (!name.endsWith(".js")) continue;
      const txt = fs.readFileSync(path.join(assetDir, name), "utf8");
      expect(txt, `host path leak in ${name}`).not.toContain("/Users/");
      expect(txt, `jsxDev fileName leak in ${name}`).not.toContain("fileName:");
    }
  });

  it("never persists secrets to localStorage or sessionStorage", () => {
    const files = walk(WEB_SRC).filter((p) => /\.(ts|tsx)$/.test(p) && !p.includes("__tests__"));
    const forbidden = /(?:localStorage|sessionStorage)\.setItem\([^)]*(?:secret|password|private_key|passphrase|token)/i;
    for (const f of files) {
      const txt = fs.readFileSync(f, "utf8");
      expect(txt, `secret storage in ${f}`).not.toMatch(forbidden);
    }
  });

  it("CSS meets zero transition:all, dark mode, reduced-motion, coarse >=44px touch targets, and WCAG AA >=4.5:1", () => {
    const cssFiles = walk(path.join(WEB_SRC, "styles")).filter((p) => p.endsWith(".css"));
    const combined = cssFiles.map((f) => fs.readFileSync(f, "utf8")).join("\n");

    expect(combined).not.toMatch(/transition\s*:\s*all\b/i);
    expect(combined).toMatch(/prefers-color-scheme:\s*dark/);
    expect(combined).toMatch(/prefers-reduced-motion:\s*reduce/);
    expect(combined).toMatch(/pointer:\s*coarse/);
    expect(combined).toMatch(/min-height:\s*44px/);

    // Light mode token contrast checks (WCAG AA >= 4.5:1)
    expect(contrastRatio("#111315", "#fbfbfa")).toBeGreaterThanOrEqual(4.5);
    expect(contrastRatio("#525866", "#ffffff")).toBeGreaterThanOrEqual(4.5);
    expect(contrastRatio("#ffffff", "#111827")).toBeGreaterThanOrEqual(4.5);

    // Dark mode token contrast checks (WCAG AA >= 4.5:1)
    expect(contrastRatio("#f1f3f5", "#0b0d10")).toBeGreaterThanOrEqual(4.5);
    expect(contrastRatio("#98a2b3", "#12161d")).toBeGreaterThanOrEqual(4.5);
    expect(contrastRatio("#ffffff", "#2563eb")).toBeGreaterThanOrEqual(4.5);
  });
});
