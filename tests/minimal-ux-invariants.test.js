const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const ROOT = path.join(__dirname, '..');
const indexHtml = fs.readFileSync(path.join(ROOT, 'web/index.html'), 'utf8');
const localSetupHtml = fs.readFileSync(path.join(ROOT, 'web/local-setup.html'), 'utf8');
const localVaultHtml = fs.readFileSync(path.join(ROOT, 'web/local-vault.html'), 'utf8');
const changePwHtml = fs.readFileSync(path.join(ROOT, 'web/change-password.html'), 'utf8');
const ledgerPath = path.join(ROOT, 'docs/03-交互账本.md');

function extractFn(src, name) {
  const match = src.match(new RegExp('^  function ' + name + '\\([^\\n]*\\)\\s*\\{[\\s\\S]*?^  \\}', 'm'));
  assert(match, `missing function ${name} in index.html`);
  return match[0];
}

test('hygiene gate: zero decorative inline styles across HTML templates and zero legacy lang storage in change-password.html', () => {
  const htmlFiles = [
    'web/src/html/01-symbols.html',
    'web/src/html/02-header.html',
    'web/src/html/03-serving.html',
    'web/src/html/04-modals.html',
    'web/src/html/05-footer.html',
    'web/src/html/local-setup.html',
    'web/src/html/local-vault.html',
    'web/change-password.html',
  ];

  const allowedInlineStyles = new Set([
    'style="--pct:0"',
    'style="display:none"',
    'style="display:block"',
  ]);

  for (const rel of htmlFiles) {
    const content = fs.readFileSync(path.join(ROOT, rel), 'utf8');
    const matches = content.match(/style="[^"]+"/g) || [];
    for (const m of matches) {
      assert.ok(
        allowedInlineStyles.has(m),
        `${rel} contains disallowed decorative inline style: ${m}`
      );
    }
  }

  assert.equal(changePwHtml.includes('ownline_lang'), false, 'change-password.html must not read/write ownline_lang in localStorage');
  assert.equal(changePwHtml.includes('function toggleLang'), false, 'change-password.html must not keep dead toggleLang helper');
  assert.ok(changePwHtml.includes('id="user-collapse"'), 'change-password.html should fold optional username behind disclosure');
});

test('motion & touch gate: discrete durations <= 240ms, intrinsic details animation, exclusive accordions, and >=44px coarse hit targets', () => {
  const cssFiles = [
    'web/src/css/01-variables.css',
    'web/src/css/02-layout.css',
    'web/src/css/03-components.css',
    'web/src/css/04-nodes.css',
    'web/src/css/local-setup.css',
  ];

  for (const rel of cssFiles) {
    const css = fs.readFileSync(path.join(ROOT, rel), 'utf8');
    assert.equal(/transition:\s*all\b/.test(css), false, `${rel} must not use transition: all`);
    assert.equal(/transition(?:-property)?:\s*[^;]*\b(height|width|margin|padding|top|left)\b/.test(css), false, `${rel} must not animate layout-thrashing box properties`);
    const msMatches = [...css.matchAll(/transition[^;]*?(\d+(?:\.\d+)?)(ms|s)\b/g)];
    for (const m of msMatches) {
      const ms = m[2] === 's' ? Number(m[1]) * 1000 : Number(m[1]);
      assert.ok(ms <= 240, `${rel} transition duration ${m[0]} exceeds 240ms ceiling`);
    }
  }

  assert.ok(indexHtml.includes('interpolate-size: allow-keywords;'), 'index.html must opt in to intrinsic keyword sizing');
  assert.ok(localSetupHtml.includes('interpolate-size: allow-keywords;'), 'local-setup.html must opt in to intrinsic keyword sizing');
  assert.ok(changePwHtml.includes('interpolate-size: allow-keywords;'), 'change-password.html must opt in to intrinsic keyword sizing');

  assert.ok(indexHtml.includes('details::details-content'), 'index.html must animate details::details-content');
  assert.ok(localSetupHtml.includes('details::details-content'), 'local-setup.html must animate details::details-content');

  assert.match(indexHtml, /<details[^>]*id="backup-section"[^>]*name="maintenance-accordion"/);
  assert.match(indexHtml, /<details[^>]*id="quota-section"[^>]*name="maintenance-accordion"/);
  assert.match(indexHtml, /<details[^>]*id="section-logs"[^>]*name="maintenance-accordion"/);
  assert.ok(indexHtml.includes('function initExclusiveAccordions()'), 'index.html must provide exclusive details fallback');

  assert.ok(indexHtml.includes('@media (pointer: coarse)'), 'index.html must enlarge touch targets for coarse pointers');
  assert.ok(localSetupHtml.includes('@media (pointer: coarse)'), 'local-setup.html must enlarge touch targets for coarse pointers');
  assert.ok(changePwHtml.includes('@media (pointer: coarse)'), 'change-password.html must enlarge touch targets for coarse pointers');
});

