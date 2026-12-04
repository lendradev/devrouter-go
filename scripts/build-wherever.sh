#!/usr/bin/env bash
# Run a Go build or test, on the host or on the builder server, whichever
# the machine can take right now.
#
# The host is a 4-core laptop that the user runs other work on, and its fan
# is audible. The builder server (192.168.128.8) is a container on the
# baremetal at 192.168.128.5. So the choice is not "where do I prefer to
# build" but "which machine is quiet enough right now".
#
# The router reads three signals, in this order:
#   1. CPU temperature - the one the user actually cares about (fan noise).
#   2. Load average - sustained load means other work is competing.
#   3. Whether the builder server is reachable - if it is not, the host is
#      the only option, and the CPU cap is what keeps it survivable.
#
# Thresholds are overridable:
#   DEVROUTER_MAX_TEMP_C=70     host is used only below this temperature
#   DEVROUTER_MAX_LOAD=5         host is used only below this load1
#   DEVROUTER_FORCE=host|server  skip the detection entirely
#
# Usage: ./scripts/build-wherever.sh [go test args...]
#   ./scripts/build-wherever.sh ./internal/...
set -euo pipefail

PROJECT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
MAX_TEMP="${DEVROUTER_MAX_TEMP_C:-70}"
MAX_LOAD="${DEVROUTER_MAX_LOAD:-5}"
REMOTE="${DEVROUTER_BUILDER:-builder@192.168.128.8}"

# The hottest CPU core, in Celsius. Falls back to the package temperature.
host_temp() {
  local t=""
  if command -v sensors >/dev/null 2>&1; then
    t=$(sensors 2>/dev/null | grep -oE "Core [0-9]+:\s+\+[0-9]+\.[0-9]+" | grep -oE "[0-9]+\.[0-9]+$" | sort -rn | head -1)
  fi
  if [ -z "$t" ]; then
    local z
    for z in /sys/class/thermal/thermal_zone*/temp; do
      [ -r "$z" ] || continue
      local v
      v=$(cat "$z" 2>/dev/null || echo 0)
      [ "$v" -gt 1000 ] && v=$((v / 1000))
      echo "$v"
    done | sort -rn | head -1
  fi
  echo "${t:-0}"
}

host_load1() {
  awk '{print $1}' /proc/loadavg
}

server_alive() {
  timeout 12 ssh -o BatchMode=yes -o ConnectTimeout=8 "$REMOTE" "true" >/dev/null 2>&1
}

TEMP="$(host_temp)"
LOAD="$(host_load1)"

TARGET=""
REASON=""
if [ "${DEVROUTER_FORCE:-}" = "host" ]; then
  TARGET="host"; REASON="forced by DEVROUTER_FORCE=host"
elif [ "${DEVROUTER_FORCE:-}" = "server" ]; then
  TARGET="server"; REASON="forced by DEVROUTER_FORCE=server"
elif awk -v l="$LOAD" -v m="$MAX_LOAD" 'BEGIN{exit !(l+0 >= m+0)}'; then
  TARGET="server"; REASON="load1 $LOAD >= $MAX_LOAD"
elif awk -v t="$TEMP" -v m="$MAX_TEMP" 'BEGIN{exit !(t+0 >= m+0)}'; then
  TARGET="server"; REASON="cpu ${TEMP}C >= ${MAX_TEMP}C"
elif ! server_alive; then
  TARGET="host"; REASON="builder server unreachable"
else
  TARGET="host"; REASON="load1 $LOAD < $MAX_LOAD and cpu ${TEMP}C < ${MAX_TEMP}C"
fi

echo "== target: $TARGET ($REASON)"
echo "   load1=$LOAD temp=${TEMP}C thresholds: load<$MAX_LOAD temp<$MAX_TEMP"

case "$TARGET" in
  server)
    # The queue slot is the mutex; the server side keeps one slot at a time.
    CID=$(BUILD_QUEUE_SERVER_SLOTS=1 queue.sh claim devrouter-go "build+test (auto: server)" --server 2>&1 | tail -1)
    trap 'queue.sh done "$CID" 2>/dev/null || queue.sh fail "$CID" 2>/dev/null || true' EXIT
    "$PROJECT_DIR/scripts/builder-build.sh" "$@"
    ;;
  host)
    CID=$(BUILD_QUEUE_HOST_SLOTS=50 queue.sh claim devrouter-go "build+test (auto: host)" --host 2>&1 | tail -1)
    trap 'queue.sh done "$CID" 2>/dev/null || queue.sh fail "$CID" 2>/dev/null || true' EXIT
    # One CPU and GOMAXPROCS=1: the host build must not fan out one compiler
    # per core, because that is what turns a build into a loud fan.
    DEVROUTER_TEST_CPUS=1 "$PROJECT_DIR/scripts/test-container.sh" "$@"
    ;;
esac
