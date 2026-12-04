#!/usr/bin/env bash
# Build the frontend bundle into web/dist.
#
# The bundle is embedded into the Go binary, so a frontend change needs a
# rebuild before the gateway serves it.
#
# The container runs as the host's own uid and gid, so the files it writes
# into the working copy stay owned by the user. A :U or :z mount option would
# rewrite the ownership of the whole tree, which a build must not do to the
# working copy - and it breaks git along the way.
set -euo pipefail

PROJECT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WEB_DIR="$PROJECT_DIR/web"
IMAGE="oven/bun:1.4.5"
CPUS="${DEVROUTER_TEST_CPUS:-1}"

docker run --rm --name "sbx-devrouter-web-$$" --user "$(id -u):$(id -g)" \
  --cap-drop=ALL --security-opt no-new-privileges --security-opt label=disable \
  --memory 2g --cpus "$CPUS" --pids-limit 512 \
  --tmpfs /tmp:rw,exec,nosuid,nodev,size=512m,mode=1777 \
  -e HOME=/tmp -e BUN_INSTALL=/tmp/.bun \
  -v "$HOME/.bun:/opt/bun:ro" \
  -v "$WEB_DIR:/work:rw" \
  -v "$WEB_DIR/node_modules:/work/node_modules:rw" \
  -v "$WEB_DIR/dist:/work/dist:rw" \
  -w /work "$IMAGE" \
  sh -c "export PATH=/opt/bun/bin:\$PATH; bun install --frozen-lockfile && bun run build"

ls -la "$WEB_DIR/dist" | head -5
echo "built $WEB_DIR/dist"
