// Offline integration check for dsh 0.2.1-rc.3, Node 24 and a local OwnLine build.
// No account, user profile, model request, SSH target or plugin install required.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { delimiter, dirname, join, resolve } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath, pathToFileURL } from 'node:url';

const self = fileURLToPath(import.meta.url);
const root = resolve(dirname(self), '..');
const fixture = name => join(root, 'scripts', 'dsh_fixtures', name);
const calls = {
  doctor: {}, status: {},
  plan_intent: { intent: '已有节点，只给 iPhone 接入，不额外购买服务器' },
  logs: { limit: 1 },
};
const liveOnly = ['vault_request', 'ssh_check', 'install', 'apply', 'create_device_pairing', 'verify_device'];
const prefix = 'mcp__ownline__';
let stage = 'input';

function checkResult(data, mode, name) {
  assert.equal(data.mode, mode);
  assert.equal(data.ok, true);
  assert.ok(data.code);
  assert.equal(data.code === 'MCP_MOCK', mode === 'mock');
  if (mode === 'live') {
    assert.ok(Array.isArray(data.next_actions));
    assert.ok(data.evidence && typeof data.evidence === 'object');
    assert.equal(data.requires_confirmation, false);
    if (name === 'doctor') assert.equal(data.state.checked, true);
    if (name === 'status') assert.equal(data.state.daemon_running, false);
    if (name === 'plan_intent') {
      assert.equal(data.state.plan.goal, 'pair_device');
      assert.equal(data.state.plan.purchase, false);
      assert.ok(!data.state.plan.steps.includes('deploy_node'));
    }
    if (name === 'logs') assert.equal(data.state.event_count, 0);
  }
}

async function eventually(check, timeout = 5000) {
  const end = Date.now() + timeout;
  while (Date.now() < end) {
    if (await check()) return;
    await delay(40);
  }
  throw new Error('timeout');
}

async function probe(dsh, ownline, readOnly) {
  const require = createRequire(dsh);
  const load = name => import(pathToFileURL(require.resolve('@deepseek-ai/' + name)));
  const { Context } = await load('cordis');
  const { ToolRuntime } = await load('dsh-tools');
  const { SystemPrompt } = await load('dsh-system-prompt');
  const mcp = await load('dsh-mcp-client');
  const ctx = new Context();
  let seq = 0;
  const invoke = (name, args, signal = AbortSignal.timeout(6000)) =>
    ctx.tools.execute({ name, callId: 'check-' + (++seq), arguments: args, signal });
  const mount = options => ctx.plugin(mcp, mcp.Config({
    serverName: 'ownline', transport: 'stdio', command: ownline,
    cwd: process.cwd(), failOnStartupError: true, toolCallTimeoutMs: 5000,
    reconnect: { enabled: false }, ...options,
  }));
  try {
    await ctx.plugin(SystemPrompt, { includeRuntimeContext: false });
    await ctx.plugin(ToolRuntime, { mode: 'native' });
    for (const mode of ['mock', 'live']) {
      stage = 'discover-' + mode;
      const mounted = await mount({ args: mode === 'mock' ? ['mcp', '--mock'] : ['mcp', ...(readOnly ? ['--read-only'] : [])] });
      const names = ctx.tools.schemas().map(t => t.name).sort();
      const wanted = [...Object.keys(calls), ...(mode === 'mock' || readOnly ? [] : liveOnly)];
      assert.deepEqual(names, wanted.map(name => prefix + name).sort());
      for (const [name, args] of Object.entries(calls)) {
        stage = mode + '-' + name;
        const result = await invoke(prefix + name, args);
        assert.ok(!result.isError);
        const data = result.value.structuredContent;
        assert.deepEqual(JSON.parse(result.value.content[0].text), data);
        checkResult(data, mode, name);
      }
      if (mode === 'mock') {
        await mounted.dispose();
        assert.equal(ctx.tools.schemas().length, 0);
        continue;
      }
      stage = 'invalid-args';
      assert.ok((await invoke(prefix + 'logs', {limit: 51})).isError);
      assert.ok(!(await invoke(prefix + 'doctor', {})).isError);
      // A separate namespace exercises the DSH connection supervisor against a
      // disposable mock. The live namespace stays mounted as a control.
      stage = 'fault-setup';
      const marker = join(process.cwd(), 'fault');
      const fault = await mount({
        serverName: 'ownline_fault', command: process.execPath,
        args: [fixture('faults.mjs'), ownline, marker],
        toolCallTimeoutMs: 1000,
        reconnect: { enabled: true, initialDelayMs: 100, maxDelayMs: 800, maxAttempts: 4 },
      });
      const faultCall = (name, signal) => invoke('mcp__ownline_fault__' + name, calls[name], signal);
      assert.ok(!(await faultCall('doctor')).isError);
      const previous = readFileSync(marker + '.generation', 'utf8');
      stage = 'client-timeout';
      assert.ok((await faultCall('logs')).isError);
      assert.ok(existsSync(marker + '.logs'));
      stage = 'client-cancel';
      const abort = new AbortController();
      const pending = faultCall('status', abort.signal);
      await eventually(() => existsSync(marker + '.status'));
      abort.abort();
      assert.ok((await pending).isError);
      stage = 'disconnect';
      assert.ok((await faultCall('plan_intent')).isError);
      assert.ok(existsSync(marker + '.dropped'));
      assert.ok(!(await invoke(prefix + 'doctor', {})).isError);
      stage = 'reconnect';
      await eventually(async () => !(await faultCall('doctor')).isError, 10000);
      assert.notEqual(readFileSync(marker + '.generation', 'utf8'), previous);
      await fault.dispose();
      await mounted.dispose();
      assert.equal(ctx.tools.schemas().length, 0);
    }
  } finally {
    await ctx.fiber.dispose();
  }
}

