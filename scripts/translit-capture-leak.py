#!/usr/bin/env python3
"""Capture the raw stream of a leaking response.

The verification scripts count the foreign characters but do not keep the
response, so a leak has to be reproduced to be understood. This loops the
streaming endpoint until a leak appears and writes the raw stream next to
it.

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
MODEL = os.environ.get("VERIFY_MODEL", "claude-sonnet-5-5")
ENDPOINT = os.environ.get("VERIFY_ENDPOINT", "/v1/responses")
OUT = os.environ.get("VERIFY_OUT", "/home/lendra/.claude/jobs/1fd57747/tmp/leak_capture.txt")
ROUNDS = int(os.environ.get("VERIFY_ROUNDS", "12"))

PROMPTS = [
    "Tuliskan penjelasan teknis singkat tentang Protokolik Transformasi Koneksi Jaringan dalam bahasa Mandarin.",
    "Jelaskan lengkap apa itu machine learning: definisi, cara kerja, jenis-jenisnya, contoh penerapannya, dan tantangan utamanya. Jawab dalam bahasa Indonesia.",
]


def api_key():
    out = subprocess.run(
        ["sqlite3", os.path.expanduser("~/.devrouter/db/data.sqlite"),
         "select key from apiKeys where isActive=1 order by createdAt limit 1;"],
        capture_output=True, text=True).stdout.strip()
    if not out:
        sys.exit("no active api key in the gateway's key table")
    return out


def stream_texts(raw):
    """The answer text and the reasoning text of a streamed reply."""
    answer, reasoning = [], []
    for line in raw.split("\n"):
        if not line.startswith("data: "):
            continue
        p = line[6:].strip()
        if p in ("", "[DONE]"):
            continue
        try:
            d = json.loads(p)
        except json.JSONDecodeError:
            continue
        # OpenAI Chat Completions shape.
        for ch in d.get("choices", []):
            delta = ch.get("delta", {})
            if delta.get("content"):
                answer.append(delta["content"])
            if delta.get("reasoning_content"):
                reasoning.append(delta["reasoning_content"])
        # OpenAI Responses shape.
        if d.get("type") == "response.output_text.delta":
            answer.append(d.get("delta", ""))
        if d.get("type") == "response.reasoning_summary_text.delta":
            reasoning.append(d.get("delta", ""))
    return "".join(answer), "".join(reasoning)


def main():
    key = api_key()
    for attempt in range(1, ROUNDS + 1):
        prompt = PROMPTS[(attempt - 1) % len(PROMPTS)]
        body = json.dumps({
            "model": MODEL, "max_tokens": 16000, "stream": True,
            "messages": [{"role": "user", "content": prompt}],
        }).encode()
        req = urllib.request.Request(
            BASE + ENDPOINT, data=body,
            headers={"x-api-key": key, "content-type": "application/json",
                     "accept": "text/event-stream"})
        try:
            with urllib.request.urlopen(req, timeout=600) as r:
                raw = r.read().decode("utf-8", "replace")
        except Exception as exc:
            print(f"attempt {attempt}: ERROR {type(exc).__name__}: {exc}", flush=True)
            continue
        answer, reasoning = stream_texts(raw)
        hits = len(CJK.findall(answer)) + len(CJK.findall(reasoning))
        print(f"attempt {attempt}: answer_cjk={len(CJK.findall(answer))} "
              f"reasoning_cjk={len(CJK.findall(reasoning))}", flush=True)
        if hits:
            with open(OUT, "w") as f:
                f.write(raw)
            print(f"LEAK captured, raw stream written to {OUT}", flush=True)
            print("answer sample:", "".join(CJK.findall(answer))[:60], flush=True)
            print("reasoning sample:", "".join(CJK.findall(reasoning))[:60], flush=True)
            return 1
    print("no leak in %d attempts" % ROUNDS, flush=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
