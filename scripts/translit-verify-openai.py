#!/usr/bin/env python3
"""Verify the transliteration adapter on the OpenAI wire formats.

The Anthropic Messages path is covered by scripts/translit-verify.py. This
one covers the other two the gateway serves:

  /v1/chat/completions   the OpenAI Chat Completions shape
  /v1/responses          the OpenAI Responses shape

Both are checked in streaming and non-streaming mode, and the reasoning
fields are counted separately from the answer: the reasoning is model
output a client can display, so a foreign character there is a leak too.

The API key is read from the gateway's own key table at run time. It is
never written into this script and never printed.
"""
import json
import os
import re
import subprocess
import sys
import urllib.request

CJK = re.compile(r"[一-鿿㐀-䶿぀-ヿ가-힯]")
BASE = os.environ.get("TRANSIT_BASE_URL", "http://127.0.0.1:20130")

# A slow upstream answers in minutes. A request that times out is a slow
# request, not a leak: the run reports it and continues.
REQUEST_TIMEOUT = int(os.environ.get("TRANSIT_TIMEOUT", "600"))
MODEL = sys.argv[1] if len(sys.argv) > 1 else "claude-sonnet-5-5"
ROUNDS = int(sys.argv[2]) if len(sys.argv) > 2 else 2

PROMPTS = [
    ("indonesian", "Jelaskan singkat apa itu machine learning, jenis-jenisnya, dan contoh penerapannya. Jawab dalam bahasa Indonesia."),
    ("chinese", "Tuliskan penjelasan teknis singkat tentang Protokolik Transformasi Koneksi Jaringan dalam bahasa Mandarin."),
]


def api_key():
    import os
    out = subprocess.run(
        ["sqlite3", os.path.expanduser("~/.devrouter/db/data.sqlite"),
         "select key from apiKeys where isActive=1 order by createdAt limit 1;"],
        capture_output=True, text=True).stdout.strip()
    if not out:
        sys.exit("no active api key in the gateway's key table")
    return out


def walk_strings(v, out):
    if isinstance(v, str):
        out.append(v)
    elif isinstance(v, dict):
        for k in sorted(v):
            walk_strings(v[k], out)
    elif isinstance(v, list):
        for i in v:
            walk_strings(i, out)


def scan_json(path, payload, key):
    req = urllib.request.Request(
        BASE + path, data=json.dumps(payload).encode(),
        headers={"x-api-key": key, "content-type": "application/json"})
    with urllib.request.urlopen(req, timeout=REQUEST_TIMEOUT) as r:
        headers = dict(r.headers)
        doc = json.loads(r.read())
    answer, reasoning = [], []
    for c in doc.get("choices", []):
        msg = c.get("message", {})
        walk_strings(msg.get("content"), answer)
        walk_strings(msg.get("reasoning_content"), reasoning)
        walk_strings(msg.get("reasoning"), reasoning)
    if path.endswith("/responses"):
        answer, reasoning = [], []
        for item in doc.get("output", []):
            for c in item.get("content", []) if isinstance(item.get("content"), list) else []:
                walk_strings(c.get("text"), answer)
        for item in doc.get("output", []):
            walk_strings(item.get("summary"), reasoning)
            for s in (item.get("summary") or []) if isinstance(item.get("summary"), list) else []:
                walk_strings(s.get("text"), reasoning)
    a = "".join(answer)
    rsn = "".join(reasoning)
    return headers, {"answer": (a, len(CJK.findall(a))),
                     "reasoning": (rsn, len(CJK.findall(rsn)))}


def scan_sse(path, payload, key):
    req = urllib.request.Request(
        BASE + path, data=json.dumps(payload).encode(),
        headers={"x-api-key": key, "content-type": "application/json",
                 "accept": "text/event-stream"})
    with urllib.request.urlopen(req, timeout=REQUEST_TIMEOUT) as r:
        headers = dict(r.headers)
        chunks = []
        for raw in r:
            line = raw.decode("utf-8", "replace").strip()
            if not line.startswith("data: "):
                continue
            p = line[6:].strip()
            if p in ("", "[DONE]"):
                continue
            try:
                chunks.append(json.loads(p))
            except json.JSONDecodeError:
                pass
    answer, reasoning = [], []
    for c in chunks:
        d = c.get("choices", [{}])[0] if c.get("choices") else {}
        delta = d.get("delta", {})
        walk_strings(delta.get("content"), answer)
        walk_strings(delta.get("reasoning_content"), reasoning)
        walk_strings(delta.get("reasoning"), reasoning)
        if c.get("type") in ("response.output_text.delta",):
            walk_strings(c.get("delta"), answer)
        if c.get("type") in ("response.reasoning_summary_text.delta",):
            walk_strings(c.get("delta"), reasoning)
    a = "".join(answer)
    rsn = "".join(reasoning)
    return headers, {"answer": (a, len(CJK.findall(a))),
                     "reasoning": (rsn, len(CJK.findall(rsn)))}


def main():
    key = api_key()
    failures = 0
    print(f"model: {MODEL}  rounds: {ROUNDS}\n")
    for rnd in range(ROUNDS):
        for label, prompt in PROMPTS:
            for path, extra in (("/v1/chat/completions", {}),
                                ("/v1/responses", {})):
                for mode, fn in (("json", scan_json), ("sse", scan_sse)):
                    payload = {"model": MODEL, "max_tokens": 16000,
                               "messages": [{"role": "user", "content": prompt}]}
                    payload.update(extra)
                    if mode == "sse":
                        payload["stream"] = True
                    try:
                        headers, blocks = fn(path, payload, key)
                    except Exception as exc:
                        print(f"  {path} {mode}: ERROR {exc}")
                        failures += 1
                        continue
                    tl = headers.get("X-9router-Transliterated") or headers.get("x-9router-transliterated")
                    print(f"--- {label} {path} {mode} (round {rnd + 1}) transliterated={tl or '-'}")
                    for name, (text, hits) in blocks.items():
                        if not text:
                            continue
                        if hits:
                            failures += 1
                        sample = "".join(CJK.findall(text))[:40]
                        print(f"    {'OK ' if not hits else 'LEAK'} {name:<10} len={len(text):<6} cjk={hits:<4} {sample}")
    print()
    print("RESULT:", "FAIL - foreign script reached the client" if failures else
          "PASS - no foreign script in any path")
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
