#!/usr/bin/env bash
# Measure the local cost of geminicommit. No API key is needed.
set -euo pipefail
cd "$(dirname "$0")/.."

go test ./internal/service -run '^$' -bench . -benchmem

tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT
binary="$tmp_dir/gmc-bench"
go build -o "$binary" .

if command -v hyperfine >/dev/null 2>&1; then
  hyperfine --warmup 2 "$binary config list"
else
  time "$binary" config list
fi
