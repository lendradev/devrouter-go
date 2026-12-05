# Studi Kasus Transliterasi

> Adapter transliterasi di devrouter-go: mengubah huruf non-Latin pada output AI
> menjadi huruf Latin **tanpa mengubah makna**. Bukan translate bahasa.
> Sumber kebenaran implementasi: `internal/tokensaver/translit/` dan
> `internal/handlers/chat/transliterate_*.go`. Studi kasusnya ada di
> `internal/handlers/chat/transliterate_study_test.go`.

---

## 1. Ringkasan

Model upstream kadang slipped ke huruf Mandarin, Cyrillic, atau Arab di tengah
jawaban Bahasa Indonesia. Isi kalimatnya benar, tapi hurufnya tidak bisa dibaca
pembaca.

Transliterasi di gateway ini **mengubah hurufnya saja**. Kata, urutan kata, dan
maknanya tetap. Contoh: `前面的调用链断了` -> `qian mian de diao yong lian duan le`.
Bukan "rantai panggilan di depan terputus" — itu translate.

Yang dilindungi: **code block, identifier, log line, dan structured data tidak
pernah disentuh.** Byte-nya harus identik.

---

## 2. Arsitektur lapisan

Setiap respons AI melewati pipeline ini, berurutan, dan berhenti di lapisan
paling awal yang bisa menjawab:

| Lapisan | Fungsi | File | Biaya token |
|---|---|---|---|
| DETECT | Sapu karakter non-Latin. Kalau nol, respons selesai. | `scripts.go` | 0 |
| SEGMENT | Potong jadi blok (code fence utuh), lalu jadi **kalimat**. | `segment.go`, `sentence.go` | 0 |
| GLOSSARY | Frasa operator diganti, tanpa panggilan model. | `glossary.go` | 0 |
| CACHE | Dicek **sebelum** panggilan model apa pun. | `cache.go` | 0 |
| MODEL | Panggilan model hanya untuk yang tidak di-cache. | `transliterate_model.go` | token |
| FALLBACK | Kalau model gagal/degenerate, tabel yang menjawab. | `romanize.go` | 0 |

Kunci property: **cache dicek sebelum model, selalu.** Itu yang bikin kalimat
yang sama dibayar sekali, selamanya.

---

## 3. Kapan mechanical, kapan LLM

Kasus yang mechanical tangan (`RendersCleanly` -> `RenderMechanical`):

- **Stray leak**: 1-2 karakter asing di dalam kalimat Latin. Contoh: kalimat
  Indonesia yang berakhir `...model AI器`.
- Komis ratio non-Latin di bawah `MechanicalRatioThreshold` (0.15).

Kasus yang LLM tangan:

- **Kalimat utuh dalam bahasa lain** — Rusia, Arab, Mandarin, Jepang, Greek.
  Render mechanical-nya jadi deretan silabel tanpa batas kata. Hanya model
  yang bisa menyusun ulang kata-katanya.

Kenapa bukan sebaliknya: model yang diminta "reproduksi kalimat ini" kadang
menulis ulang bagian Latin di sekitar karakter asing itu juga. Persis
`TestTranslitStudyMechanicKeepsLatinExact` yang menangkap hal ini — tabel
meninggalkan byte Latin utuh, model tidak.

> Catatan: `RendersCleanly` sengaja mengembalikan `false` untuk kalimat utuh
> dalam bahasa lain, walaupun bahasa itu memisahkan kata
> dengan spasi. Render mechanical-nya tetap terbaca, tapi bukan natural.

---

## 4. Cache per kalimat

Key cache: `CacheKey(text, convention, model, instruction)`.

- `text` — **kalimat**, bukan paragraf. Paragraf bukan unit yang mengulang;
  kalimat yang sama di paragraf berbeda adalah key berbeda, jadi dibayar ulang.
- `convention` — konvensi romanisasi (`auto`, `pinyin`, `bgn`, `ala-lc`).
- `model` — model pool yang menghasilkan rendering. Rendering dari model A
  tidak boleh dilayani untuk request yang akan memakai model B.
- `instruction` — instruksi custom operator. Instruksi beda = key beda.

Ukuran unit: `MinSentenceLength = 40`, `MaxSentenceLength = 600`.

Aturan pemenggalan kalimat yang diuji:

| Kasus | Perilaku | Sumber |
|---|---|---|
| Titik + huruf (angka, `e.g.`) | bukan akhir kalimat | `endsSentence` |
| Titik + spasi | akhir kalimat, **kecuali** abbreviation bertitik | `endsSentence` |
| Fragmen tanpa tanda baca | digabung dengan kalimat berikutnya | `mergeShortSentences` |
| Kalimat lengkap pendek (`Ya.`) | berdiri sendiri | `mergeShortSentences` |

