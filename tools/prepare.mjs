#!/usr/bin/env node
// Source/git installs may compile with Go; registry archives already contain
// all supported binaries and never need a compiler or network install hook.
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
const result = spawnSync(process.execPath, [fileURLToPath(new URL('./build-go.mjs', import.meta.url)), '--if-available'], { stdio: 'inherit' });
process.exit(result.status ?? 1);
