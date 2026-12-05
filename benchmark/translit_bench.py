#!/usr/bin/env python3
"""Benchmark the transliteration adapter end to end.

Four configurations are measured against the same mock upstream, so the
difference between them is the adapter's own work:

  off      the adapter is disabled: the baseline
  latin    the adapter is on and the answer is pure Latin: the gate cost
  stray    the adapter is on and the answer carries one foreign character:
           the mechanical path, zero tokens
  foreign  the adapter is on and the answer is a whole foreign sentence:
           the model path

The mock upstream sleeps a fixed MOCK_LATENCY_MS, so the upstream cost is a
constant and the difference between two runs is the adapter.

The database is built fresh in a scratch directory. The live gateway's
database is never opened.
"""
import json
import os
import shutil
import signal
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.request
from concurrent.futures import ThreadPoolExecutor

MOCK_PORT = int(os.environ.get("BENCH_MOCK_PORT", "20199"))
PROXY_PORT = int(os.environ.get("BENCH_PROXY_PORT", "20135"))
MOCK_LATENCY_MS = int(os.environ.get("MOCK_LATENCY_MS", "5"))
BINARY = sys.argv[1] if len(sys.argv) > 1 else "/tmp/devrouter-bench"
MOCK_BINARY = os.environ.get(
    "MOCK_BINARY", "/mnt/workstation/.cache/devrouter-go/bin/mock_translit"
)
REQUESTS = int(os.environ.get("BENCH_REQUESTS", "300"))
CONCURRENCY = int(os.environ.get("BENCH_CONCURRENCY", "10"))

# The transliteration model the adapter calls for the foreign case. It
# points at the same mock, so the model path costs one extra round trip
# against the mock - which is the honest number for "what does the model
# stage add".
TRANSLIT_MODEL = "mock/mock-model"


def build_db(tmpdir, adapter_on, targets):
    """Build a scratch database with the mock provider wired up."""
    db_dir = os.path.join(tmpdir, "db")
    os.makedirs(db_dir, exist_ok=True)
    db_path = os.path.join(db_dir, "data.sqlite")
    con = sqlite3.connect(db_path)
    con.executescript(
        """
    CREATE TABLE IF NOT EXISTS apiKeys (
        id TEXT PRIMARY KEY, key TEXT, name TEXT, machineId TEXT,
        isActive INTEGER DEFAULT 1, createdAt TEXT
    );
    INSERT INTO apiKeys (id, key, name, machineId, isActive, createdAt) VALUES
        ('bench-key', 'sk-benchmark-test-key', 'benchmark', 'bench', 1, datetime('now'));

    CREATE TABLE IF NOT EXISTS providerConnections (
        id TEXT PRIMARY KEY, provider TEXT, authType TEXT, name TEXT, email TEXT,
        priority INTEGER, isActive INTEGER DEFAULT 1, data TEXT,
        createdAt TEXT, updatedAt TEXT
    );
    INSERT INTO providerConnections
        (id, provider, authType, name, email, priority, isActive, data, createdAt, updatedAt)
    VALUES
        ('bench-conn', 'openai-compatible-chat-bench', 'apikey', 'mock', 'mock',
         1, 1, '{"apiKey":"sk-mock-key"}', datetime('now'), datetime('now'));

    CREATE TABLE IF NOT EXISTS providerNodes (
        id TEXT PRIMARY KEY, type TEXT, name TEXT, data TEXT,
        createdAt TEXT, updatedAt TEXT
    );
    INSERT INTO providerNodes (id, type, name, data, createdAt, updatedAt) VALUES
        ('openai-compatible-chat-bench', 'openai-compatible', 'mock-provider',
         '{"prefix":"mock","apiType":"chat","baseUrl":"http://127.0.0.1:%d"}',
         datetime('now'), datetime('now'));
    """
        % MOCK_PORT
    )
    con.executescript(
        """
    CREATE TABLE IF NOT EXISTS combos (
        id TEXT PRIMARY KEY, name TEXT, kind TEXT, models TEXT,
        createdAt TEXT, updatedAt TEXT
    );
    CREATE TABLE IF NOT EXISTS kv (
        scope TEXT NOT NULL, key TEXT NOT NULL, value TEXT NOT NULL,
        PRIMARY KEY(scope, key)
    );
    CREATE TABLE IF NOT EXISTS settings (
        id INTEGER PRIMARY KEY CHECK (id = 1), data TEXT NOT NULL
    );
    CREATE TABLE IF NOT EXISTS modelAliases (alias TEXT PRIMARY KEY, target TEXT);
    """
    )
    # The settings row holds the whole operator configuration as JSON. The
    # transliteration block is the only part this benchmark changes.
    settings = {"transliteration": {}}
    if adapter_on:
        settings["transliteration"] = {
            "enabled": True,
            "models": [TRANSLIT_MODEL],
            "targetModels": targets,
            "convention": "auto",
        }
    con.execute(
        "INSERT INTO settings (id, data) VALUES (1, ?)", (json.dumps(settings),)
    )
    con.commit()
    con.close()
    return db_path


