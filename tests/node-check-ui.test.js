const { readView, readStyle, readTsJs, listViews, listStyles } = require('./_web_src');
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

function createUI(fetchImpl, confirm = () => true, { inlineFp = false } = {}) {
  const html = fs.readFileSync('web/index.html', 'utf8');
  const ids = [
    'other-credential', 'other-connect', 'other-key-status', 'other-connect-status',
    'other-check-result', 'other-ip', 'other-passphrase', 'other-passphrase-wrap',
    'view-setup', 'node-install-confirm-box',
    'btn-submit-addnode', 'addnode-submit-status', 'install-task', 'install-task-title',
    'install-task-message', 'install-task-refresh', 'install-task-dismiss',
    ...(inlineFp ? ['other-fingerprint-box', 'other-fingerprint-value', 'other-trust-host', 'other-reject-host'] : [])
  ];
  const elements = {};
  for (const id of ids) elements[id] = {
    value: '', disabled: false, open: false, hidden: id === 'other-passphrase-wrap',
    style: { display: '' }, textContent: '', listeners: {}, attributes: {},
    addEventListener(k, v) {
      const previous = this.listeners[k];
      this.listeners[k] = (...args) => { if (previous) previous(...args); v(...args); };
    },
    setAttribute(k, v) { this.attributes[k] = v; },
    removeAttribute(k) { delete this.attributes[k]; },
    focus() { this.focused = true; }
  };
  elements['other-ip'].value = '8.8.8.8';
  elements['view-setup'].style.display = 'block';
  const storage = {};
  const context = {
    document: { getElementById: id => elements[id] || null },
    window: { confirm },
    localStorage: {
      getItem: k => storage[k],
      setItem: (k, v) => { storage[k] = String(v); },
      removeItem: k => { delete storage[k]; }
    },
    STATE: { nodeCheckAvailable: true },
    otherPrivateKey: '',
    otherCheckController: null,
    pendingNodeInstall: null,
    AbortController,
    fetch: fetchImpl,
    switchScene: () => {},
    initInstallProgress: () => {},
    setTimeout,
    clearTimeout
  };
  vm.createContext(context);
  const a = html.indexOf('  function setOtherCheckBusy('), b = html.indexOf('  function esc(', a);
  const c = html.indexOf('  function initOtherConnection()'), d = html.indexOf('  function detectClient()', c);
  vm.runInContext(readTsJs('00-setup-input.js') + html.slice(a, b) + html.slice(c, d), context);
  context.initOtherConnection();
  return { elements, context, storage };
}

test('password is sent to the pinned host only after fingerprint confirmation and is cleared on success', async () => {
  const requests = [];
  const { elements } = createUI(async (_url, opts) => {
    requests.push(JSON.parse(opts.body));
    const data = requests.length === 1
      ? { ok: false, code: 'HOST_KEY_CONFIRMATION', fingerprint: 'SHA256:' + 'A'.repeat(43) }
      : { ok: true, result: { os: 'ubuntu', version: '22.04', architecture: 'x86_64', root: true, existing_singbox: false, singbox_service: 'inactive' } };
    return { json: async () => data };
  });
  elements['other-credential'].value = 'fixture-password';
  await elements['other-connect'].onclick();
  assert.equal(requests.length, 2);
  assert.equal(requests[1].fingerprint, 'SHA256:' + 'A'.repeat(43));
  assert.equal(elements['other-credential'].value, '');
  assert.match(elements['other-check-result'].textContent, /尚未安装/);
  elements['other-ip'].listeners.input();
  assert.equal(elements['other-check-result'].style.display, 'none');
});

test('canceling the fingerprint challenge never sends a second request and preserves credential until leaving setup', async () => {
  let count = 0;
  const { elements, context } = createUI(
    async () => { count++; return { json: async () => ({ ok: false, code: 'HOST_KEY_CONFIRMATION', fingerprint: 'SHA256:' + 'A'.repeat(43) }) }; },
    () => false
  );
  elements['other-credential'].value = 'fixture-password';
  await elements['other-connect'].onclick();
  assert.equal(count, 1);
  assert.equal(elements['other-credential'].value, 'fixture-password');
  assert.match(elements['other-connect-status'].textContent, /已停止连接/);
  context.clearOtherSecret();
  assert.equal(elements['other-passphrase-wrap'].hidden, true);
});

