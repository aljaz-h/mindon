#!/bin/sh
# Builds the hub, starts it on a fresh data dir and runs the Playwright tests.
set -eu
cd "$(dirname "$0")/.."
PORT="${E2E_PORT:-18190}"
DATA="$(mktemp -d)"
go build -o "$DATA/mindon" ./cmd/hub
MINDON_SETUP_CODE=e2e-setup-code MINDON_DATA="$DATA" MINDON_ADDR="127.0.0.1:$PORT" "$DATA/mindon" >"$DATA/hub.log" 2>&1 &
PID=$!
# With Docker available, two throwaway containers feed the log tests: a quiet
# one with mixed levels and a firehose at ~1,000 lines/s.
LOGGERS=""
if docker info >/dev/null 2>&1 && docker image inspect alpine:3.20 >/dev/null 2>&1; then
  docker rm -f mindon-e2e-logger mindon-e2e-firehose >/dev/null 2>&1 || true
  docker run -d --name mindon-e2e-logger alpine:3.20 sh -c 'trap "exit 0" TERM; i=0; while true; do i=$((i+1)); echo "INFO request $i served"; [ $((i % 5)) -eq 0 ] && echo "ERROR upstream timeout id=$i"; sleep 0.2; done' >/dev/null
  docker run -d --name mindon-e2e-firehose alpine:3.20 sh -c 'trap "exit 0" TERM; awk "BEGIN{for(;;){for(i=0;i<100;i++)print \"INFO firehose line \" n++; fflush(); system(\"sleep 0.1\")}}"' >/dev/null
  # The incident test starts this one through Mindon: a tiny HTTP server
  # whose main process grows ~0.5 MB/s until the 64 MB limit OOM-kills it.
  docker rm -f mindon-e2e-hog >/dev/null 2>&1 || true
  docker create --name mindon-e2e-hog -m 64m --memory-swap 64m -p 127.0.0.1:18291:8080 alpine:3.20 sh -c '
    (while true; do printf "HTTP/1.1 200 OK\r\nContent-Length: 3\r\nConnection: close\r\n\r\nok\n" | nc -l -p 8080 >/dev/null; done) &
    echo "INFO api starting, listening on :8080"
    exec awk "BEGIN{c=sprintf(\"%1048576s\",\"\"); while(1){ s=s c; n++; if(n%4==0){print \"WARN heap usage \" n \" MB\"; fflush()} system(\"sleep 2\")}}"' >/dev/null
  LOGGERS=1
fi
trap 'kill $PID 2>/dev/null; [ -n "$LOGGERS" ] && docker rm -f mindon-e2e-logger mindon-e2e-firehose mindon-e2e-hog >/dev/null 2>&1; rm -rf "$DATA"' EXIT
i=0
until curl -fs "http://127.0.0.1:$PORT/api/health" >/dev/null; do
  i=$((i + 1)); [ $i -gt 50 ] && { cat "$DATA/hub.log"; exit 1; }; sleep 0.2
done
cd web && E2E_PORT="$PORT" E2E_DOCKER="$LOGGERS" npx playwright test --trace off "$@"
