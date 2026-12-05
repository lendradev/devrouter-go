#!/usr/bin/env bash
# Run an isolated devrouter-go for transliteration testing.
#
# The live gateway is left alone: its database is copied to a scratch
# directory, the copy runs on another port with the same API key, and the
# scratch directory is removed when the run ends. The live instance is
# never touched, so a test can switch the adapter on and off freely.
#
# Usage:
#   scripts/translit-lab.sh up            # start the isolated instance
#   scripts/translit-lab.sh down          # stop it and delete the scratch dir
#   scripts/translit-lab.sh test [args]   # run a command against it
#   scripts/translit-lab.sh shell         # a shell with the env set
#
# The isolated instance listens on LAB_PORT (default 20131) and keeps its
# state in LAB_DIR (default /tmp/devrouter-lab).
set -euo pipefail

PROJECT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LAB_PORT="${LAB_PORT:-20131}"
LAB_DIR="${LAB_DIR:-/tmp/devrouter-lab}"
LAB_BINARY="${LAB_BINARY:-$LAB_DIR/devrouter-go}"
SOURCE_DB="${SOURCE_DB:-$HOME/.devrouter/db/data.sqlite}"
LAB_URL="http://127.0.0.1:$LAB_PORT"
# The key comes from the environment. It is never written into a file
# in the repository: a key in a script is a key in the git history.
LAB_KEY="${LAB_KEY:?LAB_KEY must be set in the environment}"

