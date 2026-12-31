#!/bin/sh
# wire-pod performance test without the web page (servers, SSH). Needs only curl.
#   ./perf-test.sh          normal test, about 3 minutes
#   ./perf-test.sh quick    about a minute
# WIREPOD_URL: where wire-pod is (default http://localhost:8080)
# WIREPOD_KEY: the access key from Settings, only if the page is locked
# Prints the results and saves them as wire-pod-performance-<date>.json in this folder. Nothing is uploaded.
set -eu
URL=${WIREPOD_URL:-http://localhost:${WEBSERVER_PORT:-8080}}
QUICK=false
[ "${1:-}" = quick ] && QUICK=true
api() { # path, extra curl options
  p=$1; shift
  if [ -n "${WIREPOD_KEY:-}" ]; then
    curl -fsS -H "Authorization: Bearer $WIREPOD_KEY" "$@" "$URL/api/$p"
  else
    curl -fsS "$@" "$URL/api/$p"
  fi
}
command -v curl >/dev/null || { echo "This needs curl."; exit 1; }
api perf_start -X POST -H 'Content-Type: application/json' -d "{\"quick\":$QUICK}" >/dev/null ||
  { echo "Couldn't start the test (is wire-pod running at $URL? a test already running? page locked: set WIREPOD_KEY)."; exit 1; }
trap 'api perf_cancel -X POST >/dev/null 2>&1; echo; echo "Stopped."; exit 1' INT TERM
last=""
while :; do
  s=$(api 'perf_status?format=state') || { echo "Lost wire-pod."; exit 1; }
  case $s in
    done*) break ;;
    running*) [ "$s" != "$last" ] && echo "$s" | sed 's/^running \([0-9]*\) \(.*\)/\1% \2/'; last=$s ;;
    *) echo "No test is running."; exit 1 ;;
  esac
  sleep 3
done
trap - INT TERM
echo
api 'perf_status?format=text'
f="wire-pod-performance-$(date -u +%Y-%m-%d).json"
api 'perf_status?format=json' -o "$f" && echo && echo "Saved $f"
