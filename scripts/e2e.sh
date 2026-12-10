#!/bin/sh
# Builds the hub, starts it on a fresh data dir and runs the Playwright tests.
set -eu
cd "$(dirname "$0")/.."
PORT="${E2E_PORT:-18190}"
DATA="$(mktemp -d)"
go build -o "$DATA/mindon" ./cmd/hub
MINDON_DATA="$DATA" MINDON_ADDR="127.0.0.1:$PORT" "$DATA/mindon" >"$DATA/hub.log" 2>&1 &
PID=$!
# With Docker available, two throwaway containers feed the log tests: a quiet
# one with mixed levels and a firehose at ~1,000 lines/s.
LOGGERS=""
if docker info >/dev/null 2>&1 && docker image inspect alpine:3.20 >/dev/null 2>&1; then
  docker rm -f mindon-e2e-logger mindon-e2e-firehose >/dev/null 2>&1 || true
  docker run -d --name mindon-e2e-logger alpine:3.20 sh -c 'trap "exit 0" TERM; i=0; while true; do i=$((i+1)); echo "INFO request $i served"; [ $((i % 5)) -eq 0 ] && echo "ERROR upstream timeout id=$i"; sleep 0.2; done' >/dev/null
  docker run -d --name mindon-e2e-firehose alpine:3.20 sh -c 'trap "exit 0" TERM; awk "BEGIN{for(;;){for(i=0;i<100;i++)print \"INFO firehose line \" n++; fflush(); system(\"sleep 0.1\")}}"' >/dev/null
  LOGGERS=1
fi
trap 'kill $PID 2>/dev/null; [ -n "$LOGGERS" ] && docker rm -f mindon-e2e-logger mindon-e2e-firehose >/dev/null 2>&1; rm -rf "$DATA"' EXIT
i=0
until curl -fs "http://127.0.0.1:$PORT/api/health" >/dev/null; do
  i=$((i + 1)); [ $i -gt 50 ] && { cat "$DATA/hub.log"; exit 1; }; sleep 0.2
done
cd web && E2E_PORT="$PORT" E2E_DOCKER="$LOGGERS" npx playwright test --trace off "$@"
