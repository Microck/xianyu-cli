#!/usr/bin/env node
// Fails on a broken internal link, a route that did not export, or an asset the
// pages reference but the build did not copy. Runs against `out/`, so build
// first:
//
//   npm run build && npm run test:links
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs';
import { join, posix } from 'node:path';

const out = 'out';

if (!existsSync(out)) {
  console.error('out/ is missing. Run `npm run build` first.');
  process.exit(1);
}

/** Every HTML file the export produced, as its public route. */
function htmlFiles(dir, routes = []) {
  for (const entry of readdirSync(dir)) {
    const full = join(dir, entry);
    if (statSync(full).isDirectory()) {
      htmlFiles(full, routes);
    } else if (entry === 'index.html') {
      const route = '/' + dir.slice(out.length + 1).replace(/\\/g, '/');
      routes.push({ route: route === '/' ? '/' : route.replace(/\/$/, ''), file: full });
    }
  }
  return routes;
}

const routes = htmlFiles(out);
const routeSet = new Set(routes.map((r) => r.route));
const missing = [];

for (const { route, file } of routes) {
  const html = readFileSync(file, 'utf8');
  for (const match of html.matchAll(/href="([^"#?]+)(?:[#?][^"]*)?"/g)) {
    const href = match[1];

    // Off-site links are not this check's business.
    if (/^(?:[a-z]+:|\/\/)/i.test(href)) continue;

    if (href.startsWith('/')) {
      const target = href.replace(/\/$/, '') || '/';
      if (routeSet.has(target)) continue;
      // A file the export copied verbatim (install.sh, logos, the search index).
      const asset = join(out, href.replace(/^\//, ''));
      if (existsSync(asset)) continue;
      if (existsSync(join(asset, 'index.html'))) continue;
      missing.push(`${route} -> ${href}`);
      continue;
    }

    // A relative link resolves against the page's own directory.
    const resolved = posix.normalize(posix.join(route === '/' ? '/' : route, href)).replace(/\/$/, '');
    if (routeSet.has(resolved) || existsSync(join(out, resolved.replace(/^\//, '')))) continue;
    missing.push(`${route} -> ${href}`);
  }
}

const required = [
  'install.sh',
  'llms.txt',
  'api/search',
  'xianyu-cli-logo-light.svg',
  'xianyu-cli-logo-dark.svg',
  'icon.png',
  'favicon.ico',
  'demos/search.gif',
  'demos/filters.gif',
  'demos/item.gif',
  'demos/agent.gif',
];

for (const file of required) {
  if (!existsSync(join(out, file))) missing.push(`out/${file} is missing`);
}

// The install script the site hands out must be the repository's own file.
const repoScript = readFileSync('../scripts/install.sh', 'utf8');
const servedScript = readFileSync(join(out, 'install.sh'), 'utf8');
if (repoScript !== servedScript) missing.push('out/install.sh differs from scripts/install.sh');

if (missing.length) {
  console.error(`FAIL: ${missing.length} broken reference(s)`);
  for (const line of missing) console.error('  ' + line);
  process.exit(1);
}

console.log(`OK: ${routes.length} pages, every internal link and required asset resolves`);
