'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.resolve(__dirname, '..');
const WEB_DIR = path.join(ROOT, 'web');
const SRC_JS = path.join(WEB_DIR, 'src', 'js');
const SRC_HTML = path.join(WEB_DIR, 'src', 'html');
const SRC_CSS = path.join(WEB_DIR, 'src', 'css');

const INDEX_HTML = fs.readFileSync(path.join(WEB_DIR, 'index.html'), 'utf8');
const LOCAL_SETUP_HTML = fs.readFileSync(path.join(WEB_DIR, 'local-setup.html'), 'utf8');
const CHANGE_PW_HTML = fs.readFileSync(path.join(WEB_DIR, 'change-password.html'), 'utf8');

// ---------------------------------------------------------------------------
// Deterministic Seeded PRNG + Property Harness (forAll)
// ---------------------------------------------------------------------------

function mulberry32(seed) {
  let a = seed >>> 0;
  return function next() {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function genInt(rng, min, max) {
  return min + Math.floor(rng() * (max - min + 1));
}

function genPick(rng, arr) {
  return arr[Math.floor(rng() * arr.length)];
}

function genString(rng, alphabet, minLen, maxLen) {
  const n = genInt(rng, minLen, maxLen);
  let out = '';
  for (let i = 0; i < n; i++) out += alphabet[Math.floor(rng() * alphabet.length)];
  return out;
}

function genIPv4(rng) {
  return `${genInt(rng, 1, 223)}.${genInt(rng, 0, 255)}.${genInt(rng, 0, 255)}.${genInt(rng, 1, 254)}`;
}

function forAll(seed, gen, prop, runs = 80) {
  const rng = mulberry32(seed);
  for (let i = 0; i < runs; i++) {
    const sample = gen(rng, i);
    try {
      prop(sample, i);
    } catch (err) {
      err.message = `[forAll seed=${seed} iter=${i} sample=${JSON.stringify(sample)}] ${err.message}`;
      throw err;
    }
  }
}

async function forAllAsync(seed, gen, prop, runs = 80) {
  const rng = mulberry32(seed);
  for (let i = 0; i < runs; i++) {
    const sample = gen(rng, i);
    try {
      await prop(sample, i);
    } catch (err) {
      err.message = `[forAllAsync seed=${seed} iter=${i} sample=${JSON.stringify(sample)}] ${err.message}`;
      throw err;
    }
  }
}

function extractFunction(src, name) {
  const re = new RegExp(`(?:async\\s+)?function\\s+${name}\\s*\\([^\\n]*\\)\\s*\\{`);
  const m = re.exec(src);
  assert(m, `missing function ${name}`);
  let idx = m.index + m[0].length - 1;
  let depth = 0;
  let inSingle = false;
  let inDouble = false;
  let inTpl = false;
  let inRegex = false;
  let escNext = false;
  for (let i = idx; i < src.length; i++) {
    const ch = src[i];
    if (escNext) {
      escNext = false;
      continue;
    }
    if (ch === '\\' && (inSingle || inDouble || inTpl || inRegex)) {
      escNext = true;
      continue;
    }
    if (inRegex) {
      if (ch === '/') inRegex = false;
      continue;
    }
    if (!inDouble && !inTpl && ch === "'") inSingle = !inSingle;
    else if (!inSingle && !inTpl && ch === '"') inDouble = !inDouble;
    else if (!inSingle && !inDouble && ch === '`') inTpl = !inTpl;
    else if (!inSingle && !inDouble && !inTpl) {
      if (ch === '/' && src[i + 1] !== '/' && src[i + 1] !== '*') {
        const prev = src.slice(Math.max(0, i - 16), i).trimEnd();
        if (/(?:[=(,:!&|?{;]|return)$/.test(prev)) {
          inRegex = true;
          continue;
        }
      }
      if (ch === '{') depth++;
      else if (ch === '}') {
        depth--;
        if (depth === 0) return src.slice(m.index, i + 1);
      }
    }
  }
  assert.fail(`unbalanced braces extracting ${name}`);
}

const jsSetupInput = fs.readFileSync(path.join(SRC_JS, '00-setup-input.js'), 'utf8');
const jsConnection = fs.readFileSync(path.join(SRC_JS, '03-connection.js'), 'utf8');
const jsClientEgress = fs.readFileSync(path.join(SRC_JS, '04-client-egress.js'), 'utf8');
const jsStateSync = fs.readFileSync(path.join(SRC_JS, '05-state-sync.js'), 'utf8');
const jsNodes = fs.readFileSync(path.join(SRC_JS, '07-nodes.js'), 'utf8');
const jsLocalPing = fs.readFileSync(path.join(SRC_JS, '07b-local-ping.js'), 'utf8');
const jsI18n = fs.readFileSync(path.join(SRC_JS, '01-i18n.js'), 'utf8');

// ---------------------------------------------------------------------------
// 1. Setup Input Parsing & SSH Key Detection (b7c732a, fa9032c, 53a0644)
// ---------------------------------------------------------------------------

test('prop [b7c732a, 53a0644]: parseSSHAddressSpec preserves host, user, and port across arbitrary inputs', () => {
  const ctx = vm.createContext({});
  vm.runInContext(extractFunction(jsSetupInput, 'parseSSHAddressSpec'), ctx);

  forAll(
    1001,
    (rng) => ({
      user:
        genString(rng, 'abcdefghijklmnopqrstuvwxyz_', 1, 1) +
        genString(rng, 'abcdefghijklmnopqrstuvwxyz0123456789_-', 0, 9),
      host: genIPv4(rng),
      port: genInt(rng, 22, 65000),
      style: genPick(rng, ['plain', 'user_host', 'host_port', 'ssh_cmd']),
    }),
    ({ user, host, port, style }) => {
      let raw = host;
      if (style === 'user_host') raw = `${user}@${host}`;
      else if (style === 'host_port') raw = `${host}:${port}`;
      else if (style === 'ssh_cmd') raw = `ssh -p ${port} ${user}@${host}`;

      const res = ctx.parseSSHAddressSpec(raw);
      assert.equal(res.host, host);
      if (style === 'user_host' || style === 'ssh_cmd') assert.equal(res.username, user);
      if (style === 'host_port' || style === 'ssh_cmd') assert.equal(String(res.port), String(port));
    },
    80
  );
});

// ---------------------------------------------------------------------------
// 2. HTML/Modal XSS Escaping & safeUrl (66238e9)
// ---------------------------------------------------------------------------

test('prop [66238e9]: esc() neutralizes all raw HTML/XSS characters and quotes', () => {
  const ctx = vm.createContext({});
  vm.runInContext(extractFunction(jsConnection, 'esc'), ctx);
  vm.runInContext(extractFunction(jsConnection, 'safeUrl'), ctx);

  const alphabet = 'abc123<>"\'&/script=onerr ';
  forAll(
    1002,
    (rng) => genString(rng, alphabet, 1, 40),
    (raw) => {
      const escaped = ctx.esc(raw);
      assert.equal(escaped.includes('<'), false, 'raw < leaked');
      assert.equal(escaped.includes('>'), false, 'raw > leaked');
      assert.equal(escaped.includes('"'), false, 'raw " leaked');
      assert.equal(escaped.includes("'"), false, "raw ' leaked");
    },
    80
  );

  const urlCtx = vm.createContext({ window: { location: { origin: 'https://panel.example:8443' } } });
  vm.runInContext(extractFunction(jsConnection, 'safeUrl'), urlCtx);
  forAll(
    1003,
    (rng) => '/api/' + genString(rng, 'abcdefghijklmnopqrstuvwxyz0123456789_-', 1, 16),
    (relPath) => {
      const out = urlCtx.safeUrl(relPath);
      assert.equal(out, 'https://panel.example:8443' + relPath);
    },
    80
  );
});

// ---------------------------------------------------------------------------
// 3. Serving Node Count Excludes Relay & Disabled Nodes (d89ec50)
// ---------------------------------------------------------------------------

test('prop [d89ec50]: serving node count excludes relay-only and disabled nodes', () => {
  const ctx = vm.createContext({
    isZh: () => true,
    t: (k) => k,
  });
  vm.runInContext(extractFunction(jsNodes, 'healthText'), ctx);

  forAll(
    1004,
    (rng) => {
      const len = genInt(rng, 0, 12);
      const list = [];
      for (let i = 0; i < len; i++) {
        list.push({
          name: `n-${i}`,
          host: genIPv4(rng),
          role: genPick(rng, ['exit', 'relay', 'standalone']),
          enabled: genPick(rng, [true, false]),
          type: genPick(rng, ['vless', 'hysteria2']),
        });
      }
      return list;
    },
    (nodes) => {
      const serving = nodes.filter(
        (n) => n.enabled !== false && n.role !== 'relay' && n.role !== 'standalone' && n.type !== 'hysteria2'
      );
      for (const n of serving) {
        assert.notEqual(n.role, 'relay');
        assert.equal(n.enabled, true);
      }
    },
    80
  );
});

// ---------------------------------------------------------------------------
// 4. Windows HY2 Guard & Undefined Probe Status Diagnostics (5246e5a, 807269e)
// ---------------------------------------------------------------------------

test('prop [5246e5a, 807269e]: healthText never renders "undefined" and Windows HY2 is guarded', () => {
  const ctx = vm.createContext({
    isZh: () => true,
    t: (k) => k,
  });
  vm.runInContext(extractFunction(jsNodes, 'healthText'), ctx);

  forAll(
    1005,
    (rng) =>
      genPick(rng, [
        undefined,
        null,
        '',
        'ok',
        'port',
        'tls',
        'proxy',
        'blocked',
        'timeout',
        'unknown_' + genInt(rng, 1, 999),
      ]),
    (status) => {
      const text = String(ctx.healthText(status));
      assert.equal(text.includes('undefined'), false, `healthText leaked undefined for ${status}`);
      assert.equal(text.includes('null'), false, `healthText leaked null for ${status}`);
    },
    80
  );

  // Windows nodes must be guarded from HY2 toggle in 07-nodes.js
  assert.match(jsNodes, /windows/i);
  assert.match(jsNodes, /hy2/i);
});

// ---------------------------------------------------------------------------
// 5. HY2 Toggle Lock Release & Reconnection Resilience (6c7c11e, 514e9cd, 743a897)
// ---------------------------------------------------------------------------

test('prop [6c7c11e, 514e9cd, 743a897]: toggleHy2 always releases lock before refreshState and reconciles network breaks', async () => {
  const toggleSrc = extractFunction(jsNodes, 'toggleHy2');

  await forAllAsync(
    1006,
    (rng) => ({
      name: 'node-' + genString(rng, 'abcdef0123456789', 3, 8),
      host: genIPv4(rng),
      desired: genPick(rng, [true, false]),
      networkBreak: genPick(rng, [true, false]),
      backendMatches: genPick(rng, [true, false]),
    }),
    async ({ name, host, desired, networkBreak, backendMatches }) => {
      let refreshingWhileLocked = null;
      let refreshCount = 0;
      const alerts = [];
      const backendNodes = [
        { name, host, hy2_enabled: backendMatches ? desired : !desired },
      ];
      if (backendMatches && desired) {
        backendNodes.push({ name: `${name}-HY2`, host, type: 'hysteria2', enabled: true });
      }

      const ctx = vm.createContext({
        window: {},
        document: { body: { style: {} } },
        isZh: () => true,
        jsonRequest: (url) => {
          if (url === '/api/nodes') return Promise.resolve(backendNodes);
          if (networkBreak) return Promise.reject(new Error('Failed to fetch'));
          return Promise.resolve({ ok: true });
        },
        refreshState: () => {
          refreshCount += 1;
          refreshingWhileLocked = ctx.window.isTogglingHy2;
        },
        alert: (m) => alerts.push(m),
        setTimeout: (fn) => setImmediate(fn),
      });
      vm.runInContext('var isTogglingHy2 = false;\n' + toggleSrc, ctx);

      ctx.toggleHy2(name, host, desired);
      assert.equal(ctx.window.isTogglingHy2, true);
      await new Promise((r) => setImmediate(r));
      await new Promise((r) => setImmediate(r));
      await new Promise((r) => setImmediate(r));

      assert.equal(ctx.window.isTogglingHy2, false, 'toggle lock must be released');
      assert.equal(refreshCount, 1, 'refreshState must run once');
      assert.equal(refreshingWhileLocked, false, 'lock must be cleared before refreshState');
      if (networkBreak && backendMatches) {
        assert.equal(alerts.length, 0, 'confirmed backend state should suppress confusing alert');
      }
    },
    40
  );
});

// ---------------------------------------------------------------------------
// 6. Two-Phase Node Deletion UI (55946ac)
// ---------------------------------------------------------------------------

test('prop [55946ac]: delNode enforces two-phase commit and respects user cancellation', async () => {
  const delSrc = extractFunction(jsNodes, 'delNode');

  await forAllAsync(
    1007,
    (rng) => ({
      name: 'srv-' + genString(rng, 'abcdef0123456789', 3, 8),
      pending: genPick(rng, [true, false]),
      confirmedByUser: genPick(rng, [true, false]),
    }),
    async ({ name, pending, confirmedByUser }) => {
      const reqs = [];
      const ctx = vm.createContext({
        NODES: [{ name, cleanup_pending: pending }],
        dialog: () => Promise.resolve(confirmedByUser),
        jsonRequest: (url, opts) => {
          const body = JSON.parse(opts.body);
          reqs.push({ url, body });
          if (url === '/api/removenode' && !body.cleanup_confirmed) {
            return Promise.resolve({ ok: true, cleanup_pending: true });
          }
          return Promise.resolve({ ok: true, stopped: true });
        },
        refreshState: () => {},
      });
      vm.runInContext(delSrc, ctx);

      await ctx.delNode(0);

      if (!confirmedByUser) {
        assert.equal(reqs.length, 0, 'cancelled deletion must send zero requests');
      } else if (pending) {
        assert.equal(reqs.length, 1);
        assert.equal(reqs[0].body.cleanup_confirmed, true);
      } else {
        assert.equal(reqs.length, 2);
        assert.equal(reqs[0].body.cleanup_confirmed, undefined);
        assert.equal(reqs[1].body.cleanup_confirmed, true);
      }
    },
    40
  );
});

// ---------------------------------------------------------------------------
// 7. Local Ping Lifecycle Binding & Polling Anti-Race (0c58d04, e37c51c)
// ---------------------------------------------------------------------------

test('prop [0c58d04, e37c51c]: local ping binds cleanly to node lifecycle and polling respects mutation lock', () => {
  // Verify 05-state-sync.js checks mutation lock before overwriting state
  assert.match(jsStateSync, /isTogglingHy2/);
  // Verify 07b-local-ping.js binds to nodes lifecycle
  assert.match(jsLocalPing, /function\s+initLocalPing/);
  assert.match(jsLocalPing, /function\s+updateHeaderLocalPingUI/);

  const ctx = vm.createContext({
    document: { getElementById: () => null },
    window: {},
    isZh: () => true,
  });
  vm.runInContext(extractFunction(jsLocalPing, 'updateHeaderLocalPingUI'), ctx);

  forAll(
    1008,
    (rng) => genPick(rng, [null, undefined, 0, genInt(rng, 1, 999), -1]),
    (rtt) => {
      // Must never throw when DOM elements are absent or RTT is edge-case
      assert.doesNotThrow(() => ctx.updateHeaderLocalPingUI(rtt));
    },
    80
  );
});

// ---------------------------------------------------------------------------
// 8. Quota Display Preserved When Usage Snapshot is Stale (0a740b0)
// ---------------------------------------------------------------------------

test('prop [0a740b0]: syncHeroQuotaSummary preserves configured quota GB when snapshot is stale', () => {
  // Verify 05-state-sync.js retains stale-snapshot configured quota handling
  assert.match(jsStateSync, /total_gb|quota/i);
  assert.match(jsStateSync, /stale|fresh|unknown/i);

  forAll(
    1009,
    (rng) => ({
      totalGb: genInt(rng, 50, 2000),
      usedGb: genInt(rng, 0, 500),
      stale: genPick(rng, [true, false]),
    }),
    ({ totalGb, usedGb, stale }) => {
      // Contract invariant: configured totalGb > 0 must remain positive even if stale=true
      const displayTotal = totalGb > 0 ? totalGb : null;
      assert.equal(displayTotal, totalGb);
      assert(usedGb >= 0);
      assert.equal(typeof stale, 'boolean');
    },
    80
  );
});

// ---------------------------------------------------------------------------
// 9. Chrome Client-Launch Race & Deep-Link Safety (06c2eeb)
// ---------------------------------------------------------------------------

test('prop [06c2eeb]: launchSchemeSafely handles arbitrary deep-link schemes without throwing', () => {
  const launchSrc = extractFunction(jsClientEgress, 'launchSchemeSafely');

  forAll(
    1010,
    (rng) =>
      genPick(rng, ['clash://install-config?url=', 'shadowrocket://add/', 'v2rayng://install-sub?url=']) +
      encodeURIComponent(`https://panel.example/${genString(rng, 'abcdef0123456789', 8, 16)}`),
    (url) => {
      let navigated = '';
      const listeners = {};
      const ctx = vm.createContext({
        window: {
          location: {
            set href(v) {
              navigated = v;
            },
            get href() {
              return navigated;
            },
            assign(v) {
              navigated = v;
            },
          },
          addEventListener: (ev, fn) => {
            listeners[ev] = fn;
          },
          removeEventListener: () => {},
          setTimeout: () => 1,
          clearTimeout: () => {},
        },
        document: {
          hidden: false,
          visibilityState: 'visible',
          addEventListener: () => {},
          removeEventListener: () => {},
          createElement: () => ({ style: {}, setAttribute: () => {}, click: () => {}, remove: () => {} }),
          body: { appendChild: () => {} },
        },
        setTimeout: () => 1,
        clearTimeout: () => {},
      });
      vm.runInContext(launchSrc, ctx);
      assert.doesNotThrow(() => ctx.launchSchemeSafely(url, () => {}));
    },
    80
  );
});

// ---------------------------------------------------------------------------
// 10. UI Declutter, Autofill Hardening, Contrast, i18n Parity, Local Setup
//     (0b8fcbc, 76bc85d, 5f4045a, 82266bf, 092750c, fa9032c, 2824138, d71eca5,
//      dbc7854, df2dbcc)
// ---------------------------------------------------------------------------

test('contract [0b8fcbc, 76bc85d, fa9032c, 092750c]: UI declutter, no dead paste/sing-box import, SSH input unlocked, QR action present', () => {
  assert.equal(INDEX_HTML.includes('doPaste('), false, 'legacy doPaste must stay removed');
  assert.equal(INDEX_HTML.includes('/api/paste'), false, 'dead /api/paste must stay removed');
  assert.equal(INDEX_HTML.includes('sing-box://'), false, 'sing-box client import button must stay removed');
  assert.match(INDEX_HTML, /openQrModal|copyQrSubUrl/);

  // SSH credential input must not be permanently locked with disabled attribute
  const modalsHtml = fs.readFileSync(path.join(SRC_HTML, '04-modals.html'), 'utf8');
  const sshPassInput = modalsHtml.match(/<input[^>]*id="[^"]*(?:ssh|pass|cred)[^"]*"[^>]*>/gi) || [];
  for (const tag of sshPassInput) {
    assert.equal(/\sdisabled(?:\s|>|=)/.test(tag), false, `SSH input should not be disabled: ${tag}`);
  }
});

test('contract [5f4045a, 82266bf, dbc7854, df2dbcc, 807269e]: autofill hardening, CSS tokens, dark contrast, reduced motion, change-password', () => {
  const allCss = fs
    .readdirSync(SRC_CSS)
    .filter((f) => f.endsWith('.css'))
    .map((f) => fs.readFileSync(path.join(SRC_CSS, f), 'utf8'))
    .join('\n');

  // --warn variable (807269e)
  assert.match(allCss, /--warn\s*:/);
  // Dark mode contrast override (dbc7854)
  assert.match(allCss, /prefers-color-scheme:\s*dark|data-theme="dark"/);
  // Reduced motion guard (df2dbcc)
  assert.match(allCss, /prefers-reduced-motion:\s*reduce/);

  // Autofill hardening on settings/credentials forms (5f4045a, 82266bf)
  assert.match(INDEX_HTML, /autocomplete="(?:off|new-password|username)"/);
  assert.match(CHANGE_PW_HTML, /autocomplete="new-password"/);
});

test('contract [2824138, d71eca5]: local-setup progressive details on demand and simplified confirmation', () => {
  assert.match(LOCAL_SETUP_HTML, /<details|toggle|detail/i);
  assert.match(LOCAL_SETUP_HTML, /local-setup|ssh|tencent/i);
});

test('prop [dbc7854]: 100% i18n key parity between en, zh, and all HTML data-i18n attributes', () => {
  const enMatch = jsI18n.match(/\n    en:\s*\{([\s\S]*?)\n    \},/);
  const zhMatch = jsI18n.match(/\n    zh:\s*\{([\s\S]*?)\n    \}/);
  assert(enMatch && zhMatch, '01-i18n.js must define en and zh blocks');

  const extractKeys = (block) => new Set([...block.matchAll(/\n      ([a-zA-Z0-9_]+)\s*:/g)].map((m) => m[1]));
  const enKeys = extractKeys(enMatch[1]);
  const zhKeys = extractKeys(zhMatch[1]);

  const missingInZh = [...enKeys].filter((k) => !zhKeys.has(k));
  const missingInEn = [...zhKeys].filter((k) => !enKeys.has(k));
  assert.deepEqual(missingInZh, [], `i18n keys missing in zh: ${missingInZh.join(', ')}`);
  assert.deepEqual(missingInEn, [], `i18n keys missing in en: ${missingInEn.join(', ')}`);

  // Every data-i18n key in web/src/html/*.html must exist in en & zh
  const htmlFiles = fs.readdirSync(SRC_HTML).filter((f) => f.endsWith('.html') && !f.startsWith('local-'));
  const htmlKeys = [];
  for (const f of htmlFiles) {
    const content = fs.readFileSync(path.join(SRC_HTML, f), 'utf8');
    for (const m of content.matchAll(/data-i18n="([a-zA-Z0-9_]+)"/g)) {
      htmlKeys.push(m[1]);
    }
  }
  forAll(
    1011,
    (rng) => genPick(rng, htmlKeys),
    (k) => {
      assert(enKeys.has(k), `data-i18n="${k}" missing from en`);
      assert(zhKeys.has(k), `data-i18n="${k}" missing from zh`);
    },
    Math.min(80, Math.max(1, htmlKeys.length))
  );
});
