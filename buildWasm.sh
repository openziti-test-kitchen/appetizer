#!/usr/bin/env bash
set -eo pipefail

# Compiles the OpenZiti golang sdk client to WebAssembly and drops it, along with
# the go runtime shim, next to the web app that uses it. The gzipped copy is what
# browsers actually download - see the precompressed handler in
# underlay/httpServer.go.

_OUT_DIR="http_content/wasm"
mkdir -p "${_OUT_DIR}"

_WASM_EXEC="$(go env GOROOT)/lib/wasm/wasm_exec.js"
if [ ! -f "${_WASM_EXEC}" ]; then
  # go versions before 1.24 kept it here
  _WASM_EXEC="$(go env GOROOT)/misc/wasm/wasm_exec.js"
fi
if [ ! -f "${_WASM_EXEC}" ]; then
  echo "could not find wasm_exec.js in $(go env GOROOT)" >&2
  exit 1
fi

echo "copying $(basename "${_WASM_EXEC}") from $(go env GOROOT)"
cp "${_WASM_EXEC}" "${_OUT_DIR}/wasm_exec.js"

echo "building the wasm client"
GOOS=js GOARCH=wasm go build -ldflags="-s -w" -o "${_OUT_DIR}/appetizer.wasm" ./clients/wasm

echo "compressing the wasm client"
gzip -9 -c "${_OUT_DIR}/appetizer.wasm" > "${_OUT_DIR}/appetizer.wasm.gz"

ls -lh "${_OUT_DIR}/appetizer.wasm" "${_OUT_DIR}/appetizer.wasm.gz"
