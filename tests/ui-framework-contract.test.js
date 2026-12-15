const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const ROOT = path.resolve(__dirname, '..');
const UI = path.join(ROOT, 'ui');

function walk(dir, out = []) {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    if (ent.name === 'node_modules' || ent.name === 'dist') continue;
    const p = path.join(dir, ent.name);
    if (ent.isDirectory()) walk(p, out);
    else out.push(p);
  }
  return out;
}

function readUi(rel) {
  return fs.readFileSync(path.join(UI, rel), 'utf8');
}

test('ui monorepo workspace manifests and Preact apps are valid', () => {
  assert.ok(fs.existsSync(path.join(UI, 'pnpm-workspace.yaml')), 'missing ui/pnpm-workspace.yaml');
  const manifests = [
    'ui/package.json',
    'ui/tsconfig.base.json',
    'ui/packages/core-sdk/package.json',
    'ui/packages/ui-kit/package.json',
    'ui/apps/desktop/package.json',
    'ui/apps/web/package.json',
  ];
  for (const rel of manifests) {
    const raw = fs.readFileSync(path.join(ROOT, rel), 'utf8');
    const parsed = JSON.parse(raw);
    assert.equal(typeof parsed, 'object', `${rel} must be valid JSON object`);
  }
  const desktopPkg = JSON.parse(readUi('apps/desktop/package.json'));
  const webPkg = JSON.parse(readUi('apps/web/package.json'));
  assert.ok(desktopPkg.dependencies.preact, 'desktop app must use Preact');
  assert.ok(webPkg.dependencies.preact, 'web app must use Preact');
  assert.equal(Boolean(desktopPkg.dependencies.react), false, 'desktop app must not carry React 19 alongside Preact');
  assert.equal(Boolean(webPkg.dependencies.react), false, 'web app must not carry React 19 alongside Preact');
});

test('ui core-sdk errors.json, password-policy.json, and onboarding.json stay synced with contracts/', () => {
  const src = fs.readFileSync(path.join(ROOT, 'contracts/errors.json'), 'utf8');
  const mirror = readUi('packages/core-sdk/src/generated/errors.json');
  assert.equal(mirror, src, 'ui core-sdk errors.json must match contracts/errors.json');

  const pwPolicySrc = fs.readFileSync(path.join(ROOT, 'contracts/password-policy.json'), 'utf8');
  const pwPolicyMirror = readUi('packages/core-sdk/src/generated/password-policy.json');
  assert.equal(pwPolicyMirror, pwPolicySrc, 'ui core-sdk password-policy.json must match contracts/password-policy.json');
  const parsedPolicy = JSON.parse(pwPolicySrc);
  assert.equal(parsedPolicy.min_length, 12, 'password-policy min_length must be 12');

  const onbSrc = fs.readFileSync(path.join(ROOT, 'contracts/onboarding.json'), 'utf8');
  const onbMirror = readUi('packages/core-sdk/src/generated/onboarding.json');
  assert.equal(onbMirror, onbSrc, 'ui core-sdk onboarding.json must match contracts/onboarding.json');
});

