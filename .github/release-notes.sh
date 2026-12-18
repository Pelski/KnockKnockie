#!/usr/bin/env bash
set -euo pipefail

# Unpadded months keep the tags compatible with Docker's semver parser.
tag=$1
if [[ ! $tag =~ ^v[1-9][0-9]{3}\.([1-9]|1[0-2])\.(0|[1-9][0-9]*)(-[a-z][a-z0-9-]*\.(0|[1-9][0-9]*))?$ ]]; then
  echo "Expected vYYYY.M.N, optionally followed by e.g. -rc.1: $tag" >&2
  exit 1
fi
awk -v heading="[${tag#v}]" '
  /^## / { active = ($2 == heading); next }
  /^\[[^]]+\]: / { active = 0 }
  active { print; if (NF) found = 1 }
  END { if (!found) { print "Missing or empty changelog section " heading > "/dev/stderr"; exit 1 } }
' CHANGELOG.md
