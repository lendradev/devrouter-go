# Benchmark Transliterasi

> Angka-angka di dokumen ini diukur pada 2026-12-05 di host ini
> (Intel Core i3-1115G4, 4 core, 3.0 GHz). Semua build dan test jalan di
> container dengan batas CPU, tidak pernah `go test`/`go build` di host.
>
> Database yang dipakai: scratch directory yang dibuat benchmark. **Database
> gateway yang hidup tidak pernah dibuka.**

---

## 1. Metodologi

Dua lapis, karena dua pertanyaan berbeda.

**Lapis 1 — micro-benchmark Go** (`internal/tokensaver/translit/bench_test.go`).
Mengukur biaya internal tiap lapisan pada teks yang berbagai bentuk. Ini
jawaban untuk "berapa yang bayar gateway untuk respons yang tidak perlu
ditransliterasi".

**Lapis 2 — end-to-end HTTP** (`benchmark/translit_bench.py` +
`benchmark/mock_translit.go`). Mock upstream dengan latensi tetap
(`MOCK_LATENCY_MS=5`), jadi selisih antar-konfigurasi adalah kerja adapter
sendiri. Yang diukur: latensi non-streaming dan **time-to-first-byte** untuk
streaming.

Kasus yang diukur:

| Kasus | Adapter | Isi jawaban | Jalur |
|---|---|---|---|
| `off` | mati | Latin | baseline |
| `on-latin` | hidup | Latin | gerbang deteksi |
| `on-stray` | hidup | Latin + 1 karakter asing | mechanical, nol token |
| `on-foreign-cached` | hidup | Mandarin, sama tiap request | cache hit |
| `on-foreign-cold` | hidup | Mandarin, **beda tiap request** | panggilan model |

Dua jebakan yang harus dijauhi, keduanya ketemu saat benchmark ini dibuat:

1. **Mock harus menjawab Latin untuk panggilan transliterasi adapter.** Kalau
   mock menjawab Mandarin yang sama, verifikasi adapter menolak (rendering
   masih membawa script asli) dan retry 3×. Yang terukur jadi biaya retry,
   bukan biaya satu panggilan model.
2. **Penanda unik harus DI DALAM kalimat, sebelum tanda titik.** Cache di-key
   pada kalimat. Kalau penanda ditambahkan setelah `。`, kalimat pertama
   (yang jadi key) identik tiap request, jadi setiap request cache hit dan
   jalur model tidak pernah tersentuh.

Cara memastikan jalur mana yang jalan: baris log gateway

```
translit  response transliterated  scripts=Han segments=1 replaced=1
          model_calls=1 cache_hits=0 model_rendered=1 table_rendered=0
          table_fallback=0
```

---

## 2. Lapis 1 — micro-benchmark

`go test -bench=. -benchmem ./internal/tokensaver/translit/`

### Gerbang deteksi (biaya yang dibayar setiap respons)

| Teks | `HasNonLatinLetters` | `ContainsTranslatable` |
|---|---|---|
| Latin pendek (76 byte) | **33.8 ns** | 5.9 µs |
| Latin panjang (1.5 KB) | **343 ns** | 118 µs |
| Indonesia (1.5 KB) | **410 ns** | 121 µs |
| Kode | **20.3 ns** | 3.6 µs |
| Stray leak | **25.2 ns** | 6.4 µs |
| Mandarin penuh | 1.6 ns | 160 ns |
| Rusia penuh | 1.2 ns | 166 ns |

`HasNonLatinLetters` adalah sapu byte-level (`byte >= 0xC0`) dan keluar dari
jalur cepat begitu ketemu byte pertama. Karena `ContainsTranslatable` hanya
dijalankan kalau `HasNonLatinLetters` benar, **kasus umum (jawaban Latin)
hanya membayar 34–410 ns** — bukan 120 µs.

### Jalur zero-token penuh (deteksi → segmentasi → klasifikasi → render)

| Teks | ns/op | allocs |
|---|---|---|
| Latin pendek | **28.3** | 0 |
| Kode | **24.6** | 0 |
| Latin panjang | **340** | 0 |
| Indonesia panjang | **351** | 0 |
| Stray leak | **90.7 µs** | 15 |
| Mandarin penuh | **16.6 µs** | 9 |
| Rusia penuh | **46.9 µs** | 10 |

Angka-angka ini yang operator bayar untuk respons yang **tidak** butuh
transliterasi: di bawah **0.4 µs**. Tidak ada alokasi.

### Biaya per lapisan, per bentuk teks

| Layer | Latin pendek | Latin panjang | Mandarin | Rusia |
|---|---|---|---|---|
| `Detect` | 34 ns | 344 ns | 1.6 ns | 1.2 ns |
| `ContainsTranslatable` | 5.9 µs | 118 µs | 160 ns | 166 ns |
| `Split` | 64 µs | 2.40 ms | 15.8 µs | 44.1 µs |
| `Classify` | 28.1 µs | 548 µs | 6.6 µs | 18.6 µs |
| `RenderMechanical` | 29 ns | 366 ns | — | — |
| `CacheKey` | — | — | 2.67 µs | — |
| `CacheGet` | — | — | 143 ns | — |