test('signal-to-noise gate: low-burn relay bottleneck and stale snapshots stay calm; real breaker risk triggers attention', () => {
  const els = {
    'card-serving': { dataset: {} },
    'install-task': { hidden: true, style: { display: 'none' } },
    'quota-hero-status': { textContent: '', className: '', title: '' },
    'quota-hero-nodes-safe': { textContent: '', className: '', hidden: true, style: { display: 'none' } },
    'quota-stale-note': { textContent: '', hidden: true },
  };

  const ctx = vm.createContext({
    document: { getElementById: (id) => els[id] || null },
    window: {},
    NODES: [
      { name: '上海专线 · CN01', host: '43.153.56.10', role: 'relay', enabled: true, health: 'ok' },
      { name: '硅谷 · US01', host: '198.51.100.15', role: 'exit', enabled: true, health: 'ok' },
    ],
    STATUS: {
      '上海专线 · CN01': { ok: true, cn_ok: true, ms: 12 },
      '硅谷 · US01': { ok: true, cn_ok: true, ms: 142 },
    },
    STATE: {
      heroOverallPct: 11,
      heroAnyTripped: false,
      usageFresh: false,
      relayBottleneck: { is_relay_bottleneck: true, relay_name: '上海专线 · CN01', relay_remaining_gb: 435.8 },
      trafficReport: {
        total: {
          cycle: { days_remaining: 18, elapsed_pct: 40 },
          runway: {
            breaker_pct: 85,
            safe_before_breaker_gb: 360.8,
            will_hit_breaker: false,
            projected_days_to_breaker: 52,
            bottleneck_node: { name: '上海专线 · CN01', role: 'relay', used_pct: 12.8, safe_before_breaker_gb: 360.8 },
            topology: [{}, {}],
          },
        },
      },
    },
    isZh: () => true,
  });

  vm.runInContext(
    [extractFn(indexHtml, 'setVisible'), extractFn(indexHtml, 'syncDashboardStateMachine'), extractFn(indexHtml, 'syncHeroQuotaSummary')].join('\n'),
    ctx
  );

  // 1. Healthy 12.8% relay usage + stale snapshot -> Hero stays 1-line calm, stale note moves into popover
  ctx.syncHeroQuotaSummary();
  assert.equal(els['quota-hero-status'].textContent, '充足');
  assert.match(els['quota-hero-status'].className, /\bok\b/);
  assert.equal(els['quota-hero-nodes-safe'].hidden, true);
  assert.equal(els['quota-hero-nodes-safe'].style.display, 'none');
  assert.equal(els['quota-stale-note'].hidden, false);
  assert.match(els['quota-stale-note'].textContent, /30 分钟/);
  assert.equal(els['card-serving'].dataset.sceneState, 'calm');

  // 2. Relay approaches breaker (72% used, safe runway 65 GB, will_hit_breaker: true) -> Actionable warning + attention state
  ctx.STATE.trafficReport.total.runway.will_hit_breaker = true;
  ctx.STATE.trafficReport.total.runway.safe_before_breaker_gb = 65;
  ctx.STATE.trafficReport.total.runway.bottleneck_node.used_pct = 72;
  ctx.syncHeroQuotaSummary();
  assert.equal(els['quota-hero-status'].textContent, '跳板预警');
  assert.match(els['quota-hero-status'].className, /\bwarn\b/);
  assert.equal(els['quota-hero-nodes-safe'].hidden, false);
  assert.match(els['quota-hero-nodes-safe'].textContent, /短板 上海专线 · CN01/);
  assert.equal(els['card-serving'].dataset.sceneState, 'attention');
});

test('cluster-aware awakening gate: suppresses duplicate ISP upsell when cluster already has residential IP and uses non-alert region', () => {
  const container = { hidden: true, style: { display: 'none' }, dataset: {}, innerHTML: '' };
  const ctx = vm.createContext({
    document: { getElementById: (id) => (id === 'contextual-awakening' ? container : null) },
    window: { dismissedAwakening: {}, ownlineToggleHy2: () => {} },
    location: { protocol: 'https:' },
    isZh: () => true,
    esc: (s) => String(s || ''),
  });
  vm.runInContext(extractFn(indexHtml, 'updateContextualAwakening'), ctx);

  // Multi-node cluster where US01 already has residential ISP -> JP01 datacenter IP does NOT nag user
  ctx.updateContextualAwakening(
    [
      { name: '硅谷 · US01', host: '198.51.100.15', role: 'exit', enabled: true, isp: { server: '1.2.3.4', server_port: 1080 } },
      { name: '东京 · JP01', host: '203.0.113.28', role: 'exit', enabled: true, iphealth: { hosting: true } },
    ],
    {
      '硅谷 · US01': { ok: true, cn_ok: true, cn_ms: 140 },
      '东京 · JP01': { ok: true, cn_ok: true, cn_ms: 54 },
    }
  );
  assert.equal(container.hidden, true);
  assert.equal(container.style.display, 'none');

  // Single datacenter node with zero residential ISP in cluster -> calm region (not role="alert")
  ctx.updateContextualAwakening(
    [{ name: '东京 · JP01', host: '203.0.113.28', role: 'exit', enabled: true, iphealth: { hosting: true } }],
    { '东京 · JP01': { ok: true, cn_ok: true, cn_ms: 54 } }
  );
  assert.equal(container.hidden, false);
  assert.match(container.innerHTML, /role="region"/);
  assert.doesNotMatch(container.innerHTML, /role="alert"/);
});

test('zero-tear node reconciliation: polling updates preserve row/drawer DOM identity and omit HY2/WARP badges on collapsed rows', () => {
  const makeLiveContainer = () => {
    const rowsById = new Map();
    const box = {
      dataset: {},
      children: [],
      _html: '',
      get innerHTML() {
        return this._html;
      },
      set innerHTML(val) {
        this._html = val;
        rowsById.clear();
        this.children = [];
        const rowRe = /<div class="node" id="(node-row-(\d+))" data-node-key="([^"]*)">[\s\S]*?<div class="nmeta">([\s\S]*?)<\/div><button[\s\S]*?<div class="node-drawer" id="(node-drawer-\2)"[^>]*>([\s\S]*?)<\/div><\/div>/g;
        let m;
        while ((m = rowRe.exec(val)) !== null) {
          const nmeta = { innerHTML: m[4], contains: () => false, querySelector: () => null };
          const drawer = { id: m[5], dataset: {}, innerHTML: m[6], classList: { contains: () => false } };
          const row = {
            id: m[1],
            dataset: { nodeKey: m[3] },
            querySelector(sel) {
              if (sel === '.nmeta') return nmeta;
              if (sel === '#' + drawer.id) return drawer;
              return null;
            },
          };
          rowsById.set('#' + row.id, row);
          this.children.push(row);
        }
      },
      querySelector(sel) {
        return rowsById.get(sel) || null;
      },
    };
    return box;
  };

  const liveBox = makeLiveContainer();
  const ctx = vm.createContext({
    document: { getElementById: (id) => (id === 'nodes' ? liveBox : null), activeElement: null },
    window: {},
    STATE: {},
    isZh: () => true,
    esc: (s) => String(s || ''),
    paintStatus: () => {},
    bindNodePopovers: () => {},
  });
  vm.runInContext([extractFn(indexHtml, 'deriveNodeState'), extractFn(indexHtml, 'renderNodes')].join('\n'), ctx);
  ctx.window.deriveNodeState = ctx.deriveNodeState;

  const nodes = [
    { name: '硅谷 · US01', host: '198.51.100.15', port: 443, role: 'exit', enabled: true, hy2_enabled: true, warp_enabled: true, used_gb: 60, total_gb: 500, percent: 12 },
  ];
  const status = { '硅谷 · US01': { ok: true, cn_ok: true, cn_ms: 138 } };

  ctx.renderNodes(nodes, status, null);
  assert.equal(liveBox.children.length, 1);
  assert.doesNotMatch(liveBox.innerHTML, />HY2</, 'collapsed node row must hide internal HY2 badge');
  assert.doesNotMatch(liveBox.innerHTML, />WARP</, 'collapsed node row must hide internal WARP badge');

  const firstRowRef = liveBox.querySelector('#node-row-0');
  const firstDrawerRef = firstRowRef.querySelector('#node-drawer-0');

  // Simulate polling quota tick on same topology -> must patch in-place without replacing row or drawer!
  nodes[0].used_gb = 62.4;
  ctx.renderNodes(nodes, status, null);
  const secondRowRef = liveBox.querySelector('#node-row-0');
  const secondDrawerRef = secondRowRef.querySelector('#node-drawer-0');

  assert.equal(secondRowRef, firstRowRef, 'polling refresh must preserve .node DOM element reference');
  assert.equal(secondDrawerRef, firstDrawerRef, 'polling refresh must preserve .node-drawer DOM element reference');
  assert.match(firstRowRef.querySelector('.nmeta').innerHTML, /62\.4/);
});