function runProfile(dsh, ownline, env, readOnly) {
  stage = 'headless-profile';
  const cwd = env.HOME;
  const source = join(root, 'config', 'agent-harness', 'deepseek.patch.yml');
  const bundle = resolve(ownline, '..', '..');
  const prepared = existsSync(join(bundle, 'deepseek.patch.yml'));
  const skillDir = join(prepared ? bundle : root, 'skills');
  const expected = readFileSync(source, 'utf8')
    .replace('"/absolute/path/to/ownline"', () => JSON.stringify(ownline))
    .replace('"/absolute/path/to/skills"', () => JSON.stringify(skillDir));
  const expectedPatch = readOnly ? expected.replace('args: ["mcp"]', 'args: ["mcp", "--read-only"]') : expected;
  if (prepared) {
    // Only run a profile whose adapter is byte-for-byte the trusted template.
    assert.equal(readFileSync(join(bundle, 'deepseek.patch.yml'), 'utf8'), expectedPatch);
    assert.equal(readFileSync(join(skillDir, 'ownline-local/SKILL.md'), 'utf8'),
      readFileSync(join(root, 'skills/ownline-local/SKILL.md'), 'utf8'));
  }
  writeFileSync(join(cwd, 'ownline.yml'), expected);
  copyFileSync(fixture('provider.mjs'), join(cwd, 'provider.mjs'));
  // Disable all shipped inference and telemetry adapters. The profile is
  // bootstrapped below a new DSH_HOME under the same isolated temp root.
  const disabled = ['llm-deepseek', 'llm-deepseek-account', 'llm-pi-ai',
    'session-title-llm', 'session-telemetry-otel', 'web-search-deepseek',
    'web-deepseek-api', 'tool-web', 'tool-bash', 'tool-pwsh'];
  writeFileSync(join(cwd, 'offline.yml'), JSON.stringify([
    ...disabled.map(id => ({ id, disabled: true })),
    { id: 'agent-default-model', config: { provider: 'ownline-offline', model: 'fixture' } },
    { insert: [{ id: 'ownline-provider', name: './provider.mjs' }] },
  ]));
  const run = spawnSync(dsh, [
    '--profile', 'headless', '--patch', join(cwd, 'offline.yml'), '--patch', join(cwd, 'ownline.yml'),
    '--json', '用 OwnLine 检查本机和已有连接，先不改动。',
  ], { cwd, env, timeout: 40000, encoding: 'utf8', maxBuffer: 2 << 20 });
  assert.equal(run.status, 0);
  const events = run.stdout.trim().split('\n').map(line => JSON.parse(line));
  const invoked = events.filter(e => e.type === 'tool_call');
  assert.deepEqual(invoked.map(e => e.tool), ['skill', ...Object.keys(calls).map(k => prefix + k)]);
  const results = events.filter(e => e.type === 'tool_result');
  assert.equal(results.length, invoked.length);
  assert.equal(invoked[0].input.name, 'ownline-local');
  assert.ok(results[0].result.includes('MCP_MOCK') && results[0].result.includes('verify_device'));
  for (const [i, result] of results.entries()) {
    assert.equal(result.status, 'completed');
    assert.equal(result.callId, invoked[i].callId);
    if (i) checkResult(JSON.parse(result.result), 'live', invoked[i].tool.slice(prefix.length));
  }
  assert.equal(events.at(-1).type, 'final');
  assert.equal(events.at(-1).text, 'OFFLINE_OK');
}