Offset hasil potong **eksak**: `text[seg.Start:seg.End] == seg.Text`. Kalau
tidak, replacement akan menelan spasi antar kalimat atau karakter pertama
blok berikutnya.

---

## 5. Tabel studi kasus

Semua ada di `internal/handlers/chat/transliterate_study_test.go`.

| Test | Skenario | Tahap | Yang diharapkan |
|---|---|---|---|
| `TestTranslitStudyMechanicalCases` | 1 karakter Mandarin nyasar di kalimat Indonesia | mechanical | teks Latin utuh, karakter asing hilang |
| `TestTranslitStudyMechanicalCases` | koma Mandarin `、` di kalimat Inggris | mechanical | `、` hilang, "routes requests"+"caches them" utuh |
| `TestTranslitStudyModelCases` | kalimat Rusia | model | `RendersCleanly` = false (tidak bisa mechanical) |
| `TestTranslitStudyModelCases` | kalimat Arab | model | idem |
| `TestTranslitStudyModelCases` | kalimat Greek | model | idem |
| `TestTranslitStudyModelCases` | kalimat Mandarin | model | idem |
| `TestTranslitStudyModelCases` | kalimat Jepang | model | idem |
| `TestTranslitStudyMechanicKeepsLatinExact` | mechanical di kalimat campuran | mechanical | prefiks Latin identik byte per byte |
| `TestTranslitStudyCacheHitSkipsTheModel` | segmen mechanical | mechanical | `calls=0`, `hits=0` |
| `TestTranslitStudyCacheHitSkipsTheModel` | segmen cached | cache | `calls=0`, `hits=1`, rendering dari cache |
| `TestTranslitStudyEchoedAnswerIsRefused` | model mengulang request | guard | jawaban ditolak, tidak sampai ke client |
| `TestTranslitStudyRequestBodyCarriesTheDraft` | isi request ke model | model | original + draft mechanical ada, system prompt melarang translate |
| `TestTranslitStudySplitAnswer` | jawaban model ter-number / tidak | model | dipecah jadi 2 blok, dengan/tanpa nomor |
| `TestTranslitStudyJSONShape` | bentuk segmen | — | field `Translatable` masih ada |
| `TestTranslitStudySentenceSegments` | 2 kalimat Rusia | segmentasi | 2 segmen, offset eksak |
| `TestTranslitStudyAbbreviationDoesNotSplit` | "e.g." di tengah kalimat | segmentasi | 2 segmen, "e.g." stays in first |
| `TestTranslitStudyFragmentIsMerged` | baris terpotong tanpa titik | segmentasi | 1 segmen |
| `TestTranslitStudyShortCompleteSentenceStandsAlone` | "Ya." lalu kalimat panjang | segmentasi | 2 segmen, "Ya." berdiri sendiri |

Test lain di `internal/tokensaver/translit/translit_test.go` menutup tabel
romanisasi per skrip (Han pinyin, Cyrillic, Arab, Hebrew, Greek, Devanagari,
Thai, Georgian, Armenian) dan deteksi prose vs code vs identifier.

---

## 6. Batasan yang diketahui

- **Render mechanical kalimat utuh** terbaca tapi tidak natural. Kalau pool
  model mati, itu yang sampai ke client (counter `table_fallback` di log).
- **Perkiraan batas kata** pada script tanpa spasi masih salah di beberapa kata
  - Ini yang diurus model stage.
- **Bahasa Arab/Hebrew** arah tulisan tidak diurus; hanya harfiahnya.
- **Tone mark** tidak dipertahankan di Hanyu Pinyin Mandarin (konvensi default
  `auto` memakai pinyin tanpa tone).
- Output model yang **degenerate** (ulangan, mis. "IFEFEIFE...") ditolak lewat
  `DegenerateOutput` dan segment-nya di-retry; kalau gagal semua, tabel yang
  menjawab.
- Jawaban model yang **mengulang request** (bawa tag `<original>`/`<romanized>`
  atau format lama `SOURCE:`/`DRAFT:`) ditolak lewat
  `translitAnswerEchoedRequest`.

---

## 6a. Lima kebocoran yang ditemukan lewat live test

Kelima bug ini tidak terlihat dari unit test. Semuanya ketemu waktu
adapter diuji terhadap gateway yang **berjalan**, dengan prompt yang
memang memicu upstream keluar dari Latin script.