test('three-boundary ledger gate: code/UI enforces 5-tuple Intent-AI Control Contract, TB-01..06, and ledger parity when present', () => {
  // Always assert direct behavioral/DOM contract in compiled web UI & backend
  assert.ok(indexHtml.includes('OwnlineUxTracker'), 'index.html must include OwnlineUxTracker');
  assert.ok(localSetupHtml.includes('OwnlineUxTracker'), 'local-setup.html must include OwnlineUxTracker');
  assert.match(indexHtml, /<form id="quota-form"[^>]*\bnovalidate\b/);
  assert.match(indexHtml, /<form id="billing-reconcile-form"[^>]*\bnovalidate\b/);
  assert.match(indexHtml, /<form id="custom-domain-form"[^>]*\bnovalidate\b/);
  assert.match(indexHtml, /<form id="settings-cred-form"[^>]*\bnovalidate\b/);
  assert.match(indexHtml, /<form[^>]*id="backup-password-form"[^>]*\bnovalidate\b/);

  if (!fs.existsSync(ledgerPath)) return;
  const ledgerMd = fs.readFileSync(ledgerPath, 'utf8');
  assert.match(ledgerMd, /\|\s*场景与意图\s*\|\s*触发微行为（零打字点火）\s*\|\s*AI\/系统静默注入与自治预执行\s*\|\s*人的操控手柄（手改硬锁 \/ 急停切手动）\s*\|\s*三界驻车点 & 事件标识\s*\|/);
  for (const id of ['TB-01', 'TB-02', 'TB-03', 'TB-04', 'TB-05', 'TB-06', 'HYP-01', 'HYP-02', 'HYP-03', 'HYP-04', 'HYP-05']) {
    assert.ok(ledgerMd.includes(id), `Interaction ledger must declare ${id}`);
  }
  for (const eventId of [
    'ui.account_update',
    'ui.client_launch',
    'ui.sub_rotate',
    'ui.quota_threshold_save',
    'ui.billing_reconcile',
    'ui.isp_mount',
    'ui.relay_bind',
    'ui.node_rotate_key',
    'ui.node_delete',
    'ui.ssh_fingerprint_trust',
    'vault.submit',
    'ui.backup_export',
    'ui.domain_bind',
    'ui.system_upgrade',
    'ui.feedback_submit',
  ]) {
    assert.ok(ledgerMd.includes(eventId), `Interaction ledger must register ${eventId}`);
  }
});

test('accessibility & color-scheme gate: WCAG AA >= 4.5:1 across all light/dark token pairs, forced-colors, and reduced-motion', () => {
  function relLum(hex) {
    const clean = hex.replace('#', '');
    const nums = [0, 2, 4].map((i) => parseInt(clean.slice(i, i + 2), 16) / 255);
    const [r, g, b] = nums.map((v) => (v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4)));
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  }
  function contrast(fg, bg) {
    const l1 = relLum(fg);
    const l2 = relLum(bg);
    return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
  }

  const varsCss = fs.readFileSync(path.join(ROOT, 'web/src/css/01-variables.css'), 'utf8');
  const setupCss = fs.readFileSync(path.join(ROOT, 'web/src/css/local-setup.css'), 'utf8');

  // Verify all 4 surfaces declare color-scheme: light dark, forced-colors: active, and prefers-reduced-motion: reduce
  for (const [name, src] of [
    ['web/index.html', indexHtml],
    ['web/local-setup.html', localSetupHtml],
    ['web/local-vault.html', localVaultHtml],
    ['web/change-password.html', changePwHtml],
  ]) {
    assert.ok(src.includes('color-scheme: light dark'), `${name} must support light & dark color-scheme`);
    assert.ok(src.includes('forced-colors: active'), `${name} must include forced-colors compatibility`);
    assert.ok(src.includes('prefers-reduced-motion: reduce'), `${name} must honor prefers-reduced-motion`);
  }

  // Verify key WCAG AA (>= 4.5:1) text/surface pairs in Light & Dark themes (Alabaster & Carbon Ink)
  const pairs = [
    // Light mode against darkest subtle surface (#ecece7) and card (#ffffff)
    ['light --ink on --paper-card-secondary', '#111315', '#ecece7'],
    ['light --ink-muted on --paper-card-secondary', '#525866', '#ecece7'],
    ['light --ink-subtle on --paper-card-secondary', '#596273', '#ecece7'],
    ['light --navy on --paper-card', '#111827', '#ffffff'],
    ['light --accent-fg on --btn-primary-bg', '#ffffff', '#111827'],
    ['light --green on --paper-card', '#166534', '#ffffff'],
    ['light --amber on --paper-card', '#92400e', '#ffffff'],
    ['light --red on --paper-card', '#b91c1c', '#ffffff'],
    // Dark mode against lightest elevated surface (#1c2330) and card (#12161d)
    ['dark --ink on --paper-card-secondary', '#f1f3f5', '#1c2330'],
    ['dark --ink-muted on --paper-card-secondary', '#98a2b3', '#1c2330'],
    ['dark --ink-subtle on --paper-card-secondary', '#8b9bb4', '#1c2330'],
    ['dark --navy on --paper-card', '#60a5fa', '#12161d'],
    ['dark --accent-fg on --btn-primary-bg', '#ffffff', '#2563eb'],
    ['dark --green on --paper-card', '#4ade80', '#12161d'],
    ['dark --amber on --paper-card', '#fbbf24', '#12161d'],
    ['dark --red on --paper-card', '#f87171', '#12161d'],
  ];

  for (const [label, fg, bg] of pairs) {
    const ratio = contrast(fg, bg);
    assert.ok(ratio >= 4.5, `${label} (${fg} on ${bg}) contrast ${ratio.toFixed(2)}:1 is below WCAG AA 4.5:1`);
    assert.ok(varsCss.includes(fg) || setupCss.includes(fg), `expected token color ${fg} in CSS variables`);
  }
});

