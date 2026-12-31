# tanya-pasal

Asisten tanya-jawab berbasis RAG untuk peraturan ketenagakerjaan Indonesia. Setiap jawaban merujuk ke pasal sumbernya lewat sitasi yang bisa diklik dan dibaca teks aslinya.

> **Bukan nasihat hukum.** Proyek ini tidak memberi saran untuk kasus pribadi.

## Status

Gate v1 dan gate v2 lulus: pipeline ingest, backend Go (`/api/chat`, `/api/pasal/{id}`, `/api/retrieve`), frontend Next.js, `make eval-cepat`, dan `make eval-penuh` sudah tersedia dan terukur. Versi 2 menambahkan state machine query (rewrite, cek relevansi dengan pengulangan, rujukan silang), reranker cross-encoder lewat endpoint HTTP kedua, filter status pasal di retrieval, dan validasi sitasi yang lebih ketat. Spesifikasi lengkap ada di [docs/PRD.md](docs/PRD.md).

Catatan jujur: kuota free tier Gemini (500 request/hari dan 15 request/menit per model) sempat menghabiskan kuota setelah gate v2 dan percobaan awal eksperimen. Setelah kuota tersedia kembali, `eval-penuh` untuk dua eksperimen pembanding dan pengukuran TTFT chat v2 sudah dilengkapi, dengan sejumlah panggilan yang terkena HTTP 429/503 diulang harness atau ditangani fallback. Detailnya ada di bagian [Evaluasi dan kinerja](#evaluasi-dan-kinerja).

## Demo publik

Demo: **https://tanya-pasal-three.vercel.app**

Infrastruktur demo sepenuhnya memakai kuota gratis: Vercel Hobby untuk frontend Next.js, Google Cloud Run region Singapura untuk backend Go dan server model (embedding bge-m3 + reranker bge-reranker-v2-m3, ONNX quantized), Neon PostgreSQL untuk database, Qdrant Cloud Seoul untuk vektor, dan Gemini untuk generasi jawaban. Cloud Run dan Neon scale-to-zero, jadi permintaan pertama setelah idle bisa terasa 30–90 detik karena memuat model ke memori. Dengan 2 vCPU, retrieval ber-reranker di demo publik memakan sekitar 7–12 detik per pertanyaan; angka latensi di laptop ada di bagian [Evaluasi dan kinerja](#evaluasi-dan-kinerja). Panduan deploy, konfigurasi, dan pemulihan ada di [docs/DEPLOY.md](docs/DEPLOY.md).

Hugging Face Space CPU Basic tidak dipakai karena pembuatan Docker Space baru kini diwajibkan langganan PRO; server model dipindah ke Cloud Run dengan kontrak HTTP yang sama (`POST /embed`, `POST /rerank`).

Validasi deploy: `make eval-cepat` terhadap URL demo publik (label `deploy-smoke`, [eval-cepat-20261229T110104Z.json](eval/results/eval-cepat-20261229T110104Z.json)) menghasilkan angka yang sama dengan gate v2: Recall@5 0,9167; MRR 0,8542; akurasi penolakan 1,0000; akurasi status retrieval 0,9167.

## Cakupan korpus

Empat dokumen, dengan status berbeda-beda. Daftar resmi beserta URL dan metadata ada di [data/manifest.csv](data/manifest.csv).

| Dokumen | Status | Catatan |
| --- | --- | --- |
| UU 27/2026 tentang Pelindungan Ketenagakerjaan | berlaku | Sumber utama, 313 pasal |
| PP 35/2021 | berlaku bersyarat | Masih berlaku sepanjang tidak bertentangan dengan UU 27/2026 |
| UU 13/2003 | dicabut | Tetap di-ingest agar sistem bisa menyatakan aturan lama tidak berlaku |
| UU 6/2023 (klaster ketenagakerjaan) | dicabut sebagian | Hanya Pasal 80–81 yang di-ingest |

## Arsitektur

- `backend/` — Go: HTTP API, state machine alur query v2, hybrid search (BM25 + vektor, RRF), klien reranker dan LLM.
- `ingest/` — Python: PDF → normalisasi → parser pasal/ayat → metadata → embedding → PostgreSQL + Qdrant.
- `eval/` — Python: test set, harness evaluasi, dan pengukuran latensi.
- `frontend/` — Next.js + TypeScript: chat dengan chip sitasi dan panel teks pasal.
- `db/migrations/` — skema PostgreSQL (sumber kebenaran skema).

Data disimpan di PostgreSQL (teks pasal, full-text search, relasi, log) dan Qdrant (koleksi `pasal`, 1024 dimensi cosine). Model embedding bge-m3 dipanggil lewat HTTP (`EMBEDDING_URL`), dan reranker cross-encoder bge-reranker-v2-m3 lewat endpoint HTTP kedua (`RERANKER_URL`).

Alur `/api/chat` v2 adalah state machine Go biasa tanpa framework: `rewrite` → `cari` (hybrid/vektor + filter status + reranker) → `cek relevansi` (ulangi pencarian maks. 2x bila perlu) → `rujukan silang` (ikuti `dirujuk`, maks. 5 pasal) → `status` → generate streaming dan validasi sitasi. Tugas bantu rewrite dan cek relevansi memakai LLM non-streaming dengan keluaran JSON; kegagalannya tidak menggagalkan jawaban. `/api/retrieve` hanya menjalankan jalur retrieval deterministik tanpa LLM, supaya `make eval-cepat` bisa diulang dengan hasil identik.

```mermaid
flowchart LR
    U[Pengguna] --> F[Frontend Next.js<br/>chat + chip sitasi]
    F -->|POST /api/chat SSE| B[Backend Go<br/>state machine v2]
    F -->|GET /api/pasal/id| B
    B -->|BM25 ts_rank + filter status| PG[(PostgreSQL<br/>teks pasal, status, dirujuk, chat_log)]
    B -->|vektor cosine + filter status| QD[(Qdrant<br/>koleksi pasal 1024d)]
    B -->|POST /embed| E[Server embedding bge-m3<br/>HTTP]
    B -->|POST /rerank| RR[Server reranker<br/>bge-reranker-v2-m3]
    B -->|rewrite, cek relevansi,<br/>stream generate| LLM[API penyedia LLM]
    I[Ingest Python<br/>PDF ke parser] -->|upsert idempoten| PG
    I -->|upsert vektor| QD
    I -->|POST /embed batch| E
    EV[Eval Python<br/>100 pertanyaan] -->|/api/retrieve, /api/chat| B
    EV -->|LLM judge| LLM
```

## Tangkapan layar demo

Empat tangkapan layar dari aplikasi lokal (`make demo`): jawaban biasa dengan panel teks pasal, pasal berstatus `berlaku_bersyarat`, penjelasan pasal `dicabut`, dan penolakan di luar cakupan.

| Jawaban berlaku + panel pasal | Berlaku bersyarat |
| --- | --- |
| ![Jawaban cuti tahunan dengan chip berlaku dan panel Pasal 118 ayat (5)](docs/demo/berlaku.png) | ![Jawaban uang kompensasi PKWT dengan status berlaku bersyarat](docs/demo/berlaku-bersyarat.png) |
| **Pasal dicabut tetap dinyatakan statusnya** | **Di luar cakupan ditolak** |
| ![Jawaban yang menyatakan UU 13 Tahun 2003 sudah dicabut](docs/demo/dicabut.png) | ![Penolakan pertanyaan di luar korpus](docs/demo/di-luar-cakupan.png) |

Setiap chip sitasi menampilkan status pasal dengan warna berbeda: hijau untuk `berlaku`, kuning untuk `berlaku_bersyarat`, merah untuk `dicabut`. Klik chip membuka teks asli pasal, metadata pengundangan, dan tautan sumber resmi.

## Perbandingan dengan chatbot umum

| Aspek | Chatbot umum | tanya-pasal |
| --- | --- | --- |
| Sumber jawaban | Pengetahuan umum model; bisa mencampur aturan yang masih berlaku dengan UU 13/2003 atau UU 6/2023 yang sudah dicabut | Teks pasal dari korpus resmi; pasal dicabut hanya dipakai untuk menyatakan bahwa aturan itu tidak berlaku lagi |
| Sitasi | Tidak ada atau hanya tautan umum | Chip sitasi wajib ke `pasal_id` yang ada di konteks retrieval; id di luar konteks dibuang dan dicatat sebagai error |
| Status aturan | Tidak dibedakan | Setiap chip dan panel pasal menampilkan status `berlaku`, `berlaku_bersyarat`, atau `dicabut` |
| Pertanyaan di luar cakupan | Cenderung tetap menjawab dari pengetahuan umum | Ditolak bila tidak ada pasal yang melewati ambang relevansi |
| Keterlacakan | Sulit diaudit | Test set 100 butir dan file hasil evaluasi bertanggal tersimpan di `eval/results/` |

Contoh pertanyaan yang sama: *"Berapa uang pesangon menurut UU 13 Tahun 2003 untuk masa kerja 5 tahun?"* Jawaban umum di internet dan chatbot biasanya mengutip ketentuan UU 13/2003 seolah masih berlaku. tanya-pasal menandai pasal UU 13/2003 sebagai dicabut, menyatakan aturan itu tidak berlaku lagi, dan menyebut UU 27/2026 sebagai penggantinya tanpa menyebut pasal pengganti spesifik yang tidak ada di sumber. Perbandingan ini kualitatif, bukan hasil uji sistematis terhadap chatbot lain.

## Menjalankan lokal

Prasyarat: Docker, GNU Make, [uv](https://docs.astral.sh/uv/), Go, Node.js, endpoint embedding bge-m3 di `EMBEDDING_URL`, dan endpoint reranker cross-encoder di `RERANKER_URL` (kontraknya `POST {"query","texts"} -> {"scores"}`; kosongkan `RERANKER_URL` untuk menjalankan tanpa reranker). Kedua server model sengaja tidak ikut `make up` karena RAM laptop; lihat `AGENTS.md`. Salin `.env.example` ke `.env` lalu isi konfigurasi, termasuk `LLM_API_KEY`, `LLM_MODEL_GENERATE`, `LLM_MODEL_JUDGE`, dan `EMBEDDING_URL`.

Menjalankan demo dengan satu perintah:

```sh
make demo
```

Perintah ini menyalakan PostgreSQL + Qdrant, menjalankan migrasi, memasang dependency frontend bila belum ada, membangun backend Go, lalu menjalankan backend di `http://localhost:8000` dan Next.js di `http://localhost:3000`. Tekan Ctrl+C untuk menghentikan backend dan frontend.

Perintah lain yang sering dipakai:

```sh
make help            # daftar target
make up              # nyalakan postgres + qdrant
make migrate         # jalankan migrasi db/migrations
make fetch-data      # unduh PDF korpus ke data/raw
make ingest          # jalankan pipeline ingest untuk semua PDF
make down            # matikan stack; volume data tetap ada
make latensi         # ukur retrieval p95 dan waktu token pertama chat
```

Menjalankan backend dan frontend terpisah saat pengembangan:

```sh
make up
make dev-backend        # backend Go di http://localhost:8000
make install-frontend   # npm ci untuk frontend (sekali saja)
make dev-frontend       # Next.js di http://localhost:3000
```

Frontend memanggil `/api/*` di origin yang sama dan Next.js memproksikannya ke `BACKEND_URL` (default `http://127.0.0.1:8000`), jadi tidak perlu konfigurasi CORS di backend. Kompresi Next dimatikan di `frontend/next.config.ts` supaya token SSE tidak digumpalkan sebelum sampai ke browser.

## Evaluasi dan kinerja

Test set berisi 100 pertanyaan: 84 dalam cakupan (termasuk rujukan silang dan pasal dicabut) dan 16 di luar cakupan. `make eval-cepat` hanya mengukur retrieval lewat `/api/retrieve` tanpa LLM; `make eval-penuh` menambah 4 metrik jawaban lewat `/api/chat` dan LLM judge. Metrik `eval-penuh` hanya menjumlahkan 84 butir dalam cakupan; pertanyaan di luar cakupan sudah dinilai lewat akurasi penolakan.

### Perbandingan v1 dan v2

Konfigurasi gate v2: hybrid search (BM25 + vektor + RRF), filter status pasal dicabut (`RETRIEVAL_FILTER_STATUS=true`), reranker cross-encoder bge-reranker-v2-m3 lewat `RERANKER_URL` dengan `RETRIEVAL_RERANK_K=20` dan `RERANKER_MIN_SCORE=0.30`, rewrite kueri, cek relevansi dengan pengulangan maks. 2x, dan rujukan silang. Hasil mentah gate v2: [eval-cepat-20261228T052009Z.json](eval/results/eval-cepat-20261228T052009Z.json) dan [eval-penuh-20261229T082723Z.json](eval/results/eval-penuh-20261229T082723Z.json). Baseline v1 ada di [eval-penuh-20261224T082041Z.json](eval/results/eval-penuh-20261224T082041Z.json).

| Metrik | Mode | v1 | v2 | Target v2 | Status |
| --- | --- | --- | --- | --- | --- |
| Recall@5 | `eval-cepat` | 0,8333 | 0,9167 | >= 0,85 | Tercapai |
| MRR | `eval-cepat` | 0,6181 | 0,8542 | >= 0,70 | Tercapai |
| Akurasi penolakan | `eval-cepat` | 0,4375 | 1,0000 | >= 0,90 | Tercapai |
| Akurasi status retrieval | `eval-cepat` | 0,8333 | 0,9167 | >= 0,90 | Tercapai |
| Faithfulness | `eval-penuh` | 0,9851 | 0,9762 | >= 0,90 | Tercapai |
| Answer relevancy | `eval-penuh` | 0,9643 | 0,9643 | >= 0,85 | Tercapai |
| Akurasi sitasi | `eval-penuh` | 0,9673 | 0,9555 | >= 0,90 | Tercapai |
| Akurasi pernyataan status | `eval-penuh` | 0,9762 | 0,9702 | >= 0,80 | Tercapai |

Semua target gate v2 tercapai. Peningkatan terbesar ada di lapisan retrieval (MRR +0,2361 dan akurasi penolakan +0,5625). Metrik jawaban v2 sedikit lebih rendah dari v1 pada faithfulness (turun 0,0089), akurasi sitasi (turun 0,0118), dan akurasi pernyataan status (turun 0,0060), sedangkan answer relevancy sama; semuanya tetap di atas target.

### Eksperimen

Dua eksperimen wajib memakai test set yang sama dan dirancang bertingkat: vektor saja (tanpa reranker), hybrid (tanpa reranker), dan hybrid + reranker (gate v2), dengan filter status aktif di ketiganya. Baris vektor saja vs hybrid menjawab eksperimen "vektor saja vs hybrid"; hybrid vs hybrid + reranker menjawab "tanpa vs dengan reranker". Metrik di bawah berasal dari run `eval-penuh` masing-masing konfigurasi; hasil `eval-cepat` untuk retrieval saja tetap tersimpan di folder hasil.

| Metrik | Mode | Vektor saja | Hybrid tanpa reranker | Hybrid + reranker (v2) |
| --- | --- | --- | --- | --- |
| Recall@5 | `eval-penuh` | 0,8810 | 0,8571 | 0,9167 |
| MRR | `eval-penuh` | 0,7524 | 0,6552 | 0,8542 |
| Akurasi penolakan | `eval-penuh` | 0,8125 | 0,6250 | 1,0000 |
| Akurasi status retrieval | `eval-penuh` | 0,8810 | 0,8571 | 0,9167 |
| Faithfulness | `eval-penuh` | 0,9643 | 0,9762 | 0,9762 |
| Answer relevancy | `eval-penuh` | 0,9405 | 0,9524 | 0,9643 |
| Akurasi sitasi | `eval-penuh` | 0,9702 | 0,9762 | 0,9555 |
| Akurasi pernyataan status | `eval-penuh` | 0,9643 | 0,9643 | 0,9702 |

File hasil: vektor saja [eval-penuh-20261231T072116Z.json](eval/results/eval-penuh-20261231T072116Z.json), hybrid tanpa reranker [eval-penuh-20261231T083149Z.json](eval/results/eval-penuh-20261231T083149Z.json), hybrid + reranker memakai hasil gate v2 di atas. Hasil `eval-cepat` untuk retrieval saja: vektor [eval-cepat-20261229T074502Z.json](eval/results/eval-cepat-20261229T074502Z.json), hybrid tanpa reranker [eval-cepat-20261229T074415Z.json](eval/results/eval-cepat-20261229T074415Z.json).

Tanpa reranker, mode vektor saja mengungguli hybrid pada keempat metrik retrieval. Menambahkan reranker pada hybrid menaikkan keempat metrik retrieval, paling besar pada akurasi penolakan (0,6250 ke 1,0000) dan MRR (0,6552 ke 0,8542), sehingga hybrid + reranker unggul di retrieval. Pada metrik jawaban, hybrid + reranker tertinggi pada answer relevancy (0,9643) dan akurasi pernyataan status (0,9702); hybrid tanpa reranker unggul tipis pada faithfulness (0,9762) dan akurasi sitasi (0,9762), sedangkan vektor saja paling rendah pada answer relevancy (0,9405). Butir `biasa-20` ditolak oleh cek relevansi pada kedua eksperimen tanpa reranker, dan `dicabut-05` ditolak pada ketiganya; butir dalam cakupan yang ditolak dinilai 0 pada empat metrik jawaban.

Kedua run dijalankan pada 31 Des 2026. Karena free tier Gemini membatasi 15 request/menit per model, run memakai jeda antar-butir; sejumlah panggilan sempat terkena HTTP 429/503 dan diulang harness atau ditangani fallback (rewrite/cek relevansi dilewati, jawaban tetap dibuat). Hasil di atas adalah hasil akhir yang tersimpan dari run tersebut. Percobaan parsial sebelumnya (48 butir pada 29 Des karena HTTP 429 dan 38 butir pada 31 Des karena backend lokal terhenti) tidak disimpan.

### Latensi dan streaming

Diukur dengan `scripts/ukur_latensi.py` saat backend Go + server embedding bge-m3 sudah panas dan satu panggilan pemanasan dibuang (tidak dihitung, jadi cold start tidak termasuk). v1 diukur 24 Des 2026 di lokal dengan 20 panggilan retrieval dan 10 panggilan chat: hasil mentah [latensi-20261224T133740Z.json](eval/results/latensi-20261224T133740Z.json). v2 lokal diukur 29 Des 2026; karena kuota LLM habis, hanya jalur retrieval (`--jumlah-chat 0`) yang diukur. v2 publik diukur 31 Des 2026 lewat https://tanya-pasal-three.vercel.app: retrieval 20 panggilan ([latensi-20261231T065337Z.json](eval/results/latensi-20261231T065337Z.json)) dan TTFT chat 10 panggilan ([latensi-20261231T072514Z.json](eval/results/latensi-20261231T072514Z.json)).

| Pengukuran | v1 lokal | v2 lokal (reranker CPU) | v2 publik (Cloud Run) | Target v2 | Sampel |
| --- | --- | --- | --- | --- | --- |
| Latensi retrieval saja (p95) | 146,0 ms (p50 102,9 ms) | 10.666,4 ms (p50 6.871,0 ms) | 12.792,2 ms (p50 8.600,8 ms) | < 500 ms | 20 panggilan `/api/retrieve` |
| Latensi token pertama chat (p50) | 1.280,5 ms (p95 2.254,1 ms) | belum diukur | 14.962,0 ms (p95 23.376,5 ms) | < 5 detik | 10 panggilan `/api/chat` |

Hasil mentah v2 lokal dengan reranker ada di [latensi-20261229T093322Z.json](eval/results/latensi-20261229T093322Z.json). Sebagai pembanding, jalur hybrid + filter status tanpa reranker di backend lokal terpisah mencatat p95 66,9 ms (p50 45,3 ms) di [latensi-20261229T093331Z.json](eval/results/latensi-20261229T093331Z.json).

Target retrieval p95 < 500 ms tidak tercapai saat reranker cross-encoder dijalankan di CPU, baik di laptop (p50 6,9 detik) maupun di Cloud Run 2 vCPU (p50 8,6 detik). PRD memang mencatat reranker tidak bisa self-host di laptop saat online dan harus dipanggil lewat endpoint HTTP terpisah; latensi endpoint remote kini terukur dan tetap di atas target. Tanpa reranker, retrieval hybrid + filter status v2 lokal tetap di bawah target (p95 66,9 ms). TTFT chat v2 publik p50 15,0 detik (p95 23,4 detik) juga belum memenuhi target < 5 detik karena rewrite, retrieval ber-reranker, dan cek relevansi selesai sebelum token pertama dialirkan; angka ini tidak termasuk cold start. Angka v1 tetap dicantumkan sebagai pembanding.

Untuk proyek portofolio ini, latensi tersebut diterima sebagai **keterbatasan yang diketahui** dan tidak dioptimalkan lebih lanjut. Penyebabnya adalah batas resource free tier (Cloud Run 2 vCPU / 8 GiB untuk dua model ONNX dalam satu instance) dan keputusan mempertahankan reranker karena kontribusinya besar pada kualitas retrieval (Recall@5 0,9167; MRR 0,8542; akurasi penolakan 1,0000). Target < 500 ms dan < 5 detik tetap dicatat sebagai target PRD yang belum dipenuhi, bukan klaim bahwa sistem sudah memenuhinya.

Streaming SSE juga diuji lewat tunnel cloudflared sementara ke Next.js pada 28 Des 2026: token pertama tiba sekitar 2,7 detik dan potongan SSE berikutnya mengalir per token selama ~0,6 detik, bukan sekaligus di akhir jawaban. Sebelum `compress: false` ditambahkan di `frontend/next.config.ts`, kompresi gzip bawaan Next.js di depan rewrite menggumpalkan SSE sampai jawaban selesai.

## Privasi

- Tidak ada login dan tidak ada cookie identitas. Pertanyaan pengguna dicatat di tabel `chat_log` tanpa data identitas untuk keperluan evaluasi dan debug.
- Input dikirim ke API penyedia LLM. Pada free tier penyedia, ketentuan mereka dapat memakai input untuk melatih atau meningkatkan model. Jangan memasukkan data pribadi atau kasus nyata ke aplikasi demo.
- Aplikasi ini bukan nasihat hukum dan tidak memberi saran untuk kasus pribadi.

Panduan kerja untuk kontributor dan agen AI ada di [AGENTS.md](AGENTS.md).

## Lisensi

[MIT](LICENSE)
