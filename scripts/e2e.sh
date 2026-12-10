#!/bin/sh
# Builds the hub, starts it on a fresh data dir and runs the Playwright tests.
set -eu
cd "$(dirname "$0")/.."
PORT="${E2E_PORT:-18190}"
DATA="$(mktemp -d)"
go build -o "$DATA/mindon" ./cmd/hub
MINDON_DATA="$DATA" MINDON_ADDR="127.0.0.1:$PORT" "$DATA/mindon" >"$DATA/hub.log" 2>&1 &
PID=$!
trap 'kill $PID 2>/dev/null; rm -rf "$DATA"' EXIT
i=0
until curl -fs "http://127.0.0.1:$PORT/api/health" >/dev/null; do
  i=$((i + 1)); [ $i -gt 50 ] && { cat "$DATA/hub.log"; exit 1; }; sleep 0.2
done
cd web && E2E_PORT="$PORT" npx playwright test --trace off "$@"
