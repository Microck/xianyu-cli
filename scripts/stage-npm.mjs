#!/usr/bin/env node
// Stages the npm packages for a release: one per platform, each holding only
// the goreleaser binary, plus the main package that resolves them at runtime.
// Publishing these tarballs is the whole install path. No package runs an
// install script, so a plain `npm i -g` works on npm 12 and with
// ignore-scripts=true.
//
// Usage: node scripts/stage-npm.mjs --version 0.1.1 [--dist dist] [--out npm-dist]
// The goreleaser binaries are read from dist/<xianyu_os_arch>*/xianyu[.exe].
// A dry run against the release archives unpacks them into that layout first.

import { copyFile, mkdir, readdir, readFile, writeFile } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

const PLATFORMS = [
  { npm: 'linux-x64', goos: 'linux', goarch: 'amd64', os: 'linux', cpu: 'x64' },
  { npm: 'linux-arm64', goos: 'linux', goarch: 'arm64', os: 'linux', cpu: 'arm64' },
  { npm: 'darwin-x64', goos: 'darwin', goarch: 'amd64', os: 'darwin', cpu: 'x64' },
  { npm: 'darwin-arm64', goos: 'darwin', goarch: 'arm64', os: 'darwin', cpu: 'arm64' },
  { npm: 'win32-x64', goos: 'windows', goarch: 'amd64', os: 'win32', cpu: 'x64' },
  { npm: 'win32-arm64', goos: 'windows', goarch: 'arm64', os: 'win32', cpu: 'arm64' },
];

function parseArgs(argv) {
  const options = { version: '', dist: path.join(root, 'dist'), out: path.join(root, 'npm-dist') };
  for (let index = 0; index < argv.length; index += 1) {
    const flag = argv[index];
    const value = argv[index + 1];
    if (flag === '--version') { options.version = value; index += 1; }
    else if (flag === '--dist') { options.dist = path.resolve(value); index += 1; }
    else if (flag === '--out') { options.out = path.resolve(value); index += 1; }
    else throw new Error(`unknown argument: ${flag}`);
  }
  if (!/^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$/.test(options.version)) {
    throw new Error('--version must be a semver version such as 0.1.1');
  }
  return options;
}

// goreleaser writes the built binary to
// dist/<project>_<goos>_<goarch>[_<amd64 variant>]/xianyu[.exe]. The amd64
// directories carry a v1/v2/v3 suffix, so match the pair anywhere in the name
// but keep the pair whole: linux_amd64 must not match linux_arm64.
async function findBinary(dist, platform) {
  const binary = platform.goos === 'windows' ? 'xianyu.exe' : 'xianyu';
  const pattern = new RegExp(`(^|_)${platform.goos}_${platform.goarch}($|_)`);
  const entries = await readdir(dist, { withFileTypes: true });
  for (const entry of entries) {
    if (!entry.isDirectory() || !pattern.test(entry.name)) continue;
    const candidate = path.join(dist, entry.name, binary);
    if (existsSync(candidate)) return candidate;
  }
  return null;
}

async function writeJson(file, value) {
  await writeFile(file, `${JSON.stringify(value, null, 2)}\n`);
}

async function stagePlatform(options, platform) {
  const source = await findBinary(options.dist, platform);
  if (!source) {
    throw new Error(`no goreleaser binary for ${platform.goos}/${platform.goarch} in ${options.dist}`);
  }
  const directory = path.join(options.out, platform.npm);
  const binary = path.basename(source);
  await mkdir(directory, { recursive: true });
  await copyFile(source, path.join(directory, binary));
  await copyFile(path.join(root, 'npm', 'LICENSE'), path.join(directory, 'LICENSE'));
  await writeJson(path.join(directory, 'package.json'), {
    name: `@microck/xianyu-cli-${platform.npm}`,
    version: options.version,
    description: `The xianyu binary for ${platform.os} ${platform.cpu}. Installed by @microck/xianyu-cli.`,
    license: 'MIT',
    author: 'Microck',
    repository: {
      type: 'git',
      url: 'git+https://github.com/Microck/xianyu-cli.git',
      directory: 'npm',
    },
    homepage: 'https://xianyu.micr.dev',
    bugs: 'https://github.com/Microck/xianyu-cli/issues',
    // `os` and `cpu` keep npm from installing a binary the host cannot run.
    os: [platform.os],
    cpu: [platform.cpu],
    files: [binary, 'LICENSE'],
    publishConfig: { access: 'public' },
  });
  return directory;
}

async function stageMain(options) {
  const directory = path.join(options.out, 'main');
  await mkdir(directory, { recursive: true });
  const manifest = JSON.parse(await readFile(path.join(root, 'npm', 'package.json'), 'utf8'));
  manifest.version = options.version;
  for (const name of Object.keys(manifest.optionalDependencies)) {
    manifest.optionalDependencies[name] = options.version;
  }
  await writeJson(path.join(directory, 'package.json'), manifest);
  await copyFile(path.join(root, 'npm', 'cli.cjs'), path.join(directory, 'cli.cjs'));
  await copyFile(path.join(root, 'npm', 'LICENSE'), path.join(directory, 'LICENSE'));
  return directory;
}

const options = parseArgs(process.argv.slice(2));
const staged = [];
for (const platform of PLATFORMS) {
  staged.push(await stagePlatform(options, platform));
}
const main = await stageMain(options);
staged.push(main);
// A tarball with an install script would reintroduce the npm 12 problem, so
// fail here rather than at publish time.
for (const directory of staged) {
  const manifest = JSON.parse(await readFile(path.join(directory, 'package.json'), 'utf8'));
  if (manifest.scripts) {
    throw new Error(`${manifest.name} must not declare scripts, found ${Object.keys(manifest.scripts).join(', ')}`);
  }
}
for (const directory of staged) console.log(directory);
