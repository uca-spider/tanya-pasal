# tanya-pasal

Asisten tanya-jawab berbasis RAG untuk peraturan ketenagakerjaan Indonesia. Setiap jawaban merujuk ke pasal sumbernya lewat sitasi yang bisa diklik dan dibaca teks aslinya.

> **Bukan nasihat hukum.** Proyek ini tidak memberi saran untuk kasus pribadi.

## Status

Gate v1 selesai: pipeline ingest, backend Go (`/api/chat`, `/api/pasal/{id}`, `/api/retrieve`), frontend Next.js, `make eval-cepat`, dan `make eval-penuh` sudah tersedia dan terukur. Spesifikasi lengkap ada di [docs/PRD.md](docs/PRD.md).

## Cakupan korpus

Empat dokumen, dengan status berbeda-beda. Daftar resmi beserta URL dan metadata ada di [data/manifest.csv](data/manifest.csv).

| Dokumen | Status | Catatan |
| --- | --- | --- |
| UU 27/2026 tentang Pelindungan Ketenagakerjaan | berlaku | Sumber utama, 313 pasal |
| PP 35/2021 | berlaku bersyarat | Masih berlaku sepanjang tidak bertentangan dengan UU 27/2026 |
| UU 13/2003 | dicabut | Tetap di-ingest agar sistem bisa menyatakan aturan lama tidak berlaku |
| UU 6/2023 (klaster ketenagakerjaan) | dicabut sebagian | Hanya Pasal 80–81 yang di-ingest |

## Arsitektur

- `backend/` — Go: HTTP API, alur query, hybrid search (BM25 + vektor, RRF), klien LLM.
- `ingest/` — Python: PDF → normalisasi → parser pasal/ayat → metadata → embedding → PostgreSQL + Qdrant.
- `eval/` — Python: test set, harness evaluasi, dan pengukuran latensi.
- `frontend/` — Next.js + TypeScript: chat dengan chip sitasi dan panel teks pasal.
- `db/migrations/` — skema PostgreSQL (sumber kebenaran skema).

Data disimpan di PostgreSQL (teks pasal, full-text search, relasi, log) dan Qdrant (koleksi `pasal`, 1024 dimensi cosine). Model embedding bge-m3 dipanggil lewat HTTP (`EMBEDDING_URL`).

```mermaid
flowchart LR
    U[Pengguna] --> F[Frontend Next.js<br/>chat + chip sitasi]
    F -->|POST /api/chat SSE| B[Backend Go]
    F -->|GET /api/pasal/id| B
    B -->|BM25 ts_rank| PG[(PostgreSQL<br/>teks pasal, status, chat_log)]
    B -->|vektor cosine| QD[(Qdrant<br/>koleksi pasal 1024d)]
    B -->|POST /embed| E[Server embedding bge-m3<br/>HTTP]
    B -->|stream generate| LLM[API penyedia LLM]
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

Prasyarat: Docker, GNU Make, [uv](https://docs.astral.sh/uv/), Go, Node.js, dan endpoint embedding bge-m3 yang hidup di `EMBEDDING_URL` (server embedding sengaja tidak ikut `make up` karena RAM laptop; lihat `AGENTS.md`). Salin `.env.example` ke `.env` lalu isi konfigurasi, termasuk `LLM_API_KEY` dan `EMBEDDING_URL`.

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

Test set berisi 100 pertanyaan: 84 dalam cakupan (termasuk rujukan silang dan pasal dicabut) dan 16 di luar cakupan. `make eval-cepat` hanya mengukur retrieval lewat `/api/retrieve` tanpa LLM; `make eval-penuh` menambah 4 metrik jawaban lewat `/api/chat` dan LLM judge. Hasil lengkap tersimpan di [eval/results/eval-penuh-20261224T082041Z.json](eval/results/eval-penuh-20261224T082041Z.json).

| Metrik | Mode | Hasil | Target v2 |
| --- | --- | --- | --- |
| Recall@5 | `eval-cepat` | 0,8333 | >= 0,85 |
| MRR | `eval-cepat` | 0,6181 | >= 0,70 |
| Akurasi penolakan | `eval-cepat` | 0,4375 | >= 0,90 |
| Akurasi status retrieval | `eval-cepat` | 0,8333 | >= 0,90 |
| Faithfulness | `eval-penuh` | 0,9851 | >= 0,90 |
| Answer relevancy | `eval-penuh` | 0,9643 | >= 0,85 |
| Akurasi sitasi | `eval-penuh` | 0,9673 | >= 0,90 |
| Akurasi pernyataan status | `eval-penuh` | 0,9762 | >= 0,80 |

Target di atas adalah target gate v2; angka ini adalah baseline v1 yang diukur apa adanya. Metrik `eval-penuh` hanya menjumlahkan 84 butir dalam cakupan; pertanyaan di luar cakupan sudah dinilai lewat akurasi penolakan.

### Latensi dan streaming

Diukur dengan `make latensi` pada 24 Des 2026 (laptop 8 GB, backend Go + server embedding bge-m3 lokal yang sudah panas, satu panggilan pemanasan dibuang): hasil mentah ada di [eval/results/latensi-20261224T133740Z.json](eval/results/latensi-20261224T133740Z.json).

| Pengukuran | Hasil | Target v1 | Sampel |
| --- | --- | --- | --- |
| Latensi retrieval saja (p95) | 146,0 ms (p50 102,9 ms) | < 500 ms | 20 panggilan `/api/retrieve` |
| Latensi token pertama chat (p50) | 1.280,5 ms (p95 2.254,1 ms) | < 3 detik | 10 panggilan `/api/chat` |

Streaming SSE juga diuji lewat tunnel cloudflared sementara ke Next.js pada 28 Des 2026: token pertama tiba sekitar 2,7 detik dan potongan SSE berikutnya mengalir per token selama ~0,6 detik, bukan sekaligus di akhir jawaban. Sebelum `compress: false` ditambahkan di `frontend/next.config.ts`, kompresi gzip bawaan Next.js di depan rewrite menggumpalkan SSE sampai jawaban selesai.

## Privasi

- Tidak ada login dan tidak ada cookie identitas. Pertanyaan pengguna dicatat di tabel `chat_log` tanpa data identitas untuk keperluan evaluasi dan debug.
- Input dikirim ke API penyedia LLM. Pada free tier penyedia, ketentuan mereka dapat memakai input untuk melatih atau meningkatkan model. Jangan memasukkan data pribadi atau kasus nyata ke aplikasi demo.
- Aplikasi ini bukan nasihat hukum dan tidak memberi saran untuk kasus pribadi.

Panduan kerja untuk kontributor dan agen AI ada di [AGENTS.md](AGENTS.md).

## Lisensi

[MIT](LICENSE)