test('pasted multiline key stays out of password field, preserves on error, and reveals passphrase only when encrypted', async () => {
  let body;
  let shouldSucceed = false;
  const { elements, context } = createUI(async (_url, opts) => {
    body = JSON.parse(opts.body);
    return { json: async () => shouldSucceed ? { ok: true, result: { os: 'ubuntu', root: true } } : { ok: false, message: 'fixture' } };
  });
  const unencryptedOpenSsh = '-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZWQyNTUxOQ==\n-----END OPENSSH PRIVATE KEY-----';
  let prevented = false;
  elements['other-credential'].listeners.paste({ clipboardData: { getData: () => unencryptedOpenSsh }, preventDefault() { prevented = true; } });
  assert(prevented);
  assert.equal(elements['other-credential'].value, '');
  assert.equal(elements['other-passphrase-wrap'].hidden, true);

  const encryptedPem = '-----BEGIN ENCRYPTED PRIVATE KEY-----\nMIIFDjBABgkqhkiG9w0BBQ0wMzAbBgkqhkiG9w0BBQwwDgQI\n-----END ENCRYPTED PRIVATE KEY-----';
  elements['other-credential'].listeners.paste({ clipboardData: { getData: () => encryptedPem }, preventDefault() {} });
  assert.equal(elements['other-passphrase-wrap'].hidden, false);

  await elements['other-connect'].onclick();
  assert.equal(body.private_key, encryptedPem);
  assert.equal(context.otherPrivateKey, encryptedPem, 'failed check retains key in memory so user can fix IP or passphrase');

  shouldSucceed = true;
  await elements['other-connect'].onclick();
  assert.equal(context.otherPrivateKey, '');
  assert.equal(elements['other-key-status'].textContent, '');
  assert.equal(elements['other-passphrase-wrap'].hidden, true);
});

test('a key inserted without multiline clipboard support is not sent as a password', async () => {
  let calls = 0;
  const { elements } = createUI(async () => { calls++; throw new Error('must not run'); });
  elements['other-credential'].value = '-----BEGIN OPENSSH PRIVATE KEY-----truncated';
  await elements['other-connect'].onclick();
  assert.equal(calls, 0);
  assert.match(elements['other-connect-status'].textContent, /完整的 SSH 私钥/);
});

test('returning to the dashboard aborts the check and discards late responses', async () => {
  let finish;
  const { elements, context } = createUI(() => new Promise(resolve => { finish = resolve; }));
  elements['other-credential'].value = 'fixture-password';
  const pending = elements['other-connect'].onclick();
  context.clearOtherSecret();
  finish({ json: async () => ({ ok: true, result: { os: 'ubuntu' } }) });
  await pending;
  assert.equal(elements['other-check-result'].style.display, 'none');
  assert.equal(elements['other-connect-status'].textContent, '已取消连接检查。');
});

test('successful connection check with https://user@ip:port sanitizes spec and dispatches automatic addnode', async () => {
  const requests = [];
  const { elements, storage } = createUI(async (url, opts) => {
    requests.push({ url, body: JSON.parse(opts.body) });
    if (url.includes('/api/node/check')) {
      return {
        json: async () => ({
          ok: true,
          check_ticket: 'a'.repeat(64),
          result: {
            os: 'ubuntu',
            version: '22.04',
            architecture: 'x86_64',
            username: 'ubuntu',
            root: false,
            sudo_nopasswd: true,
            existing_singbox: false,
            singbox_service: 'inactive',
            ready_for_install: true
          }
        })
      };
    }
    if (url.includes('/api/addnode')) {
      return { json: async () => ({ ok: true, job: 'feedbeef1234' }) };
    }
    throw new Error('unexpected url: ' + url);
  });

  elements['other-ip'].value = '  https://ubuntu@8.8.8.8:2222/console  ';
  elements['other-credential'].value = 'valid-sudo-pass';
  await elements['other-connect'].onclick();

  assert.equal(elements['other-ip'].value, 'ubuntu@8.8.8.8:2222');
  assert.equal(requests[0].body.host, '8.8.8.8');
  assert.equal(requests[0].body.username, 'ubuntu');
  assert.equal(requests[0].body.ssh_port, 2222);
  assert.equal(requests[0].body.auto_user, false);
  assert.equal(elements['node-install-confirm-box'].style.display, 'block');

  await elements['btn-submit-addnode'].onclick();

  assert.equal(requests.length, 2);
  const addnodeCall = requests[1];
  assert.match(addnodeCall.url, /\/api\/addnode/);
  assert.equal(addnodeCall.body.check_ticket, 'a'.repeat(64));
  assert.equal(addnodeCall.body.pass, undefined);
  assert.equal(addnodeCall.body.private_key, undefined);
  assert.equal(addnodeCall.body.passphrase, undefined);
  assert.equal(addnodeCall.body.port, 443);
  assert.equal(addnodeCall.body.name, '节点-8.8.8.8');
  assert.equal(addnodeCall.body.role, 'auto');

  assert.equal(storage.sb_job, 'feedbeef1234');
  assert.equal(elements['node-install-confirm-box'].style.display, 'none');
});

test('two-field setup uses default account, port, auto_user, automatic name and role without installing during check', async () => {
  const requests = [];
  const { elements, context } = createUI(async (url, opts) => {
    requests.push({ url, body: JSON.parse(opts.body) });
    return {
      json: async () => url.includes('/check')
        ? { ok: true, check_ticket: 'a'.repeat(64), result: { os: 'ubuntu', root: true, existing_singbox: false, singbox_service: 'inactive', ready_for_install: true } }
        : { ok: true, job: 'feedbeef1234' }
    };
  });
  context.initInstallProgress = () => {};
  elements['other-credential'].value = 'fixture-password';
  await elements['other-connect'].onclick();
  assert.equal(requests.length, 1);
  assert.equal(requests[0].body.username, 'root');
  assert.equal(requests[0].body.ssh_port, 22);
  assert.equal(requests[0].body.auto_user, true);
  await elements['btn-submit-addnode'].onclick();
  assert.equal(requests.length, 2);
  assert.equal(requests[1].body.name, '节点-8.8.8.8');
  assert.equal(requests[1].body.role, 'auto');
});

