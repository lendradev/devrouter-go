#!/usr/bin/env bash
# Build the devrouter-go binary in a CPU-limited container.
#
# The host laptop is a four-core box with an audible fan, so the build runs
# inside a container capped at one CPU with GOMAXPROCS matching it: a cgroup
# quota alone does not stop the Go toolchain from starting one compiler per
# core, and that fan-out is what makes the machine loud.
#
# The source is mounted read-only and the binary is written to the out dir,
# so the container cannot touch anything but its output.
#
# Usage: scripts/build-binary.sh [output path]
#   scripts/build-binary.sh ~/.local/bin/devrouter-go
set -euo pipefail

PROJECT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${1:-$PROJECT_DIR/bin/devrouter-go}"
CPUS="${DEVROUTER_TEST_CPUS:-1}"
IMAGE="golang:1.27.4-bookworm"
MODCACHE="${DEVROUTER_GOMODCACHE:-/mnt/workstation/.cache/devrouter-go/gomodcache}"
VERSION="${DEVROUTER_VERSION:-$(grep -o '"latestVersion": *"[^"]*"' "$PROJECT_DIR/version.json" 2>/dev/null | cut -d'"' -f4)}"
VERSION="${VERSION:-2.0.0}"

mkdir -p "$(dirname "$OUT")" "$MODCACHE"

docker run --rm --name "sbx-devrouter-bin-$$" --user "$(id -u):$(id -g)" \
  --cap-drop=ALL --security-opt no-new-privileges \
  --memory 2g --cpus "$CPUS" --pids-limit 512 \
  --tmpfs /tmp:rw,exec,nosuid,nodev,size=1g,mode=1777 \
  -e HOME=/tmp -e GOCACHE=/tmp/gc -e GOMODCACHE=/gomodcache \
  -e GOFLAGS=-mod=mod -e GOPROXY=https://proxy.golang.org,direct \
  -e GOMAXPROCS="$CPUS" \
  -v "$MODCACHE:/gomodcache:z" \
  -v "$PROJECT_DIR:/work/src:ro" \
  -v "$(dirname "$OUT"):/work/out:rw" \
  -w /work/src "$IMAGE" \
  sh -c "go build -buildvcs=false -ldflags='-s -w -X 9router/proxy/internal/updater.CurrentVersion=$VERSION' -o /work/out/$(basename "$OUT") ./cmd/devrouter-go/"

ls -la "$OUT"
echo "built $OUT (version $VERSION)"
