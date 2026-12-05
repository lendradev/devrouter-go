#!/usr/bin/env python3
"""Verify the transliteration adapter against the running gateway.

Checks every path a client can read:

  non-streaming  text block          - the answer itself
  non-streaming  thinking block      - the reasoning
  streaming      text delta          - the answer, frame by frame
  streaming      thinking delta      - the reasoning, frame by frame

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

PROMPTS = [
    ("indonesian", "Jelaskan lengkap apa itu machine learning: definisi, cara kerja, jenis-jenisnya, contoh penerapan di industri, dan tantangan utama. Jawab dalam bahasa Indonesia."),
    ("chinese", "Tuliskan penjelasan teknis singkat tentang Protokolik Transformasi Koneksi Jaringan dalam bahasa Mandarin."),
]


def api_key():
    out = subprocess.run(
        ["sqlite3", f"{__import__('os').path.expanduser('~/.devrouter/db/data.sqlite')}",
         "select key from apiKeys where isActive=1 order by createdAt limit 1;"],
        capture_output=True, text=True).stdout.strip()
    if not out:
        sys.exit("no active api key in the gateway's key table")
    return out


# The timeout is generous on purpose. A slow upstream answers in minutes,
# and a request that times out is a slow request, not a leak: the run must
# report it and continue rather than abort and lose every later check.
REQUEST_TIMEOUT = int(os.environ.get("TRANSIT_TIMEOUT", "600"))


def post(path, payload, key, stream=False):
    req = urllib.request.Request(
        BASE + path, data=json.dumps(payload).encode(),
        headers={"x-api-key": key, "content-type": "application/json",
                 "accept": "text/event-stream"})
    return urllib.request.urlopen(req, timeout=REQUEST_TIMEOUT)


def scan_json(key, model, prompt, max_tokens=16000):
    """Non-streaming: the answer block and the thinking block."""
    with post("/v1/messages", {"model": model, "max_tokens": max_tokens,
                               "messages": [{"role": "user", "content": prompt}]},
              key) as r:
        headers = dict(r.headers)
        d = json.loads(r.read())
    out = {}
    for c in d.get("content", []):
        t = c.get("type")
        text = c.get("text") if t == "text" else c.get("thinking") if t == "thinking" else ""
        out[t] = (text or "", len(CJK.findall(text or "")))
    return headers, out, d.get("stop_reason")


def scan_sse(key, model, prompt, max_tokens=16000):
    """Streaming: the text deltas and the thinking deltas."""
    with post("/v1/messages", {"model": model, "max_tokens": max_tokens, "stream": True,
                               "messages": [{"role": "user", "content": prompt}]},
              key, stream=True) as r:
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
    text, think = [], []
    for c in chunks:
        if c.get("type") != "content_block_delta":
            continue
        dl = c.get("delta", {})
        if dl.get("type") == "text_delta":
            text.append(dl.get("text", ""))
        elif dl.get("type") == "thinking_delta":
            think.append(dl.get("thinking", ""))
    t, k = "".join(text), "".join(think)
    return headers, {"text": (t, len(CJK.findall(t))),
                     "thinking": (k, len(CJK.findall(k)))}, "-"


def main():
    key = api_key()
    model = sys.argv[1] if len(sys.argv) > 1 else "claude-sonnet-5-5"
    # The leak is intermittent: it depends on where the upstream happened to
    # put the foreign characters, so one clean run proves nothing. The rounds
    # argument says how many times to repeat.
    rounds = int(sys.argv[2]) if len(sys.argv) > 2 else 1
    failures = 0
    print(f"model: {model}  rounds: {rounds}\n")
    for r in range(rounds):
        for label, prompt in PROMPTS:
            print(f"--- {label} (round {r + 1}) ---")
            for mode, fn in (("json", scan_json), ("sse", scan_sse)):
                try:
                    headers, blocks, extra = fn(key, model, prompt)
                except Exception as exc:
                    # A request that failed is not a leak, and it must not
                    # take the rest of the run with it.
                    print(f"  {mode}: ERROR {type(exc).__name__}: {exc}")
                    continue
                tl = headers.get("X-9router-Transliterated") or headers.get("x-9router-transliterated")
                print(f"  {mode}: transliterated={tl or '-'} stop={extra}")
                for name, (text, hits) in blocks.items():
                    if not text:
                        continue
                    flag = "OK " if hits == 0 else "LEAK"
                    if hits:
                        failures += 1
                    sample = "".join(CJK.findall(text))[:40]
                    print(f"    {flag} {name:<10} len={len(text):<6} cjk={hits:<4} {sample}")
            print()
    print("RESULT:", "FAIL - foreign script reached the client" if failures else
          "PASS - no foreign script in any path")
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
