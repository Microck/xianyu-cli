#!/usr/bin/env node
'use strict';

// The binary ships in a per-platform package, so this wrapper only has to find
// it and hand over the process. Nothing is downloaded at install time, which is
// what lets a plain `npm i -g` work on npm 12 and with ignore-scripts=true.

const { spawn } = require('node:child_process');
const path = require('node:path');

const targets = new Map([
  ['linux-x64', 'linux-x64'],
  ['linux-arm64', 'linux-arm64'],
  ['darwin-x64', 'darwin-x64'],
  ['darwin-arm64', 'darwin-arm64'],
  ['win32-x64', 'win32-x64'],
  ['win32-arm64', 'win32-arm64'],
]);

const target = `${process.platform}-${process.arch}`;
const binary = process.platform === 'win32' ? 'xianyu.exe' : 'xianyu';
// npm puts the platform package next to this one when `os` and `cpu` match.
const packageName = `@microck/xianyu-cli-${targets.get(target) || target}`;

function missing(reason) {
  console.error(`xianyu: ${reason}`);
  console.error(`xianyu: no binary for ${process.platform}/${process.arch}.`);
  console.error(`xianyu: this install expects ${packageName}@${require('./package.json').version}.`);
  console.error('xianyu: optional dependencies were probably skipped (--omit=optional or --no-optional).');
  console.error('xianyu: reinstall without those flags: npm i -g @microck/xianyu-cli');
  process.exit(1);
}

if (!targets.has(target)) {
  missing(`unsupported platform ${process.platform}/${process.arch}.`);
}

let executable;
try {
  executable = require.resolve(`${packageName}/${binary}`);
} catch (error) {
  if (error.code !== 'MODULE_NOT_FOUND') throw error;
  missing(`the package is not installed.`);
}

const child = spawn(executable, process.argv.slice(2), { stdio: 'inherit' });
const handlers = new Map();
for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
  const handler = () => child.kill(signal);
  handlers.set(signal, handler);
  process.on(signal, handler);
}

child.once('error', error => {
  console.error(`xianyu: could not start ${executable}: ${error.message}`);
  process.exitCode = 1;
});
child.once('close', (code, signal) => {
  for (const [name, handler] of handlers) process.removeListener(name, handler);
  if (signal) {
    process.kill(process.pid, signal);
  } else {
    process.exitCode = process.exitCode || code || 0;
  }
});