| # | Gejala | Akar masalah | Perbaikan |
|---|---|---|---|
| 1 | Kalimat yang melintasi dua frame SSE muncul dua kali: sekali sebagai rendering, sekali sebagai script asli | `ApplyRange` melewati replacement yang dimulai sebelum range, tapi tetap menyalin byte asli span itu ke frame berikutnya | Span yang sudah dirender tidak disalin lagi ke range berikutnya |
| 2 | Blok `thinking` / `reasoning_content` sampai ke client apa adanya | Field reasoning tidak ada di daftar text carrier, jadi tidak pernah dikumpulkan | Field reasoning dikumpulkan; thinking yang dirender kehilangan signature-nya (signature menutupi teks asli, jadi tidak berlaku lagi) |
| 3 | Paragraf Mandarin diklasifikasi `identifier` lalu **di-skip utuh** | `looksLikeProse` menghitung field Mandarin sebagai bukan kata: `、` (U+3001) dan `。` (U+3002) itu kategori Unicode `Po`, jadi pola "run of letters" menolaknya. Rasio kata jatuh, dan satu token path-like (`TCP/UDP`) membuat paragraf itu identifier | Field yang membawa huruf dari script tak terbaca dihitung sebagai kata; gate-nya berubah dari "apakah ini prose" menjadi "apakah segmen ini boleh dirender" |
| 4 | Jawaban dari **semantic cache** sampai ke client apa adanya | Lookup cache ada di awal handler, sebelum tap dipasang. Cache hit menulis body langsung ke client | Tap dipasang sebelum body cache ditulis |
| 5 | Jawaban Mandarin di dalam ```text fence sampai ke client apa adanya | `Classify` menganggap setiap fence sebagai kode, dan kode tidak pernah disentuh | Fence yang menamai bahasa program tetap kode; fence yang menamai teks atau data jadi prose dan dirender |
| 6 | Jawaban Mandarin bocor di jalur streaming Responses | Stream Responses mengirim jawabannya dua kali: sekali sebagai delta, sekali sebagai event "done" yang membawa seluruh jawaban. Keduanya dikoleksi, jadi jawabannya terhitung dua kali dan semua offset setelah delta bergeser — rendering ditulis terhadap offset yang salah, dan script aslinya selamat di respons | Event yang mengulang teks yang sudah dikirim stream tidak lagi dikoleksi sebagai teks baru |

Bug #4 paling berbahaya: cache-nya persisten, jadi entry yang disimpan
sebelum adapter dinyalakan terus melayani body yang tidak dirender. Dan
cache miss (prompt unik) tidak bocor — jadi leak-nya intermiten dan
mirip bug rendering.

Bug #5 punya bentuk yang sama: model yang dijawab dalam bahasa Mandarin
menaruh jawabannya di dalam fence, dan fence selalu berarti "kode" bagi
klasifier.

Bug #6 paling senyap: leak-nya muncul **satu dari dua belas** request, dan
semua segmen yang dirender terlihat benar. Yang salah bukan render-nya tapi
**offset**-nya: teks yang diulang membuat hitungan byte bergeser, jadi
rendering ditulis di tempat yang salah dan script aslinya tetap di
respons.

**Cara membedakannya:** kalau setiap segmen yang dirender benar tapi
byte-nya tetap sampai ke client, yang salah bukan render-nya tapi
jalur mana yang melayani respons. Cek log: `semantic cache hit` +
durasi submilidetik = respons tidak pernah lewat renderer.

### Fence: kode atau teks?

Aturan yang dipakai sekarang:

| Label fence | Dianggap | Contoh |
|---|---|---|
| Bahasa program | kode, tidak disentuh | `go`, `rust`, `python`, `js`, `ts`, `java`, `c#`, `cpp`, `sql` |
| Format data | kode, tidak disentuh | `yaml`, `json`, `toml`, `csv`, `diff` — program membacanya, jadi nilainya bagian dari program |
| Teks | teks, dirender | `text`, `plaintext`, `console`, `markdown`, `log` |
| Tidak dikenal | teks, dirender | `foobar`, `mystery` — lebih aman merender blok yang tak terbaca daripada membekukan program |
| Tanpa label | decided by isi | ada tanda kode = kode; tidak ada = rasio script asing |

Daftar bahasa program diambil dari highlight.js, Linguist, dan Pygments,
dengan alias yang benar-benar dipakai orang (`js`, `ts`, `py`, `rb`, `rs`,
`sh`, `yml`, `golang`, `c++`, `cs`, `kt`, `ps1`). Bahasa yang sering muncul
di survei (JavaScript, Python, TypeScript, Go, Java, C#, C, C++, Rust,
Kotlin, Ruby, PHP, Shell) diletakkan pertama.

**Query `sql` adalah kode, file `yaml` adalah data.** Alasannya konkret: query
itu dijalankan, jadi string Mandarin di dalamnya bagian dari statement yang
akan dieksekusi; file YAML dibaca, jadi nilainya konten yang dilihat user.