# The database is copied, never linked: the isolated instance writes to it
# and a link would take the live database with it.
copy_db() {
  # The scratch directory is emptied, not removed: the binary lives in it
  # and building it again costs minutes. The old entries go first, then the
  # directories are made - clearing after making them would take the fresh
  # ones with them.
  for entry in "$LAB_DIR"/* "$LAB_DIR"/.[!.]*; do
    [ -e "$entry" ] || continue
    [ "$(basename "$entry")" = "devrouter-go" ] && continue
    rm -rf "$entry"
  done
  mkdir -p "$LAB_DIR/db" "$LAB_DIR/logs" "$LAB_DIR/auth"
  cp "$SOURCE_DB" "$LAB_DIR/db/data.sqlite"
  # The WAL and the shared-memory file belong to the copy as well: a
  # database restored without them comes back with the last transactions
  # missing.
  for extra in "$SOURCE_DB-wal" "$SOURCE_DB-shm"; do
    if [ -f "$extra" ]; then
      cp "$extra" "$LAB_DIR/db/"
    fi
  done
}

# The isolated instance needs the same secrets the live one has, otherwise
# it cannot reach any provider.
copy_secrets() {
  # The cli-secret and the machine-id are what the CLI token is derived
  # from, so the isolated instance accepts the same token as the live one.
  if [ -f "$HOME/.devrouter/auth/cli-secret" ]; then
    cp "$HOME/.devrouter/auth/cli-secret" "$LAB_DIR/auth/cli-secret"
  fi
  if [ -f "$HOME/.devrouter/machine-id" ]; then
    cp "$HOME/.devrouter/machine-id" "$LAB_DIR/machine-id"
  fi
  if [ -f "$HOME/.devrouter/jwt-secret" ]; then
    cp "$HOME/.devrouter/jwt-secret" "$LAB_DIR/jwt-secret"
  fi
  # The provider keys live in the database, which is already copied. The
  # environment file carries the rest of the configuration.
  if [ -f "$HOME/.devrouter/.env" ]; then
    cp "$HOME/.devrouter/.env" "$LAB_DIR/.env"
  fi
}

start() {
  if [ ! -x "$LAB_BINARY" ]; then
    echo "no lab binary at $LAB_BINARY - build it first:" >&2
    echo "  ./scripts/build-binary.sh $LAB_BINARY" >&2
    exit 1
  fi
  # The binary survives: only the state is reset.
  KEEP_BINARY=1 stop || true
  copy_db
  copy_secrets
  DATA_DIR="$LAB_DIR" PORT="$LAB_PORT" \
    nohup "$LAB_BINARY" serve >"$LAB_DIR/logs/lab.log" 2>&1 &
  echo $! > "$LAB_DIR/lab.pid"
  for _ in $(seq 1 40); do
    if curl -s -o /dev/null --max-time 2 "$LAB_URL/"; then
      echo "lab up on $LAB_URL (pid $(cat "$LAB_DIR/lab.pid"))"
      return 0
    fi
    sleep 0.5
  done
  echo "the lab did not come up; log:" >&2
  tail -20 "$LAB_DIR/logs/lab.log" >&2
  exit 1
}

# stop halts the instance and removes the scratch directory. The binary is
# kept unless KEEP_BINARY is set, because building it again costs minutes
# and it is the one file in the scratch directory that is not state.
stop() {
  if [ -f "$LAB_DIR/lab.pid" ]; then
    kill "$(cat "$LAB_DIR/lab.pid")" 2>/dev/null || true
    rm -f "$LAB_DIR/lab.pid"
  fi
  if [ "${KEEP_BINARY:-}" = "1" ]; then
    # The binary is the one file worth keeping: building it again costs
    # minutes and it is not state.
    for entry in "$LAB_DIR"/* "$LAB_DIR"/.[!.]*; do
      [ -e "$entry" ] || continue
      if [ "$(basename "$entry")" = "devrouter-go" ]; then
        continue
      fi
      rm -rf "$entry"
    done
    echo "lab stopped, scratch state removed (binary kept)"
    return 0
  fi
  # The scratch directory goes with it: the database copy must not outlive
  # the run that made it.
  rm -rf "$LAB_DIR"
  echo "lab stopped, scratch directory removed"
}

case "${1:-}" in
  up) start ;;
  down) stop ;;
  build) "$PROJECT_DIR/scripts/build-binary.sh" "$LAB_BINARY" ;;
  # enable turns the transliteration adapter on in the LAB database only.
  # The live gateway's database is never touched by this script: the lab
  # runs on its own copy in its own scratch directory.
  enable)
    shift
    pool="${1:-wildyai/minimax-m2.7}"
    targets="${2:-claude-haiku-4-5,claude-sonnet-5-5}"
    python3 - "$LAB_DIR/db/data.sqlite" "$pool" "$targets" <<'PY'
import json,sqlite3,sys
db,pool,targets=sys.argv[1],sys.argv[2],sys.argv[3]
con=sqlite3.connect(db)
row=con.execute("select data from settings where id=1").fetchone()
data=json.loads(row[0]) if row else {}
data["transliteration"]={
    "enabled": True,
    "models": pool.split(","),
    "targetCombos": targets.split(","),
    "targetModels": [],
    "convention": "auto",
    "roundRobin": True,
}
con.execute("insert or replace into settings (id, data) values (1, ?)", (json.dumps(data),))
con.commit()
print("transliteration enabled in the lab database:", json.dumps(data["transliteration"]))
PY
    ;;
  # verify runs the study-case check against the lab instance.
  verify)
    shift
    rounds="${1:-1}"
    TRANSIT_BASE_URL="$LAB_URL" python3 "$PROJECT_DIR/scripts/translit-verify.py" claude-sonnet-5-5 "$rounds"
    TRANSIT_BASE_URL="$LAB_URL" python3 "$PROJECT_DIR/scripts/translit-verify-openai.py" claude-sonnet-5-5 "$rounds"
    ;;
  test)
    shift
    body=$(python3 -c "
import json,sys
print(json.dumps({'model':'claude-haiku-4-5','max_tokens':250,'messages':[{'role':'user','content':sys.argv[1]}]}))
" "${1:-hi}")
    curl -s -o /dev/null -w "HTTP %{http_code}\n" \
      -H "x-api-key: $LAB_KEY" -H "content-type: application/json" \
      "$LAB_URL/v1/messages" -d "$body"
    ;;
  shell)
    DATA_DIR="$LAB_DIR" PORT="$LAB_PORT" LAB_URL="$LAB_URL" LAB_KEY="$LAB_KEY" bash
    ;;
  *)
    echo "usage: $0 {up|down|build|enable [pool] [targets]|verify [rounds]|test|shell}" >&2
    exit 1
    ;;
esac
