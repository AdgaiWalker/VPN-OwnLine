const { readView, readStyle, readTsJs, listViews, listStyles } = require('./_web_src');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

function setup(server, fetchImpl = null) {
  const src = readTsJs('09-tencent.js');
  const ids = [
    'btn-tc-read', 'tc-sid', 'tc-skey', 'tc-read-status', 'tc-credential-fields',
    'tc-srv-section', 'tc-srvlist', 'tc-warn', 'tc-active-panel',
    'tc-report', 'tc-connection-slot', 'other-connection-slot', 'ssh-connection-fields',
    'other-check-result', 'node-install-confirm-box', 'other-credential', 'other-passphrase', 'other-ip'
  ];
  const e = {};
  for (const id of ids) {
    e[id] = {
      value: '',
      innerHTML: '',
      textContent: '',
      open: true,
      disabled: false,
      style: {},
      classList: { remove() {}, toggle() {} },
      focus() { this.focused = true; },
      dispatchEvent() { this.changed = true; },
      appendChild(child) { this.child = child; child.parentElement = this; },
      querySelectorAll() { return []; }
    };
  }
  e['other-credential'].value = 'old-secret';
  e['other-passphrase'].value = 'old-passphrase';
  let cleared = false;
  const c = {
    document: {
      getElementById: id => e[id] || null,
      querySelectorAll: () => []
    },
    sessionStorage: { getItem: () => null, setItem: () => {}, removeItem: () => {} },
    STATE: { tcServers: server ? [server] : [], tcPickedIndex: -1, csrfToken: 't' },
    esc: s => String(s || ''),
    fetch: fetchImpl || (async () => ({ ok: true, json: async () => ({ instances: [] }) })),
    clearOtherSecret() { cleared = true; },
    Event: class {},
    setTimeout: () => 0
  };
  vm.createContext(c);
  vm.runInContext(src, c);
  c.initTencentPanel();
  return { c, e, cleared: () => cleared };
}

test('selected Tencent server directly fills the shared SSH form and clears previous secrets without intermediate button', () => {
  const { c, e, cleared } = setup({ ip: '203.0.113.10', region: 'Singapore' });
  c.pickTcServer(0);
  assert(cleared());
  assert.equal(e['other-ip'].value, '203.0.113.10');
  assert(e['other-ip'].changed);
  assert.equal(e['other-credential'].value, '');
  assert.equal(e['other-passphrase'].value, '');
  assert.equal(e['tc-connection-slot'].child, e['ssh-connection-fields']);
  assert(e['other-credential'].focused);
});

test('a server without a public IP does not proceed', () => {
  const { c, e } = setup({ ip: '' });
  c.pickTcServer(0);
  assert.match(e['tc-report'].textContent, /没有可用的公网 IP/);
  assert.equal(e['tc-connection-slot'].child, undefined);
});

test('single complete Tencent instance auto-selects into SSH slot and failed lookup preserves API keys', async () => {
  let shouldFail = true;
  const { e } = setup(null, async () => {
    if (shouldFail) return { ok: true, json: async () => ({ error: 'AuthFailure.SecretIdNotFound' }) };
    return { ok: true, json: async () => ({ instances: [{ name: 'SG-01', ip: '43.134.1.2', region: '新加坡' }], incomplete_regions: [] }) };
  });
  e['tc-sid'].value = 'AKIDfixture';
  e['tc-skey'].value = 'SKEYfixture';
  e['btn-tc-read'].onclick();
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  assert.equal(e['tc-sid'].value, 'AKIDfixture', 'API error preserves SecretId so user can fix typo');
  assert.equal(e['tc-skey'].value, 'SKEYfixture', 'API error preserves SecretKey so user can fix typo');

  shouldFail = false;
  e['btn-tc-read'].onclick();
  await new Promise(r => setImmediate(r));
  await new Promise(r => setImmediate(r));
  assert.equal(e['tc-sid'].value, '');
  assert.equal(e['tc-skey'].value, '');
  assert.equal(e['other-ip'].value, '43.134.1.2');
  assert.equal(e['tc-connection-slot'].child, e['ssh-connection-fields']);
});
