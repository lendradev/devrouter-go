#!/usr/bin/env bash
# Study cases for the transliteration adapter, run against the live gateway.
#
# Each case is a shape of text an operator actually receives, and each one
# states which stage has to handle it: the mechanical tables, or the model.
# The gateway's own log says which stage ran.
set -uo pipefail

KEY="${GATEWAY_KEY:?GATEWAY_KEY must be set}"
URL="http://127.0.0.1:20130/v1/messages"

ask() {
  local model="$1" content="$2"
  curl -s --max-time 120 \
    -H "x-api-key: $KEY" \
    -H "content-type: application/json" \
    -H "anthropic-version: 2023-06-01" \
    "$URL" \
    -d "$(python3 -c "
import json,sys
print(json.dumps({'model':sys.argv[1],'max_tokens':250,'messages':[{'role':'user','content':sys.argv[2]}]}))
" "$model" "$content")"
}

# report prints the answer, the scripts the adapter saw, and whether the
# model was called.
report() {
  local label="$1" answer="$2"
  python3 - "$label" "$answer" <<'PY'
import json,re,sys
label, raw = sys.argv[1], sys.argv[2]
try:
    d = json.loads(raw)
except Exception:
    print(f"  {label}: NOT JSON: {raw[:120]}")
    sys.exit(0)
text = "".join(b.get("text","") for b in d.get("content",[]) if b.get("type")=="text")
cjk = re.findall(r"[一-鿿぀-ヿ가-힯]", text)
print(f"  {label}")
print(f"    CJK left : {len(cjk)} {cjk[:5]}")
print(f"    answer   : {text[:170]!r}")
PY
}

echo "=== STUDY 1: an Indonesian conversation (the upstream slips Chinese) ==="
for i in 1 2 3; do
  report "run $i" "$(ask claude-haiku-4-5 "Jelaskan singkat apa itu gateway AI, dalam 2 kalimat Bahasa Indonesia. #$RANDOM$i$RANDOM.")"
done

echo
echo "=== STUDY 2: a full Chinese answer (the model stage has to render it) ==="
for i in 1 2; do
  report "run $i" "$(ask claude-haiku-4-5 "Tulis satu kalimat lengkap Bahasa Mandarin tentang gateway AI. #$RANDOM$i$RANDOM.")"
done

echo
echo "=== STUDY 3: a full Russian answer (the mechanical stage handles it) ==="
for i in 1 2; do
  report "run $i" "$(ask claude-haiku-4-5 "Napishi odno predlozhenie na russkom yazyke o shlyuze II. #$RANDOM$i$RANDOM.")"
done

echo
echo "=== the gateway's own log for these runs ==="
journalctl --user -u devrouter-go.service --since "-5min" --no-pager 2>/dev/null | grep -iE "translit" | tail -12