test('ui core-sdk exports password validator and Transport methods with valid /api routes', () => {
  const indexSrc = readUi('packages/core-sdk/src/index.ts');
  assert.match(indexSrc, /export \* from "\.\/password"/, 'core-sdk must export password module');

  const pwSrc = readUi('packages/core-sdk/src/password.ts');
  assert.match(pwSrc, /from\s+["']\.\/generated\/password-policy\.json["']/, 'password.ts must load SSOT password-policy.json');
  assert.match(pwSrc, /export const MIN_PASSWORD_LENGTH\b/, 'missing MIN_PASSWORD_LENGTH');
  assert.match(pwSrc, /export function validatePasswordStrength\b/, 'missing validatePasswordStrength');
  assert.match(pwSrc, /ERR_WEAK_PASSWORD/, 'password validator must reference ERR_WEAK_PASSWORD');
  assert.equal(pwSrc.includes('Math.random'), false, 'password.ts must never fall back to Math.random()');

  const transportSrc = readUi('packages/core-sdk/src/transport.ts');
  for (const sym of ['HttpTransport', 'WailsTransport', 'probePorts', 'getStatus', 'getQuotaGuard']) {
    assert.ok(transportSrc.includes(sym), `transport.ts missing ${sym}`);
  }

  const allowedApiRoutes = new Set([
    '/api/bootstrap', '/api/nodes', '/api/events', '/api/status.json', '/api/quota/guard',
    '/api/user', '/api/password/state', '/api/password/change',
    '/api/vault/status', '/api/vault/submit', '/api/vault/cancel',
    '/api/check', '/api/install', '/api/probe-ports', '/api/quit',
    '/api/status', '/api/tencent/instances', '/api/update',
    '/api/qr', '/api/logs', '/api/backup', '/api/restore', '/api/verify', '/api/repair',
    '/api/ping', '/api/rotate', '/api/node/check', '/api/addnode', '/api/editnode',
    '/api/removenode', '/api/hy2/toggle', '/api/warp/toggle', '/api/relay/bind',
    '/api/relay/switch', '/api/relay/unbind', '/api/relay/auto-pair',
    '/api/quota/settings', '/api/quota/reconcile', '/api/node/join-token',
    '/api/resetpw', '/api/job', '/api/node/job', '/api/system/check_update',
    '/api/system/upgrade', '/api/system/upgrade-status', '/api/domain/change',
    '/api/feedback', '/api/ux/episode', '/api/settings',
  ]);
  const apiRouteRe = /\/api\/[a-zA-Z0-9_./-]+/g;
  const uiFiles = walk(UI).filter((p) => /\.(ts|tsx|js|jsx)$/.test(p));
  for (const f of uiFiles) {
    const txt = fs.readFileSync(f, 'utf8');
    for (const match of txt.matchAll(apiRouteRe)) {
      assert.ok(
        allowedApiRoutes.has(match[0]),
        `unregistered /api route ${match[0]} referenced in ${path.relative(ROOT, f)}`,
      );
    }
  }
});

test('ui-kit exports required accessible components and dark/reduced-motion tokens', () => {
  const kitIndex = readUi('packages/ui-kit/src/index.ts');
  const requiredComponents = [
    'StepRail',
    'ErrorCard',
    'PortStatusList',
    'PasswordStrengthField',
    'QrConnectCard',
    'CloudGuidePanel',
  ];
  for (const name of requiredComponents) {
    assert.ok(kitIndex.includes(name), `ui-kit index.ts must export ${name}`);
    const compPath = path.join(UI, 'packages/ui-kit/src/components', `${name}.tsx`);
    assert.ok(fs.existsSync(compPath), `missing ui-kit component ${name}.tsx`);
  }

  const tokensCss = readUi('packages/ui-kit/src/tokens.css');
  assert.match(tokensCss, /prefers-color-scheme:\s*dark/, 'tokens.css must support dark mode');
  assert.match(tokensCss, /prefers-reduced-motion:\s*reduce/, 'tokens.css must support prefers-reduced-motion');
});

test('desktop and web React apps integrate core-sdk and ui-kit flows', () => {
  const desktopApp = readUi('apps/desktop/src/App.tsx');
  for (const sym of [
    'StepRail',
    'PortStatusList',
    'PasswordStrengthField',
    'QrConnectCard',
    'CloudGuidePanel',
    'ErrorCard',
    'validatePasswordStrength',
    'probePorts',
    'ERR_HOST_KEY_UNTRUSTED',
    'ERR_WEAK_PASSWORD',
  ]) {
    assert.ok(desktopApp.includes(sym), `desktop App.tsx missing ${sym}`);
  }
  assert.equal(desktopApp.includes('computeHostFingerprintPreview'), false, 'desktop App.tsx must not fabricate host fingerprints');
  assert.equal(desktopApp.includes('/sub/clash'), false, 'desktop App.tsx must not hardcode invalid /sub/clash route');

  const qrCard = readUi('packages/ui-kit/src/components/QrConnectCard.tsx');
  assert.equal(qrCard.includes('buildDeterministicMatrix'), false, 'QrConnectCard must not render fake decorative QR matrices');

  const webApp = readUi('apps/web/src/App.tsx');
  assert.ok(webApp.includes('DashboardApp'), 'web App.tsx must re-export DashboardApp');
  const webDashSrc = [
    readUi('apps/web/src/pages/DashboardApp.tsx'),
    readUi('apps/web/src/dashboard/api.ts'),
    readUi('apps/web/src/dashboard/state.ts'),
    readUi('apps/web/src/dashboard/QuotaBanner.tsx'),
  ].join('\n');
  for (const sym of [
    '/api/bootstrap',
    '/api/events',
    'loadSwrSnapshot',
    'saveSwrSnapshot',
    'getQuotaThreshold',
    'quota.value.guards',
  ]) {
    assert.ok(webDashSrc.includes(sym), `web dashboard missing ${sym}`);
  }
  assert.equal(webDashSrc.includes('ERR_SSH_TIMEOUT'), false, 'web dashboard must not misclassify panel HTTP errors as ERR_SSH_TIMEOUT');
});

test('ui sources contain zero emojis, zero forbidden secret storage, and zero browser spoofing', () => {
  const files = walk(UI).filter((p) => /\.(ts|tsx|js|jsx|css|html)$/.test(p));
  assert.ok(files.length >= 14, 'expected ui source files');
  const emojiRe = /[\u{1F300}-\u{1FAFF}\u2600-\u26FF\u2700-\u2705\u2708-\u270D\u2728\u274C\u274E\u2753-\u2755\u2757\u2795-\u2797\u27B0\u27BF]/u;
  const secretStorageRe = /(?:localStorage|sessionStorage)\.setItem\(\s*['"][^'"]*(?:password|passwd|passphrase|secret|private_key|sub_token)/i;
  const spoofRe = /Object\.defineProperty\s*\(\s*(?:navigator|Intl|document\.fonts)\b|Intl\.DateTimeFormat\s*=|navigator\.(?:language|languages)\s*=/;
  for (const f of files) {
    const txt = fs.readFileSync(f, 'utf8');
    assert.equal(emojiRe.test(txt), false, `forbidden emoji in ${f}`);
    assert.equal(secretStorageRe.test(txt), false, `secret storage violation in ${f}`);
    assert.equal(spoofRe.test(txt), false, `browser spoofing violation in ${f}`);
  }
});

test('gitignore excludes ui node_modules and dist artifacts', () => {
  const gi = fs.readFileSync(path.join(ROOT, '.gitignore'), 'utf8');
  assert.match(gi, /^node_modules\/$/m, '.gitignore must ignore node_modules/');
  assert.match(gi, /^dist\/$/m, '.gitignore must ignore dist/');
});
