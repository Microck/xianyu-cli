#!/usr/bin/env node
// Keeps the reference pages truthful to the binary.
//
//   make build && node docs-site/scripts/gen-reference.mjs          # regenerate
//   make build && node docs-site/scripts/gen-reference.mjs --check  # CI: fail on drift
//
// The script writes docs-site/lib/reference.json: for every command the site
// documents, its usage line and its own flags, read from `<binary> --help`.
// The MDX pages are written by hand and import that file, so the prose stays
// human while the flag table cannot drift from the code.
import { execFileSync } from 'node:child_process';
import { readFileSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';

const root = join(dirname(new URL(import.meta.url).pathname), '..', '..');
const bin = join(root, 'bin', 'xianyu');
const out = join(root, 'docs-site', 'lib', 'reference.json');
const check = process.argv.includes('--check');

/** One entry per documented command path, keyed for the MDX pages to import. */
const commands = [
  ['search', ['search']],
  ['item', ['item']],
  ['user show', ['user', 'show']],
  ['user items', ['user', 'items']],
  ['me show', ['me', 'show']],
  ['me listings', ['me', 'listings']],
  ['me favorites', ['me', 'favorites']],
  ['auth login', ['auth', 'login']],
  ['auth status', ['auth', 'status']],
  ['auth refresh', ['auth', 'refresh']],
  ['auth logout', ['auth', 'logout']],
  ['auth service', ['auth', 'service']],
  ['auth service enable', ['auth', 'service', 'enable']],
  ['auth service disable', ['auth', 'service', 'disable']],
  ['auth service status', ['auth', 'service', 'status']],
  ['auth service run', ['auth', 'service', 'run']],
  ['auth service stop', ['auth', 'service', 'stop']],
  ['profile list', ['profile', 'list']],
  ['profile use', ['profile', 'use']],
  ['profile remove', ['profile', 'remove']],
  ['config list', ['config', 'list']],
  ['config get', ['config', 'get']],
  ['config set', ['config', 'set']],
  ['config path', ['config', 'path']],
  ['doctor', ['doctor']],
  ['cooldown', ['cooldown']],
  ['cooldown clear', ['cooldown', 'clear']],
  ['mcp', ['mcp']],
  ['mcp install', ['mcp', 'install']],
  ['agent', ['agent']],
  ['completion', ['completion']],
];

/**
 * Splits one help text into its usage synopsis and its flag rows.
 *
 * Cobra prints flags as `  -s, --long TYPE   description`, with a continuation
 * line when the description wraps. Only the command's own flags are read; the
 * global block after "Global Flags:" belongs to every command and is documented
 * once, on the global-flags page.
 */
function parse(text, path) {
  const lines = text.split('\n');
  const usageAt = lines.findIndex((line) => line.startsWith('Usage:'));

  const usage = lines
    .slice(usageAt + 1, usageAt + 6)
    .map((line) => line.trim())
    .find((line) => line !== '') ?? '';

  const flags = [];
  let inFlags = false;
  for (const line of lines) {
    if (line.trimEnd() === 'Flags:') {
      inFlags = true;
      continue;
    }
    if (line.startsWith('Global Flags:')) break;
    if (!inFlags) continue;

    const match = /^ {2,6}(-\w, )?(--[\w-]+)( [A-Za-z][\w\[\]]*)?\s{2,}(.*)$/.exec(line);
    if (match) {
      flags.push({
        flag: match[2],
        short: match[1] ? match[1].slice(0, 2) : '',
        // Cobra wraps the placeholder in backticks or plain angle brackets; keep
        // the bare word so the table can render it as inline code.
        type: match[3] ? match[3].trim().replace(/[`<>]/g, '') : '',
        description: match[4].trim(),
      });
      continue;
    }
    // A wrapped description continues the flag above it.
    if (flags.length && line.trim() !== '') {
      flags[flags.length - 1].description += ' ' + line.trim();
    }
  }

  return {
    path: path.join(' '),
    usage,
    flags: flags
      .filter((flag) => flag.flag !== '--help')
      .map((flag) => {
        const match = /^(.*?)\s*\(default (.+)\)$/.exec(flag.description);
        return match
          ? { ...flag, description: match[1], default: match[2] }
          : { ...flag, default: '' };
      }),
  };
}

const reference = Object.fromEntries(
  commands.map(([key, path]) => [key, parse(execFileSync(bin, [...path, '--help'], { encoding: 'utf8' }), path)]),
);

const next = JSON.stringify(reference, null, 2) + '\n';

if (check) {
  const current = readFileSync(out, 'utf8');
  if (current !== next) {
    console.error('docs-site/lib/reference.json is stale. Run: make build && node docs-site/scripts/gen-reference.mjs');
    process.exit(1);
  }
  console.log('reference.json matches the binary');
} else {
  writeFileSync(out, next);
  console.log(`wrote lib/reference.json (${Object.keys(reference).length} commands)`);
}
