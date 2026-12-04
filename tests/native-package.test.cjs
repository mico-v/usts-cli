'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const http = require('node:http');
const { once } = require('node:events');
const { createHash } = require('node:crypto');
const { spawn, spawnSync } = require('node:child_process');
const { resolveBinary, TARGETS } = require('../cmd/npm/usts.cjs');
const ROOT = path.resolve(__dirname, '..');
const ENTRY = path.join(ROOT, 'cmd/npm/usts.cjs');
const VERSION = require('../package.json').version;

function isolated(t) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'usts-native-test-'));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const env = { ...process.env, NO_COLOR: '1' };
  for (const key of Object.keys(env)) if (key.startsWith('USTS_')) delete env[key];
  Object.assign(env, { USTS_CONFIG_DIR: path.join(root, 'config'), USTS_STATE_DIR: path.join(root, 'state') });
  return { root, env };
}

test('native launcher executes Go version and help without any session', t => {
  const { root, env } = isolated(t);
  const binary = resolveBinary(ROOT);
  assert.ok(fs.statSync(binary).isFile());
  const version = spawnSync(process.execPath, [ENTRY, '--version'], { cwd: root, env, encoding: 'utf8' });
  assert.equal(version.status, 0, version.stderr);
  assert.equal(version.stdout.trim(), VERSION);
  const help = spawnSync(process.execPath, [ENTRY, '--help'], { cwd: root, env, encoding: 'utf8' });
  assert.equal(help.status, 0, help.stderr);
  assert.match(help.stdout, /scores/);
  assert.match(help.stdout, /lookup/); // Go-only command, not a JS fallback.
});

test('native launcher preserves Go JSON output and exit status', t => {
  const { root, env } = isolated(t);
  const missing = spawnSync(process.execPath, [ENTRY, 'scores', '--json'], { cwd: root, env, encoding: 'utf8' });
  assert.equal(missing.status, 3, missing.stderr);
  assert.equal(missing.stdout, '');
  assert.equal(JSON.parse(missing.stderr).error.code, 'AUTHENTICATION_REQUIRED');
  const invalid = spawnSync(process.execPath, [ENTRY, 'not-a-command', '--json'], { cwd: root, env, encoding: 'utf8' });
  assert.equal(invalid.status, 2);
  assert.equal(JSON.parse(invalid.stderr).error.code, 'CONFIGURATION_ERROR');
});

test('launcher does not invoke a shell for arguments', t => {
  const { root, env } = isolated(t);
  const marker = path.join(root, 'must-not-exist');
  const result = spawnSync(process.execPath, [ENTRY, `; touch ${marker}`, '--json'], { cwd: root, env, encoding: 'utf8' });
  assert.equal(result.status, 2);
  assert.equal(fs.existsSync(marker), false);
});

test('manifest enforces platform, version, exact path and checksum', t => {
  const { root } = isolated(t);
  const base = path.join(root, 'bin/native');
  fs.mkdirSync(path.join(base, 'linux-x64'), { recursive: true });
  fs.writeFileSync(path.join(root, 'package.json'), JSON.stringify({ version: VERSION }));
  const data = Buffer.from('never executed');
  fs.writeFileSync(path.join(base, 'linux-x64/usts'), data);
  const manifest = { schemaVersion: 1, version: VERSION, binaries: { 'linux-x64': {
    file: 'linux-x64/usts', sha256: createHash('sha256').update(data).digest('hex'),
  } } };
  const save = () => fs.writeFileSync(path.join(base, 'manifest.json'), JSON.stringify(manifest));
  save();
  assert.equal(resolveBinary(root, 'linux', 'x64'), path.join(base, 'linux-x64/usts'));
  assert.throws(() => resolveBinary(root, 'unknown', 'x64'), /不支持的平台/);
  manifest.version = 'different'; save();
  assert.throws(() => resolveBinary(root, 'linux', 'x64'), /版本不匹配/);
  manifest.version = VERSION;
  manifest.binaries['linux-x64'].file = '../../untrusted'; save();
  assert.throws(() => resolveBinary(root, 'linux', 'x64'), /清单无效/);
  manifest.binaries['linux-x64'].file = 'linux-x64/usts'; save();
  fs.appendFileSync(path.join(base, 'linux-x64/usts'), 'tampered');
  assert.throws(() => resolveBinary(root, 'linux', 'x64'), /SHA256/);
  assert.equal(TARGETS.size, 6);
});

