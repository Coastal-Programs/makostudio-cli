#!/usr/bin/env bash
# Prints the licences of everything compiled into mako. They have to travel with the binary.
# shellcheck disable=SC2016 # the backticks are Markdown
set -euo pipefail
cd "$(dirname "$0")/.."

echo "# Third-party notices"
echo
echo "The mako binary contains the software below."

section() { printf '\n## %s\n\n```\n%s\n```\n' "$1" "$(cat "$2")"; }

section "Go standard library" "$(go env GOROOT)/LICENSE"
modules=$(for os in darwin linux windows; do
  GOOS=$os CGO_ENABLED=0 go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}{{end}}{{end}}' ./cmd/mako
done | sort -u)
for module in $modules; do
  read -r version dir < <(go list -m -f '{{.Version}} {{.Dir}}' "$module")
  found=
  for file in "$dir"/LICENSE* "$dir"/LICENCE* "$dir"/COPYING* "$dir"/NOTICE*; do
    [ -f "$file" ] || continue
    section "$module $version ($(basename "$file"))" "$file"
    found=1
  done
  [ -n "$found" ] || { echo "error: $module has no licence file" >&2; exit 1; }
done
