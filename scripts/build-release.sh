#!/usr/bin/env bash
# Builds every release file into dist/: scripts/build-release.sh 0.1.0
#   dist/github/  an archive per platform, and checksums.txt
#   dist/npm/     the npm packages, ready to publish
# shellcheck disable=SC2016 # the single quotes hold JavaScript
set -euo pipefail
cd "$(dirname "$0")/.."

version=${1:?usage: scripts/build-release.sh <version>}
if ! [[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "error: \"$version\" isn't a version like 0.1.0" >&2
  exit 1
fi
name=$(node -p 'require("./npm/package.json").name')

rm -rf dist
mkdir -p dist/github dist/npm
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
scripts/notices.sh > "$work/THIRD_PARTY_NOTICES.md"
cp LICENSE README.md "$work/"

# Go's OS and CPU, then npm's names for them.
for target in darwin/arm64/darwin/arm64 darwin/amd64/darwin/x64 linux/arm64/linux/arm64 linux/amd64/linux/x64 windows/amd64/win32/x64; do
  IFS=/ read -r goos goarch os cpu <<< "$target"
  exe=mako
  [ "$goos" = windows ] && exe=mako.exe
  echo "building $goos/$goarch"

  pkg="$work/npm/$os-$cpu"
  mkdir -p "$pkg/bin"
  CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch go build -trimpath -ldflags "-s -w -X main.version=v$version" -o "$pkg/bin/$exe" ./cmd/mako
  cp "$work/LICENSE" "$work/THIRD_PARTY_NOTICES.md" "$pkg/"
  node -e '
    const { repository, license, author, homepage, publishConfig } = require("./npm/package.json");
    const [name, version, os, cpu, exe] = process.argv.slice(1);
    console.log(JSON.stringify({
      name: `${name}-${os}-${cpu}`, version, description: `The ${os} ${cpu} build of ${name}`,
      homepage, repository, license, author, os: [os], cpu: [cpu],
      files: [`bin/${exe}`, "THIRD_PARTY_NOTICES.md"], preferUnplugged: true, publishConfig,
    }, null, 2));
  ' "$name" "$version" "$os" "$cpu" "$exe" > "$pkg/package.json"

  archive="$PWD/dist/github/mako_${version}_${goos}_${goarch}"
  files="$work/archive/$goos-$goarch"
  mkdir -p "$files"
  cp "$pkg/bin/$exe" "$work/LICENSE" "$work/README.md" "$work/THIRD_PARTY_NOTICES.md" "$files/"
  if [ "$goos" = windows ]; then
    (cd "$files" && zip -qX "$archive.zip" ./*)
  else
    tar -czf "$archive.tar.gz" -C "$files" "$exe" LICENSE README.md THIRD_PARTY_NOTICES.md
  fi
done

main="$work/npm/main"
mkdir -p "$main/bin"
cp npm/bin/mako.js "$main/bin/"
cp "$work/LICENSE" "$work/README.md" "$work/THIRD_PARTY_NOTICES.md" "$main/"
node -e '
  const pkg = require("./npm/package.json");
  const [version, ...platforms] = process.argv.slice(1);
  pkg.version = version;
  pkg.optionalDependencies = Object.fromEntries(platforms.map((p) => [`${pkg.name}-${p}`, version]));
  console.log(JSON.stringify(pkg, null, 2));
' "$version" darwin-arm64 darwin-x64 linux-arm64 linux-x64 win32-x64 > "$main/package.json"

for pkg in "$work"/npm/*/; do
  npm pack "$pkg" --pack-destination dist/npm --loglevel error > /dev/null
done
(cd dist/github && { sha256sum mako_* 2> /dev/null || shasum -a 256 mako_*; } > checksums.txt)
ls -l dist/github dist/npm
