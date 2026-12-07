const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const html = fs.readFileSync(path.join(__dirname, '../web/index.html'), 'utf8');

function source(name) {
  const match = html.match(new RegExp('^  function ' + name + '\\([^\\n]*\\)\\s*\\{[\\s\\S]*?^  \\}', 'm'));
  assert(match, `missing ${name}`);
  return match[0];
}

test('deriveNodeState: accurately computes health, hy2 capability, and evening congestion flag', () => {
  const c = vm.createContext({
    esc: (s) => String(s == null ? '' : s),
    isZh: () => true,
    Date: { now: () => 1762780000000 },
    window: {}
  });

  vm.runInContext(source('deriveNodeState'), c);

  const nodes = [
    { name: '美西 · 硅谷', host: '43.153.56.137', port: 443, role: 'exit', country: 'US', type: 'vless' },
    { name: '香港 · HK01', host: '203.0.113.10', port: 443, role: 'relay', country: 'CN' }
  ];

  // Case 1: High latency international congestion (245ms >= 220ms) -> isCongested true
  const status1 = {
    '美西 · 硅谷': { ok: true, cn_ok: true, cn_ms: 245 }
  };
  const m1 = c.deriveNodeState(nodes[0], nodes, status1, {}, true);
  assert.equal(m1.hasHy2, true, 'overseas exit should have HY2 support');
  assert.equal(m1.isHy2Active, false, 'HY2 initially inactive');
  assert.equal(m1.isCongested, true, 'evening congestion detected on 245ms');

  // Case 2: Normal low latency (80ms) -> isCongested false
  const status2 = {
    '美西 · 硅谷': { ok: true, cn_ok: true, cn_ms: 80 }
  };
  const m2 = c.deriveNodeState(nodes[0], nodes, status2, {}, true);
  assert.equal(m2.isCongested, false, 'normal latency should not trigger congestion');

  // Case 3: Domestic relay node -> hasHy2 false for relay role
  const m3 = c.deriveNodeState(nodes[1], nodes, status1, {}, true);
  assert.equal(m3.isDomestic, true);
});

test('updateContextualAwakening: silently auto-heals HY2 on congestion and surfaces paid ISP / relay capsules', () => {
  let innerHTML = '';
  let display = 'none';
  const container = {
    set innerHTML(val) { innerHTML = val; },
    get innerHTML() { return innerHTML; },
    style: {
      set display(val) { display = val; },
      get display() { return display; }
    }
  };
  const hy2Calls = [];

  const c = vm.createContext({
    document: {
      getElementById: (id) => (id === 'contextual-awakening' ? container : null)
    },
    esc: (s) => String(s == null ? '' : s),
    isZh: () => true,
    window: {},
    toggleHy2: (name, host, enable, opts) => { hy2Calls.push({ name, host, enable, opts }); }
  });

  vm.runInContext(source('updateContextualAwakening'), c);

  const nodes = [
    { name: '美西 · 硅谷', host: '43.153.56.137', port: 443, role: 'exit', country: 'US', type: 'vless' }
  ];

  // 1. High latency probe silently auto-heals HY2 without bothering the user with a HY2 toggle button,
  //    and surfaces the paid domestic relay option if no domestic relay exists
  const highLatencyStatus = {
    '美西 · 硅谷': { ok: true, cn_ok: true, cn_ms: 260 }
  };
  c.updateContextualAwakening(nodes, highLatencyStatus);

  assert.equal(hy2Calls.length, 1, 'congestion must silently trigger HY2 auto-heal once');
  assert.deepEqual(JSON.parse(JSON.stringify(hy2Calls[0])), { name: '美西 · 硅谷', host: '43.153.56.137', enable: true, opts: { silent: true } });
  assert.doesNotMatch(innerHTML, /ownlineAwakenHy2/, 'manual HY2 awakening option must not be shown');
  assert.equal(display, 'block', 'paid domestic relay suggestion surfaces when congested without relay');
  assert.match(innerHTML, /switchScene\('setup'\)/, 'add relay action button must be wired');

  // 2. Once HY2 is active and latency is healthy, capsule disappears
  nodes[0].hy2_enabled = true;
  c.updateContextualAwakening(nodes, { '美西 · 硅谷': { ok: true, cn_ok: true, cn_ms: 120 } });
  assert.equal(display, 'none', 'container must be hidden when HY2 is active and healthy');

  // 3. Datacenter hosting IP risk without residential ISP triggers mount_isp awakening (paid asset)
  nodes[0].iphealth = { hosting: true, proxy: false };
  c.updateContextualAwakening(nodes, { '美西 · 硅谷': { ok: true, cn_ok: true, cn_ms: 120 } });
  assert.equal(display, 'block', 'container must surface ISP risk awakening');
  assert.match(innerHTML, /window\.ownlineMountIsp\(0\)/, 'mount ISP action button must be wired');

  // 4. Mounted ISP + active HY2 + peak latency with no relay triggers relay awakening (paid asset)
  nodes[0].isp = { type: 'socks', server: '198.51.100.1', server_port: 1080 };
  c.updateContextualAwakening(nodes, { '美西 · 硅谷': { ok: true, cn_ok: true, cn_ms: 260 } });
  assert.equal(display, 'block', 'container must surface relay awakening when HY2 is active yet congested');
  assert.match(innerHTML, /switchScene\('setup'\)/, 'add relay action button must be wired');
});

test('refreshState: anti-race protection pauses during user operations', () => {
  let calledJsonRequest = false;
  const c = vm.createContext({
    window: { isTogglingHy2: true },
    document: { getElementById: () => null },
    location: { protocol: 'https:' },
    jsonRequest: () => { calledJsonRequest = true; return Promise.resolve(); },
    AbortController: class { abort() {} }
  });

  vm.runInContext(source('refreshState'), c);
  c.refreshState();

  // With isTogglingHy2 = true, refreshState returns immediately without making network calls
  assert.equal(calledJsonRequest, false, 'refreshState should not make network calls when isTogglingHy2 is true');
});
