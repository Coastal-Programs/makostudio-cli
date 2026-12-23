#!/usr/bin/env bash
# Publishes the packages in dist/npm. Safe to run again: versions already on npm are skipped.
set -euo pipefail
cd "$(dirname "$0")/.."

version=${1:?usage: scripts/npm-publish.sh <version>}
base=coastal-programs-makostudio-cli
tag=latest
[[ $version == *-* ]] && tag=next

# The main package goes last, so it never points at builds that aren't there.
for suffix in -darwin-arm64 -darwin-x64 -linux-arm64 -linux-x64 -win32-x64 ""; do
  spec="@coastal-programs/makostudio-cli$suffix@$version"
  if [ -n "$(npm view "$spec" version 2> /dev/null)" ]; then
    echo "$spec is already on npm"
    continue
  fi
  echo "publishing $spec"
  npm publish "./dist/npm/$base$suffix-$version.tgz" --access public --provenance --tag "$tag"
done
