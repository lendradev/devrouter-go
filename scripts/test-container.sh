#!/usr/bin/env bash
# Run Go tests for a package inside a CPU-limited container.
#
# The host runs several agents at once, so an unbounded `go test` on the host
# competes with them and the whole machine lags. This wraps the test in a
# container with a hard CPU and memory cap, and the source is streamed in
# through tar so no host path is writable from inside.
#
# Usage: ./scripts/test-container.sh [go test args...]
#   ./scripts/test-container.sh ./internal/translator/ -run TestFoo -v
set -euo pipefail

PROJECT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
IMAGE="golang:1.27.4-bookworm"
NAME="sbx-devrouter-test-$$"
NET="sbx-devrouter-net-$$"

ARGS=("$@")
if [ ${#ARGS[@]} -eq 0 ]; then
  ARGS=("./...")
fi

docker network create "$NET" >/dev/null
cleanup() {
  docker stop "$NAME" >/dev/null 2>&1 || true
  docker rm -f "$NAME" >/dev/null 2>&1 || true
  docker network rm "$NET" >/dev/null 2>&1 || true
}
trap cleanup EXIT

# The module cache is mounted from the external volume instead of a tmpfs:
# a fresh tmpfs re-downloads every dependency on every run, which costs
# minutes and network for nothing.
MODCACHE="${DEVROUTER_GOMODCACHE:-/mnt/workstation/.cache/devrouter-go/gomodcache}"
mkdir -p "$MODCACHE"

# The CPU cap and GOMAXPROCS have to agree.
#
# --cpus only limits how much of the host the container may take; it does not
# stop the Go toolchain from starting one compiler process per core. With
# GOMAXPROCS unset, `go test` inside a 2-CPU container still spawned 8
# parallel compilers on a 4-core laptop, and the machine ran at load 4.9 with
# the fan turning. Setting GOMAXPROCS to the same number makes the toolchain
# stay inside the quota it was given.
#
# Override both when the machine has room: DEVROUTER_TEST_CPUS=1 makes it a
# single-core run that barely touches the laptop.
CPUS="${DEVROUTER_TEST_CPUS:-1}"

docker run -d --rm --name "$NAME" --network "$NET" \
  --user "$(id -u):$(id -g)" \
  --cap-drop=ALL --security-opt no-new-privileges --read-only \
  --memory 2g --cpus "$CPUS" --pids-limit 512 \
  --tmpfs /work:rw,exec,nosuid,nodev,size=1g,mode=1777 \
  --tmpfs /tmp:rw,exec,nosuid,nodev,size=2g,mode=1777 \
  -v "$MODCACHE:/go/pkg/mod:z" \
  -e HOME=/work -e GOCACHE=/work/.gocache -e GOMODCACHE=/go/pkg/mod -e GOFLAGS=-mod=mod \
  -e GOPROXY=https://proxy.golang.org,direct \
  -e GOMAXPROCS="$CPUS" \
  -w /work "$IMAGE" sleep infinity >/dev/null

# Extract into a subdirectory: /work itself is a tmpfs whose mode the
# non-root user cannot re-apply, so untarring straight into it fails with
# "Cannot utime: Operation not permitted".
docker exec "$NAME" mkdir -p /work/src

tar -C "$PROJECT_DIR" \
  --exclude=.git --no-same-owner --no-same-permissions --exclude='.env' --exclude='.env.*' \
  --exclude=node_modules --exclude=.claude --exclude=.tasks \
  --exclude='./dist' \
  --exclude='*.pem' --exclude='*.key' \
  -cf - . | docker exec -i "$NAME" tar -C /work/src --no-same-owner --no-same-permissions -xf -

docker exec -e BENCH_DB="${BENCH_DB:-}" -e DEVROUTER_BENCH_DB="${DEVROUTER_BENCH_DB:-}" "$NAME" sh -c "cd /work/src && go test $(printf ' %q' "${ARGS[@]}")"
