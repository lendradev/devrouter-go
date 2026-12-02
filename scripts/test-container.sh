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

docker run -d --rm --name "$NAME" --network "$NET" \
  --user "$(id -u):$(id -g)" \
  --cap-drop=ALL --security-opt no-new-privileges --read-only \
  --memory 2g --cpus 2 --pids-limit 512 \
  --tmpfs /work:rw,exec,nosuid,nodev,size=1g,mode=1777 \
  --tmpfs /tmp:rw,noexec,nosuid,nodev,size=256m,mode=1777 \
  --tmpfs /go/pkg:rw,nosuid,nodev,size=1g,mode=1777 \
  -e HOME=/work -e GOCACHE=/work/.gocache -e GOMODCACHE=/go/pkg/mod -e GOFLAGS=-mod=mod \
  -e GOPROXY=https://proxy.golang.org,direct \
  -w /work "$IMAGE" sleep infinity >/dev/null

tar -C "$PROJECT_DIR" \
  --exclude=.git --no-same-owner --no-same-permissions --exclude='.env' --exclude='.env.*' \
  --exclude=node_modules --exclude=.claude --exclude=.tasks \
  --exclude='web/dist' --exclude=dist \
  --exclude='*.pem' --exclude='*.key' \
  -cf - . | docker exec -i "$NAME" tar -C /work --no-same-owner --no-same-permissions -xf -

docker exec "$NAME" sh -c "cd /work && go test $*"