test('invalid inline SSH port focuses IP field, sets aria-invalid, and clears error after editing', async () => {
  let requests = 0;
  const { elements } = createUI(async () => { requests++; throw new Error('unexpected request'); });
  elements['other-ip'].value = '8.8.8.8:65536';
  elements['other-credential'].value = 'fixture-password';
  await elements['other-connect'].onclick();
  assert.equal(requests, 0);
  assert.equal(elements['other-ip'].focused, true);
  assert.equal(elements['other-ip'].attributes['aria-invalid'], 'true');
  assert.match(elements['other-connect-status'].textContent, /1–65535/);
  elements['other-ip'].value = '8.8.8.8';
  elements['other-ip'].listeners.input();
  assert.equal(elements['other-ip'].attributes['aria-invalid'], undefined);
});

test('missing visible credentials are identified cleanly', async () => {
  const { elements, context } = createUI(async () => { throw new Error('unexpected request'); });
  context.isZh = () => false;
  elements['other-ip'].value = '';
  await elements['other-connect'].onclick();
  assert.equal(elements['other-ip'].focused, true);
  assert.equal(elements['other-connect-status'].textContent, 'Enter the server public IP.');
  elements['other-ip'].value = '203.0.113.10';
  elements['other-ip'].listeners.input();
  await elements['other-connect'].onclick();
  assert.equal(elements['other-credential'].focused, true);
  assert.match(elements['other-connect-status'].textContent, /password/);
});

test('encrypted-key installation sends only the checked capability', async () => {
  const calls = [];
  const { elements, context } = createUI(async (url, opts) => {
    calls.push({ url, body: JSON.parse(opts.body) });
    return {
      json: async () => url.includes('/check')
        ? { ok: true, check_ticket: 'b'.repeat(64), result: { os: 'ubuntu', root: true, ready_for_install: true } }
        : { ok: true, job: 'fixture' }
    };
  });
  context.otherPrivateKey = '-----BEGIN OPENSSH PRIVATE KEY-----\nfixture\n-----END OPENSSH PRIVATE KEY-----';
  elements['other-passphrase'].value = 'fixture-phrase';
  await elements['other-connect'].onclick();
  await elements['btn-submit-addnode'].onclick();
  assert.equal(calls[0].body.passphrase, 'fixture-phrase');
  assert.equal(calls[1].body.check_ticket, 'b'.repeat(64));
  assert.equal(JSON.stringify(calls[1]).includes('fixture-phrase'), false);
  assert.equal(elements['other-passphrase'].value, '');
});

test('inline fingerprint box pins key without window.confirm and supports cancel + sudo label', async () => {
  const requests = [];
  const fp = 'SHA256:' + 'C'.repeat(43);
  const { elements } = createUI(
    async (_url, opts) => {
      requests.push(JSON.parse(opts.body));
      if (requests.length === 1) return { json: async () => ({ ok: false, code: 'HOST_KEY_CONFIRMATION', fingerprint: fp }) };
      return {
        json: async () => ({
          ok: true,
          check_ticket: 'd'.repeat(64),
          result: { os: 'ubuntu', version: '22.04', architecture: 'x86_64', username: 'ubuntu', root: false, sudo_nopasswd: true, existing_singbox: false, singbox_service: 'inactive', ready_for_install: true }
        })
      };
    },
    () => { throw new Error('window.confirm must not be called when inline card exists'); },
    { inlineFp: true }
  );
  elements['other-credential'].value = 'ubuntu-pass';
  const pending = elements['other-connect'].onclick();
  await new Promise(r => setImmediate(r));
  assert.equal(elements['other-fingerprint-box'].style.display, 'block');
  assert.equal(elements['other-fingerprint-value'].textContent, fp);
  elements['other-trust-host'].onclick();
  await pending;
  assert.equal(elements['other-fingerprint-box'].style.display, 'none');
  assert.equal(requests[1].fingerprint, fp);
  assert.match(elements['other-check-result'].textContent, /sudo 提权/);
});

test('inline fingerprint reject aborts cleanly without second request', async () => {
  const requests = [];
  const fp = 'SHA256:' + 'D'.repeat(43);
  const { elements } = createUI(
    async (_url, opts) => {
      requests.push(JSON.parse(opts.body));
      return { json: async () => ({ ok: false, code: 'HOST_KEY_CONFIRMATION', fingerprint: fp }) };
    },
    () => { throw new Error('window.confirm must not be called'); },
    { inlineFp: true }
  );
  elements['other-credential'].value = 'pass';
  const pending = elements['other-connect'].onclick();
  await new Promise(r => setImmediate(r));
  elements['other-reject-host'].onclick();
  await pending;
  assert.equal(requests.length, 1);
  assert.equal(elements['other-fingerprint-box'].style.display, 'none');
  assert.match(elements['other-connect-status'].textContent, /已停止连接/);
});
