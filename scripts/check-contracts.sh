#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 1 ]]; then
  echo "Usage: $0 <base-commit | --initial>" >&2
  exit 2
fi

cd "$(git rev-parse --show-toplevel)"
base=$1
proto=internal/conference/v1/conference.proto
specs=(api.yaml docs/analytics.openapi.yaml)
test -s "$proto"
buf lint
for spec in "${specs[@]}"; do
  oasdiff validate --allow-external-refs=false "$spec"
done

if [[ "$base" == --initial ]]; then
  echo "Validated initial contracts. Future changes will be compared against Git history."
  exit 0
fi

base=$(git rev-parse --verify "${base}^{commit}")
if git cat-file -e "$base:$proto" 2>/dev/null; then
  baseline=$(mktemp -d)
  trap 'rm -rf "$baseline"' EXIT
  git archive "$base" internal | tar -x -C "$baseline"
  # Apply the same module root even for revisions that predate Buf.
  cp buf.yaml "$baseline"
  buf breaking --against "$baseline"
else
  echo "First version of $proto"
fi

for spec in "${specs[@]}"; do
  if git cat-file -e "$base:$spec" 2>/dev/null; then
    oasdiff breaking --allow-external-refs=false --fail-on ERR "$base:$spec" "$spec"
  else
    echo "First version of $spec"
  fi
done
