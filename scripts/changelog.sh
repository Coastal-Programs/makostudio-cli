#!/usr/bin/env bash
# Prints the CHANGELOG.md section for a version: scripts/changelog.sh 0.1.0
set -euo pipefail
cd "$(dirname "$0")/.."

version=${1:?usage: scripts/changelog.sh <version>}
notes=$(awk -v heading="## [$version] - " '
  index($0, "## [") == 1 { found = index($0, heading) == 1; next }
  found' CHANGELOG.md)
if [ -z "${notes//[[:space:]]/}" ]; then
  echo "error: CHANGELOG.md has no notes under \"## [$version] - YYYY-MM-DD\"" >&2
  exit 1
fi
printf '%s\n' "$notes"
