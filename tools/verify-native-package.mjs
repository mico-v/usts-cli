#!/usr/bin/env node
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { spawnSync } from 'node:child_process';
import { createRequire } from 'node:module';
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const require = createRequire(import.meta.url);
const { TARGETS } = require('../cmd/npm/usts.cjs');
const pkg = JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8'));
const manifest = JSON.parse(fs.readFileSync(path.join(root, 'bin/native/manifest.json'), 'utf8'));
if (manifest.schemaVersion !== 1 || manifest.version !== pkg.version || Object.keys(manifest.binaries).length !== TARGETS.size) throw new Error('制品清单不完整或版本无效');
const expected = new Set(['package.json', 'README.md', 'LICENSE', 'cmd/npm/usts.cjs', 'bin/native/manifest.json']);
for (const target of TARGETS) {
  const file = `${target}/usts${target.startsWith('win32-') ? '.exe' : ''}`;
  const entry = manifest.binaries[target];
  if (entry?.file !== file) throw new Error(`缺少 ${target}`);
  const hash = createHash('sha256').update(fs.readFileSync(path.join(root, 'bin/native', file))).digest('hex');
  if (hash !== entry.sha256) throw new Error(`${target} 校验失败`);
  expected.add(`bin/native/${file}`);
}
const packed = spawnSync('npm', ['pack', '--dry-run', '--ignore-scripts', '--json'], { cwd: root, encoding: 'utf8', shell: process.platform === 'win32' });
if (packed.error || packed.status !== 0) throw new Error('无法检查 npm 打包清单');
// npm 10/11 return an array; newer npm may return a map keyed by package name.
const report = JSON.parse(packed.stdout);
const entries = Array.isArray(report) ? report : Object.values(report);
if (entries.length !== 1 || !Array.isArray(entries[0]?.files)) throw new Error('无法识别 npm pack 报告');
const files = entries[0].files;
for (const { path: file } of files) {
  if (!expected.delete(file)) throw new Error(`拒绝发布非预期文件: ${file}`);
}
if (expected.size) throw new Error(`发布包缺少: ${[...expected].join(', ')}`);
console.log('native package verified: 6 platforms, SHA256, no legacy JS or source/private files');
