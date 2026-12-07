#!/usr/bin/env node
// Copies the files the site serves verbatim but does not own: the installer and
// the brand assets. Both live in the repository, so a copy here can never go
// stale against the source of truth the README uses.
//
//   node scripts/sync-assets.mjs
import { copyFileSync, mkdirSync, readdirSync } from 'node:fs';
import { dirname } from 'node:path';

const copies = [
  ['../scripts/install.sh', 'public/install.sh'],
  ['../.github/assets/xianyu-cli-logo-light.svg', 'public/xianyu-cli-logo-light.svg'],
  ['../.github/assets/xianyu-cli-logo-dark.svg', 'public/xianyu-cli-logo-dark.svg'],
  ['../.github/assets/xianyu-cli-icon.svg', 'public/xianyu-cli-icon.svg'],
];

// The demo clips are recorded into images/demos/ and referenced from the
// examples page as /demos/<name>.gif.
mkdirSync('public/demos', { recursive: true });
for (const gif of readdirSync('../images/demos')) {
  copies.push([`../images/demos/${gif}`, `public/demos/${gif}`]);
}

for (const [from, to] of copies) {
  mkdirSync(dirname(to), { recursive: true });
  copyFileSync(from, to);
}

console.log(`copied ${copies.length} assets from the repository`);
