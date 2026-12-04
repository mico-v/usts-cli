#!/usr/bin/env node
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { spawnSync } from 'node:child_process';
import { createRequire } from 'node:module';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const pkg = JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8'));
const allTargets = [
  ['linux', 'x64', 'linux', 'amd64'], ['linux', 'arm64', 'linux', 'arm64'],
  ['darwin', 'x64', 'darwin', 'amd64'], ['darwin', 'arm64', 'darwin', 'arm64'],
  ['win32', 'x64', 'windows', 'amd64'], ['win32', 'arm64', 'windows', 'arm64'],
];
const args = new Set(process.argv.slice(2));
if ([...args].some(arg => !['--all', '--if-available'].includes(arg))) throw new Error('未知构建参数');
const all = args.has('--all');
const output = path.join(root, 'bin', 'native');
// Published npm packages already contain their binaries. Go is only required
// to build from a source checkout, never for installing the published archive.
if (args.has('--if-available')) {
  try {
    createRequire(import.meta.url)('../cmd/npm/usts.cjs').resolveBinary(root);
    process.exit(0);
  } catch { /* Missing, stale or corrupt artifacts must be rebuilt. */ }
}
const go = spawnSync('go', ['version'], { encoding: 'utf8', windowsHide: true });
if (go.error || go.status !== 0) {
  if (args.has('--if-available')) {
    console.log('prepare: 未安装 Go，跳过源码构建；使用前请安装 Go 并运行 npm run build。');
    process.exit(0);
  }
  throw new Error('需要 go.mod 指定的 Go 工具链；发布包安装不需要 Go。');
}
const targets = all ? allTargets : allTargets.filter(([p, a]) => p === process.platform && a === process.arch);
if (!targets.length) throw new Error(`不支持的平台 ${process.platform}-${process.arch}，请直接 go build。`);
const stage = fs.mkdtempSync(path.join(os.tmpdir(), 'usts-native-build-'));
try {
  const binaries = {};
  for (const [platform, arch, goos, goarch] of targets) {
    const target = `${platform}-${arch}`;
    const file = `${target}/usts${platform === 'win32' ? '.exe' : ''}`;
    const binary = path.join(stage, file);
    fs.mkdirSync(path.dirname(binary), { recursive: true });
    console.log(`build Go ${target} (${pkg.version})`);
    const result = spawnSync('go', ['build', '-trimpath', '-buildvcs=false', '-ldflags', `-s -w -X main.version=${pkg.version}`, '-o', binary, './cmd/usts'], {
      cwd: root, env: { ...process.env, GOOS: goos, GOARCH: goarch, CGO_ENABLED: '0' }, stdio: 'inherit', windowsHide: true,
    });
    if (result.error || result.status !== 0) throw new Error(`Go 构建失败: ${target}`);
    binaries[target] = { file, sha256: createHash('sha256').update(fs.readFileSync(binary)).digest('hex') };
  }
  fs.mkdirSync(output, { recursive: true });
  // Compile every requested target before replacing the manifest, so a failed
  // cross-build cannot accidentally produce a publishable partial manifest.
  for (const { file } of Object.values(binaries)) {
    const target = path.join(output, file);
    fs.mkdirSync(path.dirname(target), { recursive: true });
    const temporary = `${target}.${process.pid}.tmp`;
    try {
      fs.copyFileSync(path.join(stage, file), temporary);
      fs.chmodSync(temporary, 0o755);
      fs.renameSync(temporary, target);
    } finally { fs.rmSync(temporary, { force: true }); }
  }
  const manifest = path.join(output, `.manifest-${process.pid}.tmp`);
  try {
    fs.writeFileSync(manifest, JSON.stringify({ schemaVersion: 1, version: pkg.version, binaries }, null, 2) + '\n');
    fs.renameSync(manifest, path.join(output, 'manifest.json'));
  } finally { fs.rmSync(manifest, { force: true }); }
} finally {
  // Only remove this invocation's generated temporary directory.
  fs.rmSync(stage, { recursive: true, force: true });
}