def wait_for(url, timeout=20.0):
    start = time.time()
    while time.time() - start < timeout:
        try:
            with urllib.request.urlopen(url, timeout=0.5) as r:
                if r.status == 200:
                    return True
        except Exception:
            time.sleep(0.2)
    return False


def run_case(name, adapter_on, targets, content, unique=False):
    """Run one configuration and return its latency numbers."""
    tmpdir = tempfile.mkdtemp(prefix="translit-bench-")
    proc = None
    mock = None
    try:
        build_db(tmpdir, adapter_on, targets)
        env = dict(os.environ)
        env["MOCK_PORT"] = str(MOCK_PORT)
        env["MOCK_CONTENT"] = content
        env["MOCK_LATENCY_MS"] = str(MOCK_LATENCY_MS)
        # A unique answer makes the adapter's cache miss every time, so the
        # measurement shows the model path instead of the cache path.
        env["MOCK_UNIQUE"] = "1" if unique else "0"
        mock = subprocess.Popen(
            [MOCK_BINARY],
            env=env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        if not wait_for(f"http://127.0.0.1:{MOCK_PORT}/health"):
            raise RuntimeError("mock upstream did not start")
        penv = dict(os.environ)
        penv["PORT"] = str(PROXY_PORT)
        penv["DATA_DIR"] = tmpdir
        penv["LOG_LEVEL"] = "warn"
        proc = subprocess.Popen(
            [BINARY], env=penv, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL
        )
        if not wait_for(f"http://127.0.0.1:{PROXY_PORT}/health"):
            raise RuntimeError("proxy did not start")

        url = f"http://127.0.0.1:{PROXY_PORT}/v1/chat/completions"
        payload = json.dumps(
            {
                "model": "mock/mock-model",
                "messages": [{"role": "user", "content": "hello"}],
                "stream": False,
                "max_tokens": 10,
            }
        ).encode()
        headers = {
            "Content-Type": "application/json",
            "Authorization": "Bearer sk-benchmark-test-key",
        }

        def one():
            req = urllib.request.Request(url, data=payload, headers=headers)
            t0 = time.perf_counter()
            try:
                with urllib.request.urlopen(req, timeout=10.0) as resp:
                    body = resp.read()
                    ms = (time.perf_counter() - t0) * 1000.0
                    return True, ms, body
            except Exception:
                return False, (time.perf_counter() - t0) * 1000.0, b""

        def one_stream():
            """Streaming: measures time to FIRST byte, not total time.

            The tap buffers the whole response, so a transliterated stream
            arrives at once. The first-byte time is what a client feels.
            """
            req = urllib.request.Request(url, data=payload, headers=headers)
            t0 = time.perf_counter()
            try:
                with urllib.request.urlopen(req, timeout=10.0) as resp:
                    first = resp.read(1)
                    ttfb = (time.perf_counter() - t0) * 1000.0
                    rest = resp.read()
                    total = (time.perf_counter() - t0) * 1000.0
                    return True, ttfb, total, len(first) + len(rest)
            except Exception:
                now = (time.perf_counter() - t0) * 1000.0
                return False, now, now, 0

        # Warmup: the first request pays the lazy cache and the connection
        # setup, and it is not what the measurement is about.
        for _ in range(30):
            one()

        latencies = []
        ttfb_list = []
        ok = 0
        with ThreadPoolExecutor(max_workers=CONCURRENCY) as ex:
            for success, ms, _ in ex.map(lambda _: one(), range(REQUESTS)):
                latencies.append(ms)
                if success:
                    ok += 1
        latencies.sort()
        n = len(latencies)

        # The streaming pass. A client that streams feels the time to FIRST
        # byte, and the tap buffers the whole response, so this is where the
        # adapter's cost actually lands for a streaming client.
        stream_payload = json.dumps(
            {
                "model": "mock/mock-model",
                "messages": [{"role": "user", "content": "hello"}],
                "stream": True,
                "max_tokens": 10,
            }
        ).encode()
        stream_headers = dict(headers)
        stream_headers["Accept"] = "text/event-stream"

        def one_sse():
            req = urllib.request.Request(
                url, data=stream_payload, headers=stream_headers
            )
            t0 = time.perf_counter()
            try:
                with urllib.request.urlopen(req, timeout=10.0) as resp:
                    resp.read(1)
                    ttfb = (time.perf_counter() - t0) * 1000.0
                    resp.read()
                    total = (time.perf_counter() - t0) * 1000.0
                    return True, ttfb, total
            except Exception:
                now = (time.perf_counter() - t0) * 1000.0
                return False, now, now

        for _ in range(20):
            one_sse()
        with ThreadPoolExecutor(max_workers=CONCURRENCY) as ex:
            for success, ttfb, total in ex.map(
                lambda _: one_sse(), range(max(REQUESTS // 3, 30))
            ):
                if success:
                    ttfb_list.append((ttfb, total))
        ttfb_list.sort()
        m = len(ttfb_list)
        return {
            "case": name,
            "content": content,
            "adapter_on": adapter_on,
            "requests": n,
            "ok": ok,
            "avg": sum(latencies) / n,
            "p50": latencies[int(n * 0.50)],
            "p95": latencies[int(n * 0.95)],
            "p99": latencies[int(n * 0.99)],
            "max": latencies[-1],
            "rps": n / (sum(latencies) / 1000.0) if sum(latencies) else 0,
            "stream_ttfb_avg": sum(t for t, _ in ttfb_list) / m if m else 0,
            "stream_total_avg": sum(x for _, x in ttfb_list) / m if m else 0,
            "stream_ttfb_p95": ttfb_list[int(m * 0.95)][0] if m else 0,
            "stream_samples": m,
        }
    finally:
        for p in (proc, mock):
            if p:
                p.send_signal(signal.SIGTERM)
                try:
                    p.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    p.kill()
        shutil.rmtree(tmpdir, ignore_errors=True)
        time.sleep(0.5)


def main():
    cases = [
        # The baseline: the adapter off. Everything else is measured against
        # this one.
        ("off", False, [], "latin", False),
        # The adapter on, but the answer needs nothing: the gate cost.
        ("on-latin", True, ["mock/mock-model"], "latin", False),
        # One foreign character inside a Latin sentence: the mechanical path.
        ("on-stray", True, ["mock/mock-model"], "stray", False),
        # A whole foreign sentence, the same one every time: the cache path.
        # The warmup fills the cache, so every measured request is a hit.
        ("on-foreign-cached", True, ["mock/mock-model"], "foreign", False),
        # A whole foreign sentence that is different every time: the model
        # path, with the cache missing on every request.
        ("on-foreign-cold", True, ["mock/mock-model"], "foreign", True),
        # The baseline again, at the end. The first case carries the process
        # start-up cost, so a baseline measured only there is unfair to
        # every case that follows it. This second reading is the one to
        # compare against.
        ("off-again", False, [], "latin", False),
    ]
    results = []
    for name, on, targets, content, unique in cases:
        print(f"running {name} ...", flush=True)
        r = run_case(name, on, targets, content, unique)
        results.append(r)
        print(
            f"  {r['case']:<10} avg={r['avg']:7.2f}ms  p50={r['p50']:7.2f}ms  "
            f"p95={r['p95']:7.2f}ms  p99={r['p99']:7.2f}ms  ok={r['ok']}/{r['requests']}",
            flush=True,
        )

    baseline = results[0]["avg"]
    print()
    print(f"{'case':<12} {'avg (ms)':>10} {'delta (ms)':>11} {'delta %':>9}")
    print("-" * 46)
    for r in results:
        d = r["avg"] - baseline
        pct = (d / baseline) * 100 if baseline else 0
        print(f"{r['case']:<12} {r['avg']:>10.2f} {d:>11.2f} {pct:>8.1f}%")

    out = sys.argv[2] if len(sys.argv) > 2 else None
    if out:
        with open(out, "w") as f:
            json.dump(results, f, indent=2)
        print(f"\nwrote {out}")


if __name__ == "__main__":
    main()
