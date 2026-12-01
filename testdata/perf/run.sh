#!/usr/bin/env bash
# Performance evaluation: frozen temporary copy of the real logs, native SQLite
# reference, WASM build and headless Chromium. The copy is removed at the end.
# usage: testdata/perf/run.sh [out.json]
# Env: PERF_DATA (reuse a copy made by prep.py; it is then kept), PERF_PROJECT,
# PERF_CONFIG, PERF_POLICY (metadata or content, for a new copy), PLAYWRIGHT_CORE,
# CHROME, RUNS.
set -euo pipefail
repo=$(cd "$(dirname "$0")/../.." && pwd)
out=$(realpath -m "${1:-$repo/.agentops/perf.json}")
export PATH="$HOME/.local/go/bin:$HOME/.local/bin:$PATH"
newest() { ls -d "$@" 2>/dev/null | sort -V | tail -1; }
: "${PLAYWRIGHT_CORE:=$(newest "$HOME"/.npm/_npx/*/node_modules/playwright-core)}"
: "${CHROME:=$(newest "$HOME"/.cache/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell)}"
export PLAYWRIGHT_CORE CHROME
export LD_LIBRARY_PATH="$HOME/.local/lib/pw-deps${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"

umask 077
work=$(mktemp -d "${TMPDIR:-/tmp}/agentops-perf-XXXXXX")
trap 'rm -rf "$work"' EXIT
data=${PERF_DATA:-}
if [ -z "$data" ]; then
  data=$work/data
  python3 -I "$repo/testdata/perf/prep.py" "$HOME" "${PERF_CONFIG:-$repo/.agentops/config.json}" "${PERF_PROJECT:-TaskbarWarAZ}" "$data" "${PERF_POLICY:-metadata}"
fi

cd "$repo"
go run ./testdata/perf "$data" >"$work/native.json"
mkdir "$work/site"
cp testdata/perf/{index.html,worker.js} "$(go env GOROOT)/lib/wasm/wasm_exec.js" "$work/site/"
GOOS=js GOARCH=wasm go build -trimpath -ldflags='-s -w' -o "$work/site/agentops.wasm" ./cmd/agentops-wasm
echo "wasm_bytes $(stat -c %s "$work/site/agentops.wasm")"
node testdata/perf/run.mjs "$work/site" "$data" "$work/native.json" "$out"
