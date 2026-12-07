#!/bin/sh
# Local proof that the npm packages install with no scripts.
#
# Stages the seven packages from goreleaser's dist, packs them, then installs
# the main tarball with the plain command and with --ignore-scripts, and
# repeats with npm 12 through npx. Every install runs in its own prefix under a
# private HOME, so nothing touches the global tree or the npm cache policy of
# the host.
#
# Usage: scripts/npm-package-test.sh <dist-dir> <version> <work-dir>
set -eu

dist=${1:?dist dir}
version=${2:?version}
work=${3:?work dir}

repo=$(cd "$(dirname "$0")/.." && pwd)
tarballs="$work/tarballs"

rm -rf "$work"
mkdir -p "$tarballs" "$work/home"

node "$repo/scripts/stage-npm.mjs" --version "$version" --dist "$dist" --out "$work/packages"
for directory in "$work"/packages/*; do
  npm pack --silent --pack-destination "$tarballs" "$directory"
done

echo "== tarballs"
ls -l "$tarballs"
echo "== sizes"
du -h "$tarballs"/*.tgz | sort -h

main="$tarballs/microck-xianyu-cli-$version.tgz"
linux="$tarballs/microck-xianyu-cli-linux-x64-$version.tgz"

# check <name> <npm command...>: install into a fresh prefix and run the binary.
check() {
  name=$1
  shift
  prefix="$work/prefix-$name"
  echo "== $name"
  HOME="$work/home" "$@" install -g --prefix "$prefix" \
    --cache "$work/npm-cache-$name" "$main" "$linux"
  # Nothing in the installed tree may run at install time.
  if grep -rl '"postinstall"\|"preinstall"\|"install"\|"prepare"' \
      "$prefix"/lib/node_modules/@microck/*/package.json 2>/dev/null; then
    echo "an install script survived into the $name tree" >&2
    exit 1
  fi
  "$prefix/bin/xianyu" --version
  "$prefix/bin/xianyu" --help > /dev/null
  "$prefix/bin/xianyu" config --help > /dev/null
  set +e
  "$prefix/bin/xianyu" nosuchcmd > /dev/null 2>&1
  code=$?
  set -e
  [ "$code" = 2 ] || { echo "$name: expected exit 2 for an unknown command, got $code" >&2; exit 1; }
  echo "$name: ok"
}

# The host has ignore-scripts=true, so this is the plain command as most CI
# images run it too.
check plain npm
# An explicit flag, on a host that may run scripts.
check ignore-scripts npm --ignore-scripts
# npm 12 does not run dependency install scripts unless allowed. Same flags.
check npm12 npx -y npm@12
check npm12-ignore-scripts npx -y npm@12 --ignore-scripts

echo "== installed trees"
for tree in "$work"/prefix-*/lib/node_modules/@microck/*; do
  echo "$tree: $(ls "$tree" | tr '\n' ' ')"
done