test('launcher forwards SIGTERM to the Go process', { skip: process.platform === 'win32', timeout: 10000 }, async t => {
  const { root, env } = isolated(t);
  const server = http.createServer(() => {});
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.closeAllConnections(); server.close(); });
  const origin = `http://127.0.0.1:${server.address().port}`;
  fs.mkdirSync(env.USTS_STATE_DIR, { recursive: true });
  fs.writeFileSync(path.join(env.USTS_STATE_DIR, 'session.json'), JSON.stringify({
    schemaVersion: 1, origin, username: 'fixture-user', loginTime: new Date().toISOString(),
    cookies: [{ name: 'session', value: 'fixture', domain: '127.0.0.1', path: '/', hostOnly: true, secure: false }],
  }), { mode: 0o600 });
  Object.assign(env, { USTS_BASE_URL: `${origin}/jwglxt`, USTS_ALLOW_CUSTOM_HOST: '1', USTS_ALLOW_INSECURE_HTTP: '1' });
  const request = once(server, 'request');
  const child = spawn(process.execPath, [ENTRY, 'scores', '--json'], { cwd: root, env, stdio: 'ignore' });
  t.after(() => { if (child.exitCode === null) child.kill('SIGKILL'); });
  const exited = once(child, 'exit');
  await request;
  child.kill('SIGTERM');
  const [code] = await exited;
  assert.equal(code, 143);
});

test('Go enrollment arguments require explicit target and consent before session access', t => {
  const { root, env } = isolated(t);
  const target = ['-y', '2026', '-t', '3', '--block-id', 'block', '--course-id', 'course', '--class-id', 'class'];
  for (const args of [[], [...target, '--confirm', '--check'], [...target, '--wait', '3s'], [...target, '--interval', '1s']]) {
    const result = spawnSync(process.execPath, [ENTRY, 'enroll', ...args, '--json'], { cwd: root, env, encoding: 'utf8' });
    assert.equal(result.status, 2, result.stderr);
    assert.equal(result.stdout, '');
    assert.equal(JSON.parse(result.stderr).error.code, 'CONFIGURATION_ERROR');
  }
  const help = spawnSync(process.execPath, [ENTRY, 'enroll', '--help'], { cwd: root, env, encoding: 'utf8' });
  assert.equal(help.status, 0, help.stderr);
  assert.match(help.stdout, /--confirm/);
  assert.match(help.stdout, /--check/);
  const badConfig = spawnSync(process.execPath, [ENTRY, 'selection', '--json'], { cwd: root, env: { ...env, USTS_HTTP_CONCURRENCY: '0' }, encoding: 'utf8' });
  assert.equal(badConfig.status, 2, badConfig.stderr);
  assert.equal(JSON.parse(badConfig.stderr).error.code, 'CONFIGURATION_ERROR');
});

test('Go selection and check use only read endpoints and preserve JSON states', { timeout: 15000 }, async t => {
  const { root, env } = isolated(t);
  const requests = [];
  const server = http.createServer((req, res) => {
    requests.push(req.url);
    if (req.url.includes('cxZzxkYzbIndex')) {
      res.setHeader('Content-Type', 'text/html');
      res.end('<input type="hidden" id="iskxk" value="0">');
    } else if (req.url.includes('cxZzxkYzbChoosedDisplay')) {
      res.setHeader('Content-Type', 'application/json');
      res.end('[]');
    } else {
      res.statusCode = 500;
      res.end('unexpected endpoint');
    }
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.closeAllConnections(); server.close(); });
  const origin = `http://127.0.0.1:${server.address().port}`;
  Object.assign(env, { USTS_BASE_URL: `${origin}/jwglxt`, USTS_ALLOW_CUSTOM_HOST: '1', USTS_ALLOW_INSECURE_HTTP: '1' });
  fs.mkdirSync(env.USTS_STATE_DIR, { recursive: true, mode: 0o700 });
  fs.writeFileSync(path.join(env.USTS_STATE_DIR, 'session.json'), JSON.stringify({
    schemaVersion: 1, origin, username: 'fixture-user', loginTime: new Date().toISOString(),
    cookies: [{ name: 'session', value: 'fixture', domain: '127.0.0.1', path: '/', hostOnly: true, secure: false }],
  }), { mode: 0o600 });
  async function invoke(args) {
    const child = spawn(process.execPath, [ENTRY, ...args, '--json'], { cwd: root, env, stdio: ['ignore', 'pipe', 'pipe'] });
    let stdout = '', stderr = '';
    child.stdout.on('data', chunk => { stdout += chunk; });
    child.stderr.on('data', chunk => { stderr += chunk; });
    const [code] = await once(child, 'close');
    return { code, stdout, stderr };
  }
  const selection = await invoke(['selection']);
  assert.equal(selection.code, 0, selection.stderr);
  assert.equal(JSON.parse(selection.stdout).data.open, false);
  const target = ['enroll', '-y', '2026', '-t', '3', '--block-id', 'block', '--course-id', 'course', '--class-id', 'class'];
  const preflight = await invoke(target);
  assert.equal(preflight.code, 7, preflight.stderr);
  assert.equal(JSON.parse(preflight.stderr).error.code, 'SELECTION_UNAVAILABLE');
  for (let i = 0; i < 2; i++) {
    const check = await invoke([...target, '--check']);
    assert.equal(check.code, 0, check.stderr);
    assert.equal(JSON.parse(check.stdout).data.state, 'not-selected');
  }
  assert.equal(requests.length, 4);
  assert.equal(requests.some(url => url.includes('xkBc') || url.includes('tuik')), false);
  assert.equal(fs.readdirSync(path.join(env.USTS_STATE_DIR, 'enrollment')).some(file => file.endsWith('.json')), false);
});