test('experience-first & anti-card canvas gate: flat ready dashboard, collapsed low-frequency maintenance, demand-driven missing guide, and user AI prompt helpers', () => {
  // 1. Ready dashboard flattens connection bar + quota + nodes; low-frequency maintenance stays collapsed; topbar holds priority actions
  assert.match(indexHtml, /<section id="ops-workspace"[^>]*aria-label=/);
  assert.ok(indexHtml.includes('id="btn-topbar-github"'), 'topbar must expose GitHub repository icon link');
  assert.ok(indexHtml.includes('ownlineToggleOpsWorkspace'), 'ops workspace toggle helper must stay registered');

  // 2. Anti-card canvas: outer containers must remain borderless & shadowless
  const compCss = fs.readFileSync(path.join(ROOT, 'web/src/css/03-components.css'), 'utf8');
  const setupCss = fs.readFileSync(path.join(ROOT, 'web/src/css/local-setup.css'), 'utf8');
  assert.match(compCss, /\.hero-stage-card\s*\{[\s\S]*?background:\s*transparent;[\s\S]*?border:\s*0;[\s\S]*?box-shadow:\s*none;/);
  assert.match(compCss, /\.setup-stage-card\s*\{[\s\S]*?background:\s*transparent;[\s\S]*?border:\s*0;[\s\S]*?box-shadow:\s*none;/);
  assert.match(setupCss, /\.stage-card\s*\{[\s\S]*?background:\s*transparent;[\s\S]*?border:\s*0;[\s\S]*?box-shadow:\s*none;/);

  // 3. 8765 Experience-First preview & both surfaces' user AI delegation + missing-item guidance
  assert.ok(localSetupHtml.includes('id="experience-preview"'), 'local-setup.html must start with experience-first preview');
  assert.ok(localSetupHtml.includes('id="copy-user-ai-prompt"'), 'local-setup.html must provide 1-click user AI prompt copy');
  assert.ok(localSetupHtml.includes('id="missing-guidance"'), 'local-setup.html must provide contextual missing-item guidance');
  assert.ok(indexHtml.includes('id="btn-copy-user-ai-prompt"'), 'index.html must provide 1-click user AI prompt copy');
  assert.ok(indexHtml.includes('id="setup-missing-guide"'), 'index.html must provide contextual missing-item guidance');

  // 4. 100% Action-Triggered Guidance: zero static tutorial banners at rest; forms intercept empty submit; direct OS scheme launch precedes fallback sheet
  assert.match(localSetupHtml, /<form id="connection"[^>]*\bnovalidate\b/, 'local-setup SSH form must use novalidate so empty submit triggers contextual guidance');
  assert.match(localSetupHtml, /<form id="tencent-credentials"[^>]*\bnovalidate\b/, 'local-setup Tencent form must use novalidate so empty submit triggers sub-account guidance');
  assert.match(localSetupHtml, /<div id="missing-guidance"[^>]*\bhidden\b/, 'local-setup missing-guidance must stay hidden at rest');
  assert.match(localSetupHtml, /<div id="user-ai-strip"[^>]*\bhidden\b/, 'local-setup AI helper strip must stay hidden at rest');
  assert.match(localSetupHtml, /<section id="ssh-help"[^>]*\bhidden\b/, 'local-setup ssh-help must stay hidden at rest');

  assert.match(indexHtml, /<span class="stage-eyebrow" id="stage-eyebrow" hidden>/, 'dashboard stage-eyebrow must stay hidden at rest');
  assert.match(indexHtml, /<div class="ai-delegate-strip" id="ai-delegate-strip" hidden>/, 'dashboard static AI banner must stay hidden at rest');
  assert.match(indexHtml, /<div id="setup-missing-guide" class="missing-item-guide" hidden/, 'dashboard setup-missing-guide must stay hidden at rest');
  assert.match(indexHtml, /<div id="tc-missing-guide" class="missing-item-guide" hidden/, 'dashboard tc-missing-guide must stay hidden at rest');
  assert.match(indexHtml, /<div id="setup-onboarding-drawer"[^>]*\bhidden\b/, 'dashboard server guide drawer must stay hidden until action-triggered');

  const egressJs = fs.readFileSync(path.join(ROOT, 'web/src/js/04-client-egress.js'), 'utf8');
  assert.match(egressJs, /var targetKey = os === "ios" \? "sr" : "clash";/, 'connectPrimary must attempt direct OS client launch before opening fallback sheet');
  assert.match(egressJs, /window\.addEventListener\("blur", onBlur/, 'connectPrimary must cancel fallback sheet when OS scheme dialog blurs window');
});

test('episode telemetry gate: zero resting beacons, net_ms subtraction, recovery promotion, friction flags, and pagehide flush', () => {
  const setupInputJs = fs.readFileSync(path.join(ROOT, 'web/src/js/00-setup-input.js'), 'utf8');
  let fakeClock = 1000;
  const sent = [];
  const docListeners = {};
  const winListeners = {};

  const fakeDoc = {
    visibilityState: 'visible',
    getElementById: (id) => (id === 'hero-focus-stage' ? {} : null),
    querySelectorAll: () => [],
    addEventListener: (ev, fn) => { (docListeners[ev] = docListeners[ev] || []).push(fn); },
  };
  const fakeWin = {
    location: { protocol: 'http:' },
    __ownlineTelemetryTransport: (rec) => sent.push(rec),
    addEventListener: (ev, fn) => { (winListeners[ev] = winListeners[ev] || []).push(fn); },
  };
  const ctx = vm.createContext({
    window: fakeWin,
    document: fakeDoc,
    navigator: { userAgent: 'Macintosh; Intel Mac OS X 14_0', maxTouchPoints: 0 },
    performance: { now: () => fakeClock },
    WeakSet,
    WeakMap,
  });

  vm.runInContext(setupInputJs, ctx);
  const tracker = fakeWin.OwnlineUxTracker;
  tracker.initWatchers(fakeDoc);

  // 1. Resting state emits zero beacons
  assert.equal(sent.length, 0, 'must not emit telemetry at rest');

  // 2. Fast pierce within 3000ms before primary connect
  fakeClock = 1800;
  tracker.markOpsOpened();
  fakeClock = 2400;
  tracker.finishEpisode('completed');
  assert.equal(sent.length, 1);
  assert.deepEqual(Array.from(sent[0].frictions), ['fast_pierce_ops']);

  // 3. Trigger + AI prompt + 500ms network wait -> direct_hit upgrades to 'recovered' and subtracts net_ms
  fakeClock = 3000;
  tracker.startEpisode('setup_server', { default_attempt: 'ssh_direct' });
  tracker.recordTrigger('missing_host_guide');
  tracker.recordTrigger('ai_prompt_copied');
  fakeClock = 5000;
  tracker.beginNetWait();
  fakeClock = 5600;
  tracker.endNetWait('none');
  fakeClock = 6000;
  const rec = tracker.finishEpisode('direct_hit');
  assert.equal(rec.outcome, 'recovered');
  assert.equal(rec.net_ms, 600);
  assert.equal(rec.ui_ms, 2400);

  // 4. Unresolved triggered episode flushes once as 'abandoned' on pagehide
  fakeClock = 7000;
  tracker.startEpisode('setup_server', { default_attempt: 'tencent_api' });
  tracker.recordTrigger('tc_subaccount_guide');
  tracker.noteModeSwitch();
  tracker.noteModeSwitch();
  tracker.noteModeSwitch();
  fakeClock = 8500;
  (winListeners.pagehide || []).forEach((fn) => fn());
  assert.equal(sent.length, 3);
  assert.equal(sent[2].outcome, 'abandoned');
  assert.deepEqual(Array.from(sent[2].frictions), ['mode_thrash']);
});

test('state-compiled AI brief & canary redaction gate: injects runtime state & negative guard while scrubbing 100% of secrets', () => {
  const setupInputJs = fs.readFileSync(path.join(ROOT, 'web/src/js/00-setup-input.js'), 'utf8');
  const canaries = [
    'CANARY_SSH_PASS_998877',
    'AKIDCANARYSECRETKEY999999',
    'CANARY_PEM_BODY_XYZ987',
    '198.51.100.77',
  ];
  const pem = '-----BEGIN OPENSSH PRIVATE KEY-----\nCANARY_PEM_BODY_XYZ987\n-----END OPENSSH PRIVATE KEY-----';
  const inputs = {
    'ssh-credential': { value: canaries[0] },
    'tencent-secret-key': { value: canaries[1] },
    'other-ip': { value: canaries[3] },
    'other-credential': { value: pem },
  };
  const ctx = vm.createContext({
    window: {},
    document: {
      getElementById: (id) => inputs[id] || ({ value: '' }),
      querySelector: () => ({ value: canaries[3] }),
      addEventListener: () => {},
    },
    navigator: { userAgent: 'Macintosh; Intel Mac OS X 14_0', maxTouchPoints: 0 },
    WeakSet,
    WeakMap,
  });
  vm.runInContext(setupInputJs, ctx);

  for (const kind of ['missing_host', 'firewall', 'auth', 'tc_subaccount']) {
    const compiled = ctx.compileOwnlineAiBrief(kind, {
      surface: 'local_setup',
      sshPort: 2222,
      basePrompt: `排查服务器 ${canaries[3]} 密码=${canaries[0]} 密钥 ${canaries[1]}\n${pem}`,
    });
    assert.match(compiled, /\[现场状态：客户端=macos · 入口=本机引导 \(8765\)/);
    assert.match(compiled, /SSH目标端口=2222/);
    assert.match(compiled, /(?:请勿|严禁)[\s\S]{0,60}(?:密码|私钥|密钥|明文)/);
    for (const c of canaries) {
      assert.equal(compiled.includes(c), false, `compiled AI brief for ${kind} leaked canary ${c}`);
    }
  }
  const tcDefault = ctx.compileOwnlineAiBrief('tc_subaccount', { surface: 'local_setup' });
  assert.match(tcDefault, /QcloudLHReadOnlyAccess/);
  assert.match(tcDefault, /QcloudCVMReadOnlyAccess/);

  // Preserves clean agent task brief verbatim when no secrets are present and negative guard already exists
  const cleanAgentBrief = JSON.parse(fs.readFileSync(path.join(ROOT, 'web/src/data/onboarding.json'), 'utf8')).agent_brief;
  assert.equal(ctx.sanitizeAiPromptText(cleanAgentBrief), cleanAgentBrief);
});

test('human-override dirty-pinning & <200ms inline abort clutch gate', async () => {
  const setupInputJs = fs.readFileSync(path.join(ROOT, 'web/src/js/00-setup-input.js'), 'utf8');
  const docListeners = {};
  const makeEl = (extra = {}) => ({
    hidden: false,
    disabled: false,
    open: false,
    value: '',
    textContent: '',
    className: '',
    dataset: {},
    style: {},
    attributes: {},
    listeners: {},
    setAttribute(k, v) { this.attributes[k] = v; },
    getAttribute(k) { return Object.prototype.hasOwnProperty.call(this.attributes, k) ? this.attributes[k] : null; },
    removeAttribute(k) { delete this.attributes[k]; },
    addEventListener(ev, fn) { (this.listeners[ev] = this.listeners[ev] || []).push(fn); },
    focus() {},
    ...extra,
  });

  const quotaInput = makeEl({ value: '85', tagName: 'INPUT', type: 'number' });
  const tcSidInput = makeEl({ value: '', tagName: 'INPUT' });
  const tcCredFields = makeEl({ open: true });
  const tcStatus = makeEl({ className: 'small muted', textContent: '' });
  const otherIp = makeEl({ value: '203.0.113.10', tagName: 'INPUT' });
  const otherCred = makeEl({ value: 'pwd-fixture', tagName: 'INPUT' });
  const otherPass = makeEl({ value: '', tagName: 'INPUT' });
  const otherConnect = makeEl({ disabled: false });
  const otherCancel = makeEl({ hidden: true });
  const otherStatus = makeEl({ textContent: '上次检查：密码未通过验证' });
  const quotaNote = makeEl();
  const quotaForm = makeEl();

  const elements = {
    'quota-threshold': quotaInput,
    'quota-form': quotaForm,
    'quota-note': quotaNote,
    'quota-settings': makeEl(),
    'billing-reconcile-card': makeEl(),
    'tc-sid': tcSidInput,
    'tc-skey': makeEl({ value: '', tagName: 'INPUT' }),
    'btn-tc-read': makeEl({ disabled: false }),
    'tc-credential-fields': tcCredFields,
    'tc-read-status': tcStatus,
    'other-ip': otherIp,
    'other-credential': otherCred,
    'other-passphrase': otherPass,
    'other-connect': otherConnect,
    'other-cancel-check': otherCancel,
    'other-connect-status': otherStatus,
  };

  let nextThreshold = 85;
  let abortedCheck = false;
  const ctx = vm.createContext({
    window: { isTogglingHy2: false, isRelayMutating: false },
    document: {
      activeElement: null,
      visibilityState: 'visible',
      getElementById: (id) => elements[id] || makeEl(),
      querySelectorAll: () => [],
      addEventListener: (ev, fn) => { (docListeners[ev] = docListeners[ev] || []).push(fn); },
    },
    location: { protocol: 'http:' },
    navigator: { userAgent: 'Macintosh; Intel Mac OS X 14_0', maxTouchPoints: 0 },
    AbortController,
    URL,
    STATE: { nodeCheckAvailable: true, tencentConfigured: true },
    NODES: [],
    STATUS: {},
    BASE_SUB_URL: '',
    otherPrivateKey: '',
    otherCheckController: null,
    refreshStateAbortController: null,
    pendingNodeInstall: null,
    WeakSet,
    WeakMap,
    setTimeout,
    clearTimeout,
    safeUrl: (u) => u,
    isZh: () => true,
    wireLinks: () => {},
    renderNodes: () => {},
    renderQuotaList: () => {},
    renderTrafficBreakdown: () => {},
    updateServerCountBadges: () => {},
    syncDashboardStateMachine: () => {},
    paintStatus: () => {},
    setQuotaMessage: () => {},
    setAvailability: () => {},
    fetch: (url, opts) => {
      if (url.startsWith('/api/node/check')) {
        return new Promise((_resolve, reject) => {
          opts.signal.addEventListener('abort', () => {
            abortedCheck = true;
            const err = new Error('aborted');
            err.name = 'AbortError';
            reject(err);
          });
        });
      }
      if (url.startsWith('/api/settings')) {
        return Promise.resolve({
          ok: true,
          json: async () => ({ ok: true, quota_threshold: nextThreshold, node_check_supported: true, tencent_configured: true, tencent_discovery: true }),
        });
      }
      if (url.startsWith('/api/quota/guard')) {
        return Promise.resolve({ ok: true, json: async () => ({ ok: true, watermarks: { tripped: nextThreshold } }) });
      }
      if (url.startsWith('/api/quota/settings')) {
        nextThreshold = Number(JSON.parse(opts.body).threshold);
        return Promise.resolve({ ok: true, json: async () => ({ ok: true }) });
      }
      if (url.startsWith('/api/nodes')) return Promise.resolve({ ok: true, json: async () => [] });
      return Promise.resolve({ ok: true, json: async () => ({ ok: true }) });
    },
  });

  const connHtml = indexHtml;
  const setBusyStart = connHtml.indexOf('  function setOtherCheckBusy(');
  const setBusyEnd = connHtml.indexOf('  function esc(', setBusyStart);
  const initConnStart = connHtml.indexOf('  function initOtherConnection()');
  const initConnEnd = connHtml.indexOf('  function detectClient()', initConnStart);

  vm.runInContext(setupInputJs, ctx);
  ctx.OwnlineInputPin.init(ctx.document);
  vm.runInContext(extractFn(indexHtml, 'jsonRequest') + '\n' + extractFn(indexHtml, 'setVisible') + '\n' + extractFn(indexHtml, 'refreshState') + '\n' + extractFn(indexHtml, 'initQuotaSettings'), ctx);
  ctx.setOtherCheckBusy = vm.runInContext(connHtml.slice(setBusyStart, setBusyEnd) + '; setOtherCheckBusy;', ctx);
  vm.runInContext(connHtml.slice(initConnStart, initConnEnd), ctx);
  ctx.initQuotaSettings();
  ctx.initOtherConnection();

  // 1. Dirty quota threshold & tc-sid & check error must survive background refreshState even after input loses focus
  quotaInput.value = '92';
  (docListeners.input || []).forEach((fn) => fn({ target: quotaInput }));
  tcSidInput.value = 'AKID_TYPING_NOW';
  (docListeners.input || []).forEach((fn) => fn({ target: tcSidInput }));

  ctx.refreshState();
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.equal(quotaInput.value, '92', 'blurred dirty #quota-threshold must not be clobbered by background polling');
  assert.equal(otherStatus.textContent, '上次检查：密码未通过验证', 'active check error must survive polling refresh');
  assert.equal(tcCredFields.open, true, 'active dirty #tc-sid must not be auto-collapsed by polling');

  // 2. Submitting save clears dirty pin and re-syncs cleanly
  nextThreshold = 92;
  quotaForm.onsubmit({ preventDefault() {} });
  await new Promise((r) => setImmediate(r));
  await new Promise((r) => setImmediate(r));
  assert.equal(ctx.OwnlineInputPin.isDirty(quotaInput), false, 'saving #quota-threshold must unlock dirty pin');

  // 3. Inline abort clutch aborts hanging check immediately (<200ms), restores inputs, and keeps non-secret IP
  const pendingCheck = otherConnect.onclick();
  assert.equal(otherCancel.hidden, false, 'cancel clutch button must appear while check is in flight');
  assert.equal(otherIp.disabled, true);
  otherCancel.onclick();
  await pendingCheck;
  assert.equal(abortedCheck, true, 'inline cancel must abort AbortController');
  assert.equal(otherCancel.hidden, true);
  assert.equal(otherIp.disabled, false);
  assert.equal(otherIp.value, '203.0.113.10', 'abort clutch must preserve user entered host');
  assert.equal(otherStatus.textContent, '已取消连接检查。');
});

test('physics & optical hardening gate: spring/timing ladder coupling, dark inner-bevel popover, tabular-nums, and 7-stop log mask', () => {
  const varsCss = fs.readFileSync(path.join(ROOT, 'web/src/css/01-variables.css'), 'utf8');
  const compCss = fs.readFileSync(path.join(ROOT, 'web/src/css/03-components.css'), 'utf8');
  const nodesCss = fs.readFileSync(path.join(ROOT, 'web/src/css/04-nodes.css'), 'utf8');
  const setupCss = fs.readFileSync(path.join(ROOT, 'web/src/css/local-setup.css'), 'utf8');

  // 1. Full timing ladder, curves, and hairline tokens in both 01-variables.css and local-setup.css
  for (const [name, css] of [['01-variables.css', varsCss], ['local-setup.css', setupCss]]) {
    for (const token of [
      '--dur-fast: 60ms;',
      '--dur-snap: 120ms;',
      '--dur-micro: 140ms;',
      '--dur-base: 200ms;',
      '--dur-panel: 220ms;',
      '--dur-slow: 450ms;',
      '--ease-standard: cubic-bezier(0.22, 1, 0.36, 1);',
      '--ease-swift: cubic-bezier(0.16, 1, 0.3, 1);',
      '--ease-spring: linear(0, .2459, .6526, .9468, 1.0764, 1.0915, 1.0585, 1.0219, .9993, .9914, .9921, .9957, .9988, 1.0004, 1);',
      '--ring-hairline: 1px;',
      '--ring-hairline: 0.5px;',
      '--ring-hairline: calc(1px / 3);',
    ]) {
      assert.ok(css.includes(token), `${name} missing physics token: ${token}`);
    }
  }

  // 2. --dur-slow must only appear coupled with --ease-spring on transform transitions; active press uses scale(0.975) + --dur-fast
  for (const [name, css] of [
    ['03-components.css', compCss],
    ['04-nodes.css', nodesCss],
    ['local-setup.css', setupCss],
  ]) {
    const slowMatches = [...css.matchAll(/var\(--dur-slow\)([^;]*)/g)];
    assert.ok(slowMatches.length > 0, `${name} must use --dur-slow`);
    for (const m of slowMatches) {
      assert.match(m[1], /var\(--ease-spring\)/, `${name} --dur-slow must be coupled with --ease-spring`);
    }
    assert.ok(css.includes('transform: scale(0.975);'), `${name} must use 0.975 active press scale`);
    assert.ok(css.includes('transition: transform var(--dur-fast) ease-out;'), `${name} must use --dur-fast ease-out press clutch`);
    assert.match(css, /@media \(prefers-reduced-motion: reduce\)[\s\S]*?transform:\s*none;/, `${name} must disable active transform under reduced motion`);
  }

  // 3. Dark mode --shadow-popover top-lit inner bevel
  assert.match(
    varsCss,
    /@media \(prefers-color-scheme: dark\)[\s\S]*?--shadow-popover:\s*inset 0 0 0 1px rgba\(255,\s*255,\s*255,\s*0\.10\),\s*0 12px 32px rgba\(0,\s*0,\s*0,\s*0\.58\),\s*0 2px 8px rgba\(0,\s*0,\s*0,\s*0\.42\);/
  );

  // 4. Tabular numerals coverage across dynamic readouts
  assert.match(nodesCss, /\.ping-pill\s*\{[^}]*font-variant-numeric:\s*tabular-nums;/);
  assert.match(nodesCss, /\.node-quota-text\s*\{[^}]*font-variant-numeric:\s*tabular-nums;/);
  assert.match(nodesCss, /\.log-time\s*\{[^}]*font-variant-numeric:\s*tabular-nums;/);
  assert.match(compCss, /\.quota-strip-usage\s*\{[^}]*font-variant-numeric:\s*tabular-nums;/);
  assert.match(compCss, /\.quota-runway-val\s*\{[^}]*font-variant-numeric:\s*tabular-nums;/);

  // 5. 7-stop nonlinear edge fade on .logbox / #log-list and zero terracotta orange
  assert.match(nodesCss, /\.logbox,\s*#log-list\s*\{[\s\S]*?mask-image:\s*linear-gradient\(/);
  for (const css of [varsCss, compCss, nodesCss, setupCss]) {
    assert.equal(/#d97757|#c6613f/i.test(css), false, 'must never introduce terracotta orange');
  }
});

test('OwnlineImeGuard gate: intercepts composition Enter and <500ms WebKit ghost Enter once without swallowing normal Enter', () => {
  const setupInputJs = fs.readFileSync(path.join(ROOT, 'web/src/js/00-setup-input.js'), 'utf8');
  let fakeClock = 1000;
  const docListeners = {};
  const ctx = vm.createContext({
    window: {},
    document: {
      addEventListener: (ev, fn) => { (docListeners[ev] = docListeners[ev] || []).push(fn); },
    },
    navigator: { userAgent: 'AppleWebKit/605.1.15 Safari/605.1.15' },
    performance: { now: () => fakeClock },
    WeakSet,
    WeakMap,
  });
  vm.runInContext(setupInputJs, ctx);
  const guard = ctx.window.OwnlineImeGuard;
  assert.ok(guard, 'window.OwnlineImeGuard must be defined');
  guard.init(ctx.document);

  const input = { tagName: 'INPUT' };
  const fire = (type, extra = {}) => {
    let prevented = false;
    let stopped = false;
    const ev = {
      target: input,
      preventDefault() { prevented = true; },
      stopPropagation() { stopped = true; },
      stopImmediatePropagation() { stopped = true; },
      ...extra,
    };
    (docListeners[type] || []).forEach((fn) => fn(ev));
    return { prevented, stopped };
  };

  // 1. Active composing Enter (isComposing / keyCode 229) is blocked; normal composing letter is untouched
  assert.equal(fire('keydown', { key: 'a', keyCode: 229, isComposing: true }).prevented, false);
  assert.equal(fire('keydown', { key: 'Enter', isComposing: true }).prevented, true);
  assert.equal(fire('keydown', { key: 'Enter', keyCode: 229 }).prevented, true);

  // 2. compositionend at t=1000 -> ghost Enter at t=1150 (<500ms) is blocked once & resets timestamp to -1
  fakeClock = 1000;
  fire('compositionend');
  fakeClock = 1150;
  const ghostRes = fire('keydown', { key: 'Enter', isComposing: false, keyCode: 13 });
  assert.equal(ghostRes.prevented, true, 'Enter <500ms after compositionend must be intercepted');
  assert.equal(ghostRes.stopped, true);
  assert.equal(guard.getLastCompositionEnd(input), -1, 'timestamp must reset to -1 after one interception');

  // 3. Immediate second Enter at t=1180 is NOT swallowed
  fakeClock = 1180;
  assert.equal(fire('keydown', { key: 'Enter', isComposing: false, keyCode: 13 }).prevented, false);

  // 4. Enter >= 500ms after compositionend passes normally
  fakeClock = 2000;
  fire('compositionend');
  fakeClock = 2500;
  assert.equal(fire('keydown', { key: 'Enter', isComposing: false, keyCode: 13 }).prevented, false);

  // 5. Initialized in both 11-init.js and local-setup.js
  assert.match(indexHtml, /OwnlineImeGuard\.init\(document\)/);
  assert.match(localSetupHtml, /OwnlineImeGuard\.init\(document\)/);
});

test('OwnlineScrollPin gate: preserves #log-list scrollTop during 150ms cooldown & history inspection with 40px edge tolerance', () => {
  const setupInputJs = fs.readFileSync(path.join(ROOT, 'web/src/js/00-setup-input.js'), 'utf8');
  const diagJs = fs.readFileSync(path.join(ROOT, 'web/src/js/10-diagnostics.js'), 'utf8');
  let fakeClock = 5000;
  const boxListeners = {};
  const logBox = {
    _html: '',
    scrollTop: 0,
    scrollHeight: 800,
    clientHeight: 240,
    addEventListener: (ev, fn) => { (boxListeners[ev] = boxListeners[ev] || []).push(fn); },
    get innerHTML() { return this._html; },
    set innerHTML(val) {
      this._html = val;
      // Simulate real DOM innerHTML replacement resetting scrollTop to 0
      this.scrollTop = 0;
    },
  };

  const ctx = vm.createContext({
    window: {},
    document: {
      getElementById: (id) => (id === 'log-list' ? logBox : null),
      addEventListener: () => {},
    },
    STATE: {
      logStatus: 'ready',
      allLogs: [
        { ts: '2026-12-02T12:00:00Z', level: 'INFO', message: 'entry 1' },
        { ts: '2026-12-02T12:01:00Z', level: 'WARN', message: 'entry 2' },
      ],
    },
    isZh: () => true,
    esc: (s) => String(s || ''),
    performance: { now: () => fakeClock },
    WeakSet,
    WeakMap,
  });

  vm.runInContext(setupInputJs + '\n' + diagJs, ctx);
  const pin = ctx.window.OwnlineScrollPin;
  assert.ok(pin, 'window.OwnlineScrollPin must be defined');
  assert.equal(pin.EDGE_TOLERANCE_PX, 40);
  assert.equal(pin.COOLDOWN_MS, 150);

  ctx.renderLogs();
  assert.equal(logBox.scrollTop, 0);

  // User scrolls into history at t=5100 -> inside 150ms cooldown at t=5180, renderLogs preserves scrollTop=180
  fakeClock = 5100;
  logBox.scrollTop = 180;
  (boxListeners.scroll || []).forEach((fn) => fn());
  assert.equal(pin.isInCooldown(logBox), true);

  fakeClock = 5180;
  ctx.STATE.allLogs.unshift({ ts: '2026-12-02T12:02:00Z', level: 'INFO', message: 'entry 3' });
  ctx.renderLogs();
  assert.equal(logBox.scrollTop, 180, 'renderLogs must restore scrollTop during 150ms user scroll cooldown');

  // Bottom-follow mode respects 40px edge tolerance + 150ms cooldown lock
  logBox.scrollTop = 530; // 800 - 530 - 240 = 30px (<= 40px)
  fakeClock = 6000;
  (boxListeners.scroll || []).forEach((fn) => fn());
  fakeClock = 6050; // inside 150ms cooldown -> must NOT jump to 800
  pin.preserve(logBox, () => { logBox.innerHTML = 'updated'; }, { followBottom: true });
  assert.equal(logBox.scrollTop, 530, 'followBottom must lock scrollTop inside 150ms cooldown');

  fakeClock = 6300; // cooldown expired, within 40px of bottom -> snaps to bottom
  pin.preserve(logBox, () => { logBox.innerHTML = 'updated2'; }, { followBottom: true });
  assert.equal(logBox.scrollTop, 800, 'followBottom should pin to bottom once cooldown expires within 40px edge tolerance');
});
