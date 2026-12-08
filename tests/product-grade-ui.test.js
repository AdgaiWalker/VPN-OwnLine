const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..');
const BUILT_PAGES = [
  'web/index.html',
  'web/local-setup.html',
  'web/local-vault.html',
  'web/change-password.html',
];

const EMOJI_RE = /[\u{1F300}-\u{1FAFF}\u2600-\u26FF\u2700-\u2705\u2708-\u270D\u2728\u274C\u274E\u2753-\u2755\u2757\u2795-\u2797\u27B0\u27BF]/gu;

function readRel(relPath) {
  return fs.readFileSync(path.join(ROOT, relPath), 'utf8');
}

function walkFiles(dir) {
  const out = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      out.push(...walkFiles(full));
    } else if (entry.isFile()) {
      out.push(full);
    }
  }
  return out;
}

function extractInlineScripts(html) {
  const scripts = [];
  const re = /<script\b([^>]*)>([\s\S]*?)<\/script>/gi;
  let m;
  while ((m = re.exec(html)) !== null) {
    const attrs = m[1] || '';
    const body = m[2] || '';
    if (/\bsrc\s*=/i.test(attrs)) continue;
    const typeMatch = attrs.match(/\btype\s*=\s*["']?([^"'\s>]+)/i);
    if (typeMatch && !/^(?:text\/javascript|application\/javascript|module)$/i.test(typeMatch[1])) {
      continue;
    }
    if (body.trim()) {
      scripts.push(body);
    }
  }
  return scripts;
}

function extractStyles(html) {
  const styles = [];
  const re = /<style\b[^>]*>([\s\S]*?)<\/style>/gi;
  let m;
  while ((m = re.exec(html)) !== null) {
    styles.push(m[1] || '');
  }
  return styles.join('\n');
}

test('all 4 built HTML pages have 0 inline <script> JS syntax errors', () => {
  for (const rel of BUILT_PAGES) {
    const html = readRel(rel);
    const scripts = extractInlineScripts(html);
    assert.ok(scripts.length > 0, `${rel} should contain at least one inline <script>`);
    scripts.forEach((code, idx) => {
      assert.doesNotThrow(
        () => new Function(code),
        `${rel} inline <script> #${idx + 1} has JS syntax error`
      );
    });
  }
});

test('every <form> across all 4 built HTML pages has novalidate', () => {
  let totalForms = 0;
  for (const rel of BUILT_PAGES) {
    const html = readRel(rel);
    const forms = html.match(/<form\b[^>]*>/gi) || [];
    totalForms += forms.length;
    for (const tag of forms) {
      assert.match(
        tag,
        /\bnovalidate\b/i,
        `${rel} has <form> without novalidate: ${tag}`
      );
    }
  }
  assert.ok(totalForms > 0, 'expected at least one <form> across built HTML pages');
});

test('15%-20% viewport frame margin token is defined and applied across all 4 surfaces', () => {
  const tokenDefRe = /--frame-margin-x\s*:\s*[^;]*(?:1[5-9](?:\.\d+)?vw|20(?:\.0+)?vw)/i;
  const directClampRe = /clamp\([^;)]*(?:1[5-9](?:\.\d+)?vw|20(?:\.0+)?vw)[^;)]*\)/i;
  const tokenUseRe = /var\(\s*--frame-margin-x\s*\)/i;

  for (const rel of BUILT_PAGES) {
    const css = extractStyles(readRel(rel));
    const hasTokenDef = tokenDefRe.test(css);
    const hasTokenUse = tokenUseRe.test(css);
    const hasDirectClamp = directClampRe.test(css);

    assert.ok(
      (hasTokenDef && hasTokenUse) || hasDirectClamp,
      `${rel} must define and apply --frame-margin-x (15vw-20vw) or clamp(..., 15vw..20vw, ...)`
    );
  }
});

test('Lucide SVG icons present on primary actions and maintenance disclosures; ZERO emojis in web/src/ and web/change-password.html', () => {
  const icoUseRe = /<svg\b[^>]*\bclass\s*=\s*["'][^"']*\bico\b[^"']*["'][^>]*>\s*<use\b[^>]*href\s*=\s*["']#i-[a-z0-9-]+["'][^>]*\/?>/i;
  const symbolRe = /<symbol\b[^>]*\bid\s*=\s*["']i-[a-z0-9-]+["']/i;

  for (const rel of BUILT_PAGES) {
    const html = readRel(rel);
    assert.match(html, symbolRe, `${rel} must include inline Lucide <symbol id="i-..."> sprite`);
    assert.match(html, icoUseRe, `${rel} must render Lucide <svg class="ico"><use href="#i-..."/></svg> icons`);
  }

  // Verify primary action buttons and maintenance disclosures in index.html use Lucide icons
  const indexHtml = readRel('web/index.html');
  const buttonMatches = indexHtml.match(/<button\b[^>]*class\s*=\s*["'][^"']*(?:btn-pri|btn-primary|primary)[^"']*["'][^>]*>[\s\S]*?<\/button>/gi) || [];
  assert.ok(buttonMatches.length > 0, 'web/index.html should contain primary action buttons');
  assert.ok(
    buttonMatches.some((btn) => icoUseRe.test(btn)),
    'primary action button in web/index.html must include a Lucide SVG icon'
  );

  const summaryMatches = indexHtml.match(/<summary\b[^>]*>[\s\S]*?<\/summary>/gi) || [];
  assert.ok(summaryMatches.length > 0, 'web/index.html should contain maintenance disclosure <summary> elements');
  assert.ok(
    summaryMatches.some((sum) => icoUseRe.test(sum)),
    'maintenance disclosure <summary> in web/index.html must include a Lucide SVG icon'
  );

  // Zero emojis in web/src/ and web/change-password.html
  const srcFiles = walkFiles(path.join(ROOT, 'web/src'));
  const targets = [...srcFiles, path.join(ROOT, 'web/change-password.html')];
  assert.ok(targets.length > 1, 'expected web/src files plus web/change-password.html');

  for (const filePath of targets) {
    const content = fs.readFileSync(filePath, 'utf8');
    const found = content.match(EMOJI_RE);
    assert.equal(
      found,
      null,
      `Found forbidden emoji in ${path.relative(ROOT, filePath)}: ${JSON.stringify(found)}`
    );
  }
});

test('reduced-motion media query zeros transition durations (0ms) across all 4 surfaces', () => {
  const rmRe = /@media\s*\(\s*prefers-reduced-motion\s*:\s*reduce\s*\)/i;
  const zeroDurRe = /(?:transition-duration\s*:\s*0m?s(?:\s*!important)?|--dur-(?:micro|base|panel|slow|fast)\s*:\s*0ms)/i;

  for (const rel of BUILT_PAGES) {
    const css = extractStyles(readRel(rel));
    const idx = css.search(rmRe);
    assert.ok(idx !== -1, `${rel} must define @media (prefers-reduced-motion: reduce)`);
    const slice = css.slice(idx, idx + 800);
    assert.match(
      slice,
      zeroDurRe,
      `${rel} reduced-motion media query must zero transition durations (0ms)`
    );
  }
});
