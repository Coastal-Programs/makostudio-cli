#!/usr/bin/env bash
# Installs the packages in dist/npm the way a user would, and runs mako: scripts/test-package.sh 0.1.0
set -euo pipefail
cd "$(dirname "$0")/.."

version=${1:?usage: scripts/test-package.sh <version>}
dist=$PWD/dist/npm
base=coastal-programs-makostudio-cli
host=$(node -p 'process.platform + "-" + process.arch')
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The other platforms aren't on npm yet, and npm skips optional packages it can't get.
npm install --prefix "$work" --no-audit --no-fund --loglevel error "$dist/$base-$version.tgz" "$dist/$base-$host-$version.tgz"
mako="$work/node_modules/.bin/mako"
out=$("$mako" version)
echo "$out"
[[ $out == *"v$version"* ]] || { echo "error: mako didn't report v$version" >&2; exit 1; }
code=0
"$mako" no-such-command 2> /dev/null || code=$?
[ "$code" = 3 ] || { echo "error: a wrong command exited with $code, not 3" >&2; exit 1; }
skill=$(HOME="$work/home" USERPROFILE="$work/home" "$mako" skill install)
echo "$skill"
[ -f "$(node -p 'JSON.parse(process.argv[1]).path' "$skill")" ] || { echo "error: the skill wasn't saved" >&2; exit 1; }
for file in LICENSE THIRD_PARTY_NOTICES.md; do
  [ -f "$work/node_modules/@coastal-programs/makostudio-cli-$host/$file" ] || { echo "error: $file is missing" >&2; exit 1; }
done

rm -r "$work/node_modules/@coastal-programs/makostudio-cli-$host"
err=$("$mako" version 2>&1 || true)
node -e 'if (typeof JSON.parse(process.argv[1]).error !== "string") process.exit(1)' "$err" ||
  { echo "error: the launcher's errors don't look like mako's: $err" >&2; exit 1; }
