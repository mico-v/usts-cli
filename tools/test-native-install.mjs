#!/usr/bin/env node
// Exercise the actual npm archive offline, without Go, install hooks or runtime
// dependencies. Run via npm run test:install so npm_execpath is unambiguous.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { spawnSync } from 'node:child_process';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const pkg = JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8'));
const npm = process.env.npm_execpath;
if (!npm || !fs.existsSync(npm)) throw new Error('请通过 npm run test:install 执行');
const stage = fs.mkdtempSync(path.join(os.tmpdir(), 'usts-install-smoke-'));
function run(args, options) {
  const r = spawnSync(process.execPath, args, { encoding: 'utf8', timeout: 120000, ...options });
  assert.equal(r.status, 0, `${r.error || ''}\n${r.stderr}`);
  return r.stdout;
}
try {
  const report = JSON.parse(run([npm, 'pack', '--ignore-scripts', '--json', '--pack-destination', stage], { cwd: root }));
  const entries = Array.isArray(report) ? report : Object.values(report);
  assert.equal(entries.length, 1);
  const archive = path.join(stage, entries[0].filename);
  const env = { ...process.env, NO_COLOR: '1', USTS_CONFIG_DIR: path.join(stage, 'config'), USTS_STATE_DIR: path.join(stage, 'state') };
  for (const key of Object.keys(env)) if (key.startsWith('USTS_') && !['USTS_CONFIG_DIR', 'USTS_STATE_DIR'].includes(key)) delete env[key];
  const bin = path.join(stage, 'path-without-go');
  fs.mkdirSync(bin);
  const node = path.join(bin, process.platform === 'win32' ? 'node.exe' : 'node');
  if (process.platform === 'win32') fs.copyFileSync(process.execPath, node);
  else fs.symlinkSync(process.execPath, node);
  env.PATH = bin;
  const prefix = path.join(stage, 'installed');
  run([npm, 'install', '--offline', '--ignore-scripts', '--omit=dev', '--no-audit', '--no-fund', '--prefix', prefix, archive], { cwd: stage, env });
  const installed = path.join(prefix, 'node_modules', pkg.name);
  const launcher = path.join(installed, 'cmd/npm/usts.cjs');
  assert.equal(run([launcher, '--version'], { cwd: stage, env }).trim(), pkg.version);
  assert.match(run([launcher, '--help'], { cwd: stage, env }), /enroll/);
  assert.equal(fs.existsSync(path.join(installed, 'dist')), false);
  assert.equal(fs.existsSync(path.join(installed, 'src')), false);
  const deps = fs.readdirSync(path.join(prefix, 'node_modules')).filter(name => !name.startsWith('.'));
  assert.deepEqual(deps, [pkg.name]);
  console.log('archive install passed: offline, no Go, no hooks, no runtime dependencies, Go version/help');
} finally {
  fs.rmSync(stage, { recursive: true, force: true });
}
