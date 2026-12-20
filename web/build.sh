#!/bin/sh
# Builds the web version into web/dist: the page, the editor compiled to WebAssembly, and Go's wasm_exec.js.
# Nothing game-derived goes in: the data comes from the page the user picks, in their browser.
set -eu
cd "$(dirname "$0")/.."
out=web/dist
rm -rf "$out"
mkdir -p "$out"
GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w" -o "$out/gta6save.wasm" ./cmd/gta6save-web
cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" "$out/"
cp web/index.html web/app.js web/worker.js web/style.css "$out/"
echo "built $out:"
ls -l "$out"
