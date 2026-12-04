#!/usr/bin/env bash
# Build and test devrouter-go on the builder server.
#
# The host laptop is busy (load 5-7 on 4 cores), so the heavy Go build and
# test run go to the builder server, a container on the baremetal at
# 192.168.128.5. The source is streamed over SSH with tar, the same way
# scripts/test-container.sh does it locally, so no host path is writable
# from inside the build container.
#
# Usage: builder-build.sh [go test args...]
#   builder-build.sh ./internal/... -run TestFoo -v
set -euo pipefail

PROJECT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
REMOTE="${DEVROUTER_BUILDER:-builder@192.168.128.8}"
# The work dir lives on the server's disk, not /tmp: /tmp there is a 3.9G
# tmpfs, and the Go module cache plus the build cache do not fit in it
# ("no space left on device" while unzipping modules).
REMOTE_WORK="${DEVROUTER_BUILDER_WORK:-/home/builder/devrouter-build-$$}"
# The module cache persists between runs so the dependencies are downloaded
# once, not on every build.
REMOTE_MODCACHE="${DEVROUTER_BUILDER_MODCACHE:-/home/builder/devrouter-gomodcache}"
IMAGE="golang:1.27.4-alpine"

ARGS=("$@")
if [ ${#ARGS[@]} -eq 0 ]; then
  ARGS=("./...")
fi

cleanup() {
  # The module cache is NOT removed: it is the point of keeping it.
  ssh -o BatchMode=yes "$REMOTE" "rm -rf $REMOTE_WORK" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "== staging source to $REMOTE_WORK"
ssh -o BatchMode=yes "$REMOTE" "mkdir -p $REMOTE_WORK/src $REMOTE_WORK/out $REMOTE_WORK/script $REMOTE_WORK/out/gocache $REMOTE_WORK/out/gotmp $REMOTE_MODCACHE"

# The go test arguments travel as a file, not through the ssh command line:
# quoting them twice is how a "go test -run 'Foo|Bar'" turns into a syntax
# error three layers down.
printf '%s\n' "${ARGS[@]}" > /home/lendra/.claude/jobs/1fd57747/tmp/builder-args.txt

cat > /home/lendra/.claude/jobs/1fd57747/tmp/builder-run.sh <<EOF
#!/bin/sh
set -e
cd /work/src
export GOFLAGS=-mod=mod
export GOMAXPROCS=2
go build -buildvcs=false ./...
# One argument per line, read back with a plain read loop: no word splitting
# surprises, and a flag containing a space stays one argument.
set --
while IFS= read -r line; do
  [ -n "\$line" ] && set -- "\$@" "\$line"
done < /work/args.txt
go test "\$@"
EOF
chmod +x /home/lendra/.claude/jobs/1fd57747/tmp/builder-run.sh

# The same exclusions the local script uses: no .git, no secrets, no caches.
# web/dist is NOT excluded: web/embed.go embeds it with a `dist/*` pattern, and
# a build without it fails with "pattern dist/*: no matching files found".
tar -C "$PROJECT_DIR" \
  --exclude=.git --no-same-owner --no-same-permissions \
  --exclude='.env' --exclude='.env.*' \
  --exclude=node_modules --exclude=.venv --exclude=.claude --exclude=.tasks \
  --exclude='./dist' \
  --exclude='*.pem' --exclude='*.key' \
  -cf - . | ssh -o BatchMode=yes "$REMOTE" "tar -C $REMOTE_WORK/src --no-same-owner --no-same-permissions -xf -"

scp -q /home/lendra/.claude/jobs/1fd57747/tmp/builder-args.txt "$REMOTE:$REMOTE_WORK/args.txt"
scp -q /home/lendra/.claude/jobs/1fd57747/tmp/builder-run.sh "$REMOTE:$REMOTE_WORK/script/run.sh"

echo "== building + testing in a CPU-limited container"
# The Alpine image has no git and the source carries no .git, so the build
# must not try to stamp the binary with VCS info (-buildvcs=false).
#
# GOCACHE and GOTMPDIR point at the disk-backed work dir, not /tmp: the
# tmpfs is capped at 1g and a full `go build ./...` overflows it with
# "no space left on device". The disk has 419G free.
ssh -o BatchMode=yes "$REMOTE" "docker run --rm \
  --name devrouter-build-\$\$ \
  --user \"\$(id -u):\$(id -g)\" \
  --cap-drop=ALL --security-opt no-new-privileges \
  --memory 2g --cpus 2 --pids-limit 512 \
  --tmpfs /tmp:rw,exec,nosuid,nodev,size=256m,mode=1777 \
  -e HOME=/work/out -e GOCACHE=/work/out/gocache -e GOTMPDIR=/work/out/gotmp \
  -e GOMODCACHE=/gomodcache \
  -v $REMOTE_MODCACHE:/gomodcache:rw,z \
  -e GOFLAGS=-mod=mod -e GOPROXY=https://proxy.golang.org,direct \
  -e GOMAXPROCS=2 \
  -v $REMOTE_WORK/src:/work/src:rw \
  -v $REMOTE_WORK/out:/work/out:rw \
  -v $REMOTE_WORK/args.txt:/work/args.txt:ro \
  -v $REMOTE_WORK/script:/work/script:ro \
  -w /work/src $IMAGE \
  sh /work/script/run.sh"

echo "== done"