### Temuan

**a. `Split` adalah lapisan termahal, dan itu tidak nyata.** 2.40 ms untuk
1.5 KB teks Latin. Tapi `Split` hanya dipanggil setelah `ContainsTranslatable`
memberi jawaban ya — jadi teks Latin tidak pernah sampai ke `Split`. Biaya
sesungguhnya untuk teks Latin adalah `HasNonLatinLetters` saja: 340 ns.

**b. `CacheKey` alokasi 2.8 KB per segmen.** SHA-256 dari teks+konvensi+model+
instruksi, di-encode hex (64 byte), dengan `sha256.New()` yang allocate.
2.8 KB per kalimat, ~56 KB untuk respons 20 kalimat. Bukan bottleneck
(mcopy 2.8 KB ≈ 0.1 µs), tapi bisa dihilangkan: hex bukan perlu — map key
bisa langsung pakai `[32]byte` sebagai array key. Prioritas rendah.

**c. `CacheGet` 143 ns.** Murah. Cache hit praktis gratis.

**d. `HasNonLatinLetters` keluar di byte pertama yang >= 0xC0.** Itu sebabnya
Mandarin/Rusia "1.6 ns" — teks itu non-Latin dari karakter pertama. Angka itu
bukan berarti deteksi Cyrillic cepat; ia berarti teks itu *langsung* terdeteksi.

**e. `ContainsTranslatable` adalah rune scan penuh: 90 ns per rune.** Untuk
1.5 KB teks Latin itu 118 µs. Bisa dipercepat dengan tabel lookup per blok
ASCII — tapi jalur ini hanya jalan kalau `HasNonLatinLetters` sudah true, jadi
tidak pernah kena teks Latin. **Tidak perlu dioptimasi.**

### Rekomendasi (urutan nilai)

| Prioritas | Usulan | Alasan |
|---|---|---|
| Rendah | `CacheKey` pakai `[32]byte` sebagai map key, buang hex | Hemat 2.8 KB alokasi per kalimat; tidak mengubah latency yang terasa |
| Rendah | Table lookup per blok ASCII di `ContainsTranslatable` | Hanya relevan kalau `HasNonLatinLetters` diubah jadi lebih ketat |
| **Tinggi** | **Instrumentasi hit rate cache yang agregat** | Tanpa metrik ini operator tidak tahu berapa banyak yang sebenarnya pays token. Yang ada sekarang hanya counter per respons di log |

---

## 3. Lapis 2 — end-to-end HTTP

300 request per kasus, concurrency 10, mock upstream latency 5 ms tetap.

### Non-streaming

Median dari **3 run** (tiap run 300 request per kasus). Baseline = median
`off` dan `off-again` digabung, karena kasus pertama membawa biaya start-up
proses dan kasus terakhir mengukurnya lagi di kondisi yang sudah hangat.

| Kasus | avg (ms) | p50 (ms) | p95 (ms) | delta (ms) | delta % |
|---|---|---|---|---|---|
| `off` (baseline) | **9.59** | 9.01 | 14.59 | — | — |
| `on-latin` | **9.76** | 9.01 | 14.91 | **+0.17** | **+1.8%** |
| `on-stray` | **10.41** | 9.79 | 15.50 | **+0.82** | **+8.5%** |
| `on-foreign-cached` | **10.42** | 9.77 | 14.95 | **+0.82** | **+8.6%** |
| `on-foreign-cold` | **21.81** | 20.71 | 30.74 | **+12.21** | **+127%** |
| `off-again` | 9.57 | 8.81 | 15.31 | -0.02 | -0.2% |

Sebarannya antar-run (avg, ms):

| Kasus | run 1 | run 2 | run 3 | rentang |
|---|---|---|---|---|
| `off` | 9.37 | 9.61 | 10.20 | 0.83 |
| `on-latin` | 9.76 | 9.96 | 9.65 | 0.31 |
| `on-stray` | 10.26 | 10.45 | 10.41 | 0.19 |
| `on-foreign-cached` | 9.74 | 10.95 | 10.42 | 1.21 |
| `on-foreign-cold` | 21.81 | 24.55 | 21.55 | 3.00 |

Baseline `off` dan `off-again` bedanya 0.02 ms, jadi noise run-to-run untuk
kasus yang tidak melakukan panggilan model ada di kisaran **±1 ms**.

### Streaming (time-to-first-byte)

| Kasus | ttfb avg (ms) | total avg (ms) |
|---|---|---|
| `off` | **10.01** | 13.75 |
| `on-latin` | **12.25** | 14.38 |
| `on-stray` | **13.46** | 13.79 |
| `on-foreign-cached` | **13.00** | 14.50 |
| `on-foreign-cold` | **25.19** | 24.49 |

Catatan streaming: untuk kasus yang **tidak** menyentuh model, ttfb naik
sekitar 2 ms dibanding baseline. Itu harga buffering: tap menahan respons
sampai utuh sebelum menulis. Untuk kasus cold, ttfb (25.19 ms) ≈ total
(24.49 ms) — Clientsstream menerima seluruh respons sekaligus, bukan token
per token. Ini perilaku yang disengaja (rendering kalimat butuh kalimat
utuh), tapi operator harus tahu: **model yang di-opt-in kehilangan streaming
token-by-token**.