Fence **tanpa label** diputuskan oleh isi, bukan rasio saja. Program
membawa tanda kode (kurung kurawal, titik koma, keyword) dan jawaban tidak.
Rasio saja tidak bisa membedakan keduanya: program yang string-nya semua
Mandarin melewati ambang mana pun yang dilewati jawaban Mandarin. Yang
diperiksa lebih dulu adalah tanda kodenya; rasio hanya dipakai kalau tidak
ada tanda kode sama sekali.

Trade-off yang diketahui: fence **tanpa label** tanpa tanda kode, dengan > 40%
script asing, dianggap teks dan dirender. Kalau program asli seperti itu
diubah, nilainya berbeda — tapi programnya tetap jalan, dan program tanpa
tanda kode yang 40%-nya Mandarin adalah kode yang jarang ada.

---

## 7. Cara menguji manual

> **Database asli devrouter tidak boleh disentuh.** Selalu pakai lab terisolasi.

```bash
# 1. Build binary lab
LAB_KEY=<api-key> ./scripts/translit-lab.sh build

# 2. Nyalakan instance terisolasi (copy DB ke /tmp, port 20131)
LAB_KEY=<api-key> ./scripts/translit-lab.sh up

# 3. Nyalakan adapter di DB LAB saja (DB live tidak tersentuh)
LAB_KEY=<api-key> ./scripts/translit-lab.sh enable "<pool>" "<target combo>"

# 4. Verifikasi SEMUA jalur yang bisa dibaca client
LAB_KEY=<api-key> ./scripts/translit-lab.sh verify 2

# 5. Lihat baris log translit
grep translit /tmp/devrouter-lab/logs/lab.log

# 6. Hapus SEMUA jejak
LAB_KEY=<api-key> ./scripts/translit-lab.sh down
```

`verify` menjalankan dua skrip: `scripts/translit-verify.py` (Anthropic
Messages) dan `scripts/translit-verify-openai.py` (OpenAI Chat Completions
dan Responses). Keduanya menghitung karakter non-Latin di setiap blok yang
bisa dibaca client — jawaban, reasoning, dan delta-nya — di format streaming
dan non-streaming. Skrip keluar non-zero kalau ada yang bocor.

`down` menghapus state scratch tapi **mempertahankan binary** (binary bukan
state, dan build-nya memakan menit). `LAB_KEY` dibaca dari environment,
tidak pernah ditulis ke file — API key di dalam script berarti API key di
dalam git history.

Baris log yang dicari:

```
translit  response transliterated  scripts=... segments=N replaced=M
         model_calls=0 cache_hits=1 model_rendered=0 table_rendered=0
         table_fallback=0 glossary=false pool=...
```

`model_calls=0 cache_hits=1` = cache bekerja, nol token terpakai untuk
kalimat itu.

---

## 8. Konfigurasi operator

Disimpan di blob `settings` (`settings` table, row `id=1`, kolom `data`).

| Field | Isi |
|---|---|
| `enabled` | master switch |
| `models` | pool model transliterator (**wajib** tidak kosong) |
| `roundRobin` | rotasi pool, supaya satu model tidak jadi bottleneck |
| `targetModels` | model biasa yang adaptorinya aktif |
| `targetCombos` | combo yang adaptorinya aktif |
| `convention` | `auto` / `pinyin` / `bgn` / `ala-lc` |
| `instruction` | instruksi custom, free-form |
| `glossary` | peta frasa -> rendering yang operator mau, diterapkan tanpa panggilan model |
| `maxAttempts` | batas retry per segmen yang rendering-nya masih membawa script asli |

Konvensi per skrip yang dipakai instruksi default (`DefaultInstruction`):
Hanyu Pinyin tanpa tone untuk Mandarin, Modified Hepburn untuk Japan, Revised
Romanization untuk Korea, BGN/PCGN, ALA-LC. Instruksi itu menyebut konvensi
per skrip, sementara field `convention` memilih satu konvensi untuk seluruh
rendering.

Respons yang dikenai transliterasi diberi header:

- `X-9Router-Transliterated: <script>` — hanya kalau teks benar-benar berubah.
- `X-9Router-Transliteration-Notice` — disclaimer ke client.

Disclaimer berbunyi: *"Note: this response was transliterated into Latin script
(the original wording is preserved, only the letters were converted)."* — bukan
"translated", karena memang tidak diterjemahkan.

---

## 9. Yang belum diukur

- Rasio hemat token nyata (cache hit rate) di produksi — belum ada metrik
  agregat, hanya counter per respons di log.
- Kualitas render mechanical per skrip — tabel ada, tapi belum ada benchmark
  manusia yang menilai "natural".
- Wortbik/urutan kata pada script tanpa spasi — masih mengandalkan model.
