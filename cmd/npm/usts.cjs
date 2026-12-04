#!/usr/bin/env node
'use strict';

// npm only supplies a launcher. All command, network and session behavior lives
// in Go; no install-time downloads, fallback JS implementation, or shell eval.
const { createHash } = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');
const { spawn } = require('node:child_process');
const { constants } = require('node:os');

const TARGETS = new Set(['linux-x64', 'linux-arm64', 'darwin-x64', 'darwin-arm64', 'win32-x64', 'win32-arm64']);

function resolveBinary(root, platform = process.platform, arch = process.arch) {
  const target = `${platform}-${arch}`;
  if (!TARGETS.has(target)) {
    throw new Error(`不支持的平台 ${target}；请使用 Go 从源码构建 usts。`);
  }
  const base = path.join(root, 'bin', 'native');
  const manifest = JSON.parse(fs.readFileSync(path.join(base, 'manifest.json'), 'utf8'));
  const pkg = JSON.parse(fs.readFileSync(path.join(root, 'package.json'), 'utf8'));
  const expected = `${target}/usts${platform === 'win32' ? '.exe' : ''}`;
  const entry = manifest.binaries?.[target];
  if (manifest.schemaVersion !== 1 || manifest.version !== pkg.version || entry?.file !== expected || !/^[a-f0-9]{64}$/.test(entry.sha256)) {
    throw new Error('Go 制品清单无效或版本不匹配，请重新安装完整发布包。');
  }
  const binary = path.join(base, expected);
  const digest = createHash('sha256').update(fs.readFileSync(binary)).digest('hex');
  if (digest !== entry.sha256) {
    throw new Error('Go 二进制 SHA256 校验失败，请重新安装；不会执行已损坏的文件。');
  }
  return binary;
}

function main() {
  let binary;
  try {
    binary = resolveBinary(path.resolve(__dirname, '..', '..'));
  } catch (error) {
    console.error(`usts: ${error.message}\n源码开发请先运行 npm run build；安装包用户请重新安装。`);
    process.exitCode = 1;
    return;
  }
  const child = spawn(binary, process.argv.slice(2), { stdio: 'inherit', shell: false });
  const handlers = new Map();
  for (const signal of ['SIGINT', 'SIGTERM']) {
    const handler = () => { child.kill(signal); };
    handlers.set(signal, handler);
    process.on(signal, handler);
  }
  const cleanup = () => {
    for (const [signal, handler] of handlers) process.removeListener(signal, handler);
  };
  child.once('error', (error) => {
    cleanup();
    console.error(`usts: 无法启动 Go 二进制（${error.code || 'UNKNOWN'}），请检查平台和执行权限。`);
    process.exitCode = 1;
  });
  child.once('exit', (code, signal) => {
    cleanup();
    process.exitCode = code ?? (128 + (constants.signals[signal] || 1));
  });
}

module.exports = { resolveBinary, TARGETS };
if (require.main === module) main();