function isolatedProbe(dsh, ownline, readOnly) {
  const dir = mkdtempSync(join(tmpdir(), 'ownline-dsh-'));
  try {
    const home = join(dir, 'dsh');
    mkdirSync(home, { mode: 0o700 });
    writeFileSync(join(dir, 'offline.cjs'), [
      "const denied = () => { throw Error('offline check'); };",
      "require('node:net').Socket.prototype.connect = denied;",
      "globalThis.fetch = denied;",
    ].join('\n'));
    const env = {
      HOME: dir, DSH_HOME: home, TMPDIR: dir, OWNLINE_TEST_DSH: dsh, OWNLINE_HEADLESS: '1',
      NODE_OPTIONS: '--require=' + JSON.stringify(join(dir, 'offline.cjs')),
      DSH_TELEMETRY_MODE: 'OFF', PATH: [dirname(process.execPath), '/usr/bin', '/bin'].join(delimiter),
    };
    stage = 'components';
    const workerArgs = [self, '--worker', dsh, ownline];
    if (readOnly) workerArgs.push('--read-only');
    const child = spawnSync(process.execPath, workerArgs, {
      cwd: dir, timeout: 35000, encoding: 'utf8', env,
    });
    if (child.status !== 0) {
      const match = child.stderr?.match(/^FAIL offline DSH check: ([a-z-]+)$/m);
      if (match) stage = match[1];
      throw new Error('component check failed');
    }
    console.log(`PASS DSH components: 4 mock tools, ${readOnly ? 4 : 10} live tools, 4 live reads, invalid argument, timeout, cancel, reconnect, clean unmount`);
    runProfile(dsh, ownline, env, readOnly);
    console.log('PASS DSH headless: Skill + 4 live reads, scripted offline provider, no model requests');
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

try {
  const readOnly = process.argv.includes('--read-only');
  const args = process.argv.slice(2).filter(arg => arg !== '--read-only');
  if (args.length === 3 && args[0] === '--worker') {
    await probe(args[1], args[2], readOnly);
  } else if (args.length === 2) {
    isolatedProbe(realpathSync(args[0]), realpathSync(args[1]), readOnly);
  } else {
    console.error('Usage: node scripts/check_ownline_dsh.mjs /path/to/dsh /path/to/ownline [--read-only]');
    process.exitCode = 2;
  }
} catch {
  // Never forward vendor logs, profile output, tool arguments or private paths.
  console.error('FAIL offline DSH check: ' + stage);
  process.exitCode = 1;
}
