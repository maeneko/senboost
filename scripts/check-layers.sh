#!/usr/bin/env bash
# Verifies the SenBoost layering rules with `go list -deps`.
#
#   1. internal/helper/** must never link Wails.
#   2. internal/app/** must never link internal/helper/** (only contract).
#   3. internal/contract must stay free of platform files and app/helper deps.
set -euo pipefail

cd "$(dirname "$0")/.."

fail=0
note() { printf '  FAIL: %s\n' "$*" >&2; fail=1; }

echo "layer check: helper must not depend on Wails"
helper_deps="$(go list -deps ./internal/helper/... ./cmd/senboost-helper)"
if grep -q 'github.com/wailsapp/wails' <<<"$helper_deps"; then
  note "internal/helper or cmd/senboost-helper links wailsapp/wails"
fi

echo "layer check: app must not depend on internal/helper internals"
app_deps="$(go list -deps ./internal/app/...)"
if grep -q 'github.com/maeneko/senboost/internal/helper' <<<"$app_deps"; then
  note "internal/app imports internal/helper (only contract/helperclient are allowed)"
fi

echo "layer check: contract has no platform code or app/helper deps"
contract_deps="$(go list -deps ./internal/contract)"
if grep -qE 'github.com/wailsapp/wails|github.com/maeneko/senboost/internal/(app|helper)' <<<"$contract_deps"; then
  note "internal/contract depends on an app/helper/UI package"
fi
contract_files="$(go list -f '{{range .GoFiles}}{{.}} {{end}}' ./internal/contract)"
for file in $contract_files; do
  case "$file" in
    *_darwin.go|*_windows.go|*_linux.go|*_unix.go|*_freebsd.go)
      note "internal/contract contains platform file $file"
      ;;
  esac
done

if [ "$fail" -ne 0 ]; then
  echo "layer check: FAILED" >&2
  exit 1
fi

echo "layer check: OK"