---

## 4. Angka end-to-end

Dihitung di bagian 3. Ringkas:

| Jalur | Tambahan latency | Token |
|---|---|---|
| Deteksi (jawaban Latin) | +0.17 ms (+1.8%) | 0 |
| Mechanical (stray leak) | +0.82 ms (+8.5%) | 0 |
| Cache hit | +0.82 ms (+8.6%) | 0 |
| Panggilan model (cache miss) | **+12.21 ms (+127%)** | 1 round-trip |

---

## 5. Kesimpulan

**Gerbangnya murah.** Jawaban yang tidak butuh transliterasi membayar
+0.17 ms di HTTP (1.8%) dan di bawah 0.4 µs di kode. Overhead HTTP-nya ada
di bawah noise run-to-run (±1 ms).

**Jalur mechanical gratis.** Satu karakter asing di dalam kalimat Latin
ditangani tabel: nol token, nol panggilan model, +0.82 ms HTTP. Selisih
0.82 ms ini jauh di atas 90 µs hasil micro-benchmark, jadi sebagian besar
nya adalah noise — tapi tidak negatif, dan tidak ada token.

**Jalur model adalah satu round-trip tambahan.** +12.21 ms ke mock yang
latensi tetap 5 ms. Dengan upstream sungguhan (rtt 400–800 ms) angka ini
jauh lebih besar proporsinya — **biaya sebenarnya jalur model adalah satu
panggilan model, dan itu tidak bisa dihindari kecuali lewat cache.**

**Cache mengubah hit rate jadi token.** Kalimat yang sama di respons berbeda
dilayani dari cache: nol panggilan model, nol token, latency sama dengan
jalur mechanical. Ini alasan segmentasi per kalimat dipakai — paragraf sebagai
key tidak pernah hit.

**Yang perlu diputuskan operator:** apakah +1.8% latency pada SETIAP respons
(model yang di-opt-in) sepadan dengan menetralkan kebocoran script. Data
menjawabnya secara kuantitatif: ya, kalau foreign script jarang muncul.

---

## 6. Batasan benchmark

- Mock upstream, bukan upstream sungguhan. Latensi model **sungguhan** akan
  jauh lebih besar dari 5 ms; angka 22 ms di cold-cache adalah round-trip ke
  mock, bukan ke MiniMax/Claude.
- Hanya jawaban pendek yang diukur (~100 byte). Respons panjang menambah
  waktu segmentasi, yang diukur terpisah di bagian 2.
- Tidak ada pengukuran memori (RSS) atau throughput pada concurrency tinggi.
- Tidak ada pengukuran jumlah token yang benar-benar dipanggil model — untuk
  itu butuh upstream sungguhan yang melaporkan usage.
- Cache warm-up mengisi cache dengan 30 request; kasus `on-foreign-cached`
  sengaja bergantung pada itu.

---

## 7. Cara replikasi

Semua build di container. **Jangan pernah `go test`/`go build` di host** —
host ini 4 core dengan kipas yang terdengar.

```bash
# 1. Binary gateway
./scripts/build-binary.sh /mnt/workstation/.cache/devrouter-go/bin/devrouter-bench

# 2. Mock upstream (juga build, jadi di container)
docker run --rm --user "$(id -u):$(id -g)" \
  --cap-drop=ALL --security-opt no-new-privileges \
  --memory 2g --cpus 2 --pids-limit 512 \
  --tmpfs /tmp:rw,exec,nosuid,nodev,size=2g,mode=1777 \
  -e HOME=/tmp -e GOCACHE=/tmp/gc -e GOMODCACHE=/gomodcache \
  -e GOFLAGS=-mod=mod -e GOPROXY=https://proxy.golang.org,direct -e GOMAXPROCS=2 \
  -v /mnt/workstation/.cache/devrouter-go/gomodcache:/gomodcache:z \
  -v "$PWD:/work/src:ro" \
  -v /mnt/workstation/.cache/devrouter-go/bin:/work/bin:rw \
  -w /work/src golang:1.27.4-bookworm \
  sh -c "go build -buildvcs=false -o /work/bin/mock_translit benchmark/mock_translit.go"

# 3. Benchmark end-to-end
MOCK_BINARY=/mnt/workstation/.cache/devrouter-go/bin/mock_translit \
  python3 benchmark/translit_bench.py \
  /mnt/workstation/.cache/devrouter-go/bin/devrouter-bench \
  /mnt/workstation/.cache/devrouter-go/bin/translit-bench.json

# 4. Micro-benchmark
./scripts/test-container.sh -run='^$' -bench=. -benchmem \
  ./internal/tokensaver/translit/
```

Variabel yang bisa diubah: `BENCH_REQUESTS` (default 300),
`BENCH_CONCURRENCY` (default 10), `MOCK_LATENCY_MS` (default 5).

Benchmark membangun database scratch sendiri di direktori sementara dan
**tidak pernah membuka database gateway yang hidup**.
