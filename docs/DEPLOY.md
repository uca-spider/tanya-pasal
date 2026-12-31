# Deploy publik

Target infrastruktur mengikuti PRD: laptop adalah sumber kebenaran, cloud hanya
pajangan yang bisa dibangun ulang dengan `make ingest`. Tidak ada VPS dan tidak
ada layanan berbayar di luar kuota gratis.

| Lapisan | Layanan | Catatan |
| --- | --- | --- |
| Frontend | Vercel (Hobby) | Root direktori `frontend`, rewrite `/api/*` ke backend lewat `BACKEND_URL` |
| Backend | Google Cloud Run | Image Go dari `backend/Dockerfile`, region Singapura, scale-to-zero |
| Server model | Google Cloud Run | Image `deploy/model-server/` berisi embedding bge-m3 + reranker bge-reranker-v2-m3 (ONNX quantized), 2 vCPU / 8 GiB, scale-to-zero |
| Database | Neon PostgreSQL | `sslmode=require`, scale-to-zero |
| Vektor | Qdrant Cloud | Koleksi `pasal`, 1024 dimensi cosine, cluster Seoul |
| LLM | Gemini via AI Studio | Generate; model judge hanya untuk `eval-penuh` di laptop |

Hugging Face Space CPU Basic tidak dipakai karena pembuatan Docker Space kini
mewajibkan langganan PRO ($9/bln). Server model dipindah ke Cloud Run supaya
tetap dalam kuota gratis; konsekuensinya ada cold start saat instance baru
menyala.

Kredensial lokal ditulis di `.env.deploy` (di-ignore git). Template ada di
`.env.deploy.example`. Jangan pernah menempel isi `.env.deploy` ke issue, PR,
atau chat.

## Status deploy (31 Des 2026)

| Lapisan | URL / layanan |
| --- | --- |
| Demo publik | https://tanya-pasal-three.vercel.app |
| Backend Cloud Run | `tanya-pasal-api`, service URL `https://tanya-pasal-api-237358815713.asia-southeast1.run.app` |
| Model Cloud Run | `tanya-pasal-model`, service URL `https://tanya-pasal-model-237358815713.asia-southeast1.run.app` |
| Region | `asia-southeast1` (Singapura), project `weather-513509` |
| Database | Neon Singapura, migrasi versi 2, 969 pasal + 3 relasi |
| Vektor | Qdrant Cloud Seoul, koleksi `pasal`, 969 titik, 1024 dimensi cosine, indeks `status` |

Kedua service Cloud Run memakai `--min-instances 0`, jadi cold start tetap
terjadi setelah idle. Server model memakai 2 vCPU / 8 GiB dan `--max-instances 1`
(`--concurrency 1`); backend memakai 512 MiB / 1 vCPU dan `--max-instances 2`.

Validasi dilakukan lewat URL demo publik: `eval-cepat` dengan label
`deploy-smoke` ([eval-cepat-20261229T110104Z.json](../eval/results/eval-cepat-20261229T110104Z.json))
menghasilkan metrik retrieval yang sama dengan gate v2, dan `/api/chat` lewat
rewrite Vercel sudah mengalirkan event SSE `token` + sitasi `uu-27-2026-p118-a5`
sampai `selesai`. Setelah kuota Gemini tersedia kembali, dua eksperimen `eval-penuh`
([vektor saja](../eval/results/eval-penuh-20261231T072116Z.json) dan
[hybrid tanpa reranker](../eval/results/eval-penuh-20261231T083149Z.json)) serta
pengukuran latensi publik
([retrieval](../eval/results/latensi-20261231T065337Z.json) dan
[TTFT chat](../eval/results/latensi-20261231T072514Z.json)) selesai dijalankan.
Rincian metrik dan keterbatasan free tier ada di README.

## Akun dan prasyarat

1. **Neon PostgreSQL** — https://console.neon.tech. Buat project di region
   terdekat (Singapore), lalu salin connection string langsung (tanpa
   `-pooler`) yang memuat `sslmode=require` ke `NEON_DATABASE_URL`.
2. **Qdrant Cloud** — https://cloud.qdrant.io. Buat cluster free tier (1 GB,
   region terdekat mis. Seoul), salin endpoint `https://...cloud.qdrant.io` ke
   `QDRANT_URL` dan API key ke `QDRANT_API_KEY`.
3. **Google Cloud** — project dengan billing aktif dan API `run`,
   `artifactregistry`, `cloudbuild` diaktifkan. CLI `gcloud` sudah login di
   laptop pengembangan. Isi `GCP_PROJECT`, `GCP_REGION=asia-southeast1`,
   `GCP_REPOSITORY=tanya-pasal`, `CLOUD_RUN_BACKEND`, `CLOUD_RUN_MODEL`, dan
   `MODEL_API_KEY` acak di `.env.deploy`.
4. **Vercel** — akun Hobby sudah login lewat CLI (`vercel whoami`). Isi
   `BACKEND_URL` setelah backend Cloud Run punya URL publik.

Buat repository Docker Artifact Registry sekali saja:

```sh
gcloud artifacts repositories create tanya-pasal \
  --repository-format=docker \
  --location=asia-southeast1 \
  --project="$GCP_PROJECT"
```

## 1. Migrasi Neon

```sh
MIGRATE_DATABASE_URL='postgresql://...' make migrate
```

`make migrate` memakai image `migrate/migrate` di `docker-compose.yml`; env var
shell menimpa default lokal. Pakai URL langsung (tanpa `-pooler`).

## 2. Build dan deploy server model ke Cloud Run

Model ONNX quantized diunduh saat build image:

- `onnx-community/bge-m3-ONNX` (`onnx/model_quantized.onnx`)
- `onnx-community/bge-reranker-v2-m3-ONNX` (`onnx/model_quantized.onnx`)

Build cloud (tidak mengunggah model dari laptop):

```sh
gcloud builds submit deploy/model-server \
  --tag "asia-southeast1-docker.pkg.dev/$GCP_PROJECT/$GCP_REPOSITORY/model:latest" \
  --timeout=1200s --project="$GCP_PROJECT"
```

Deploy:

```sh
gcloud run deploy "$CLOUD_RUN_MODEL" \
  --image "asia-southeast1-docker.pkg.dev/$GCP_PROJECT/$GCP_REPOSITORY/model:latest" \
  --region "$GCP_REGION" --project "$GCP_PROJECT" \
  --platform managed --allow-unauthenticated \
  --port 7860 --memory 8Gi --cpu 2 --cpu-boost \
  --concurrency 1 --min-instances 0 --max-instances 1 \
  --timeout 600 \
  --set-env-vars "MODEL_THREADS=2,MODEL_API_KEY=$MODEL_API_KEY"
```

Endpoint:

- `https://<model-url>/embed?key=<MODEL_API_KEY>`
- `https://<model-url>/rerank?key=<MODEL_API_KEY>`
- `https://<model-url>/health`

Cold start setelah idle bisa 30–90 detik karena memuat dua model ke memori.
`max-instances=1` membatasi risiko pemakaian kuota; konsekuensinya permintaan
paralel antre. Memori 8 GiB diperlukan karena embedding batch panjang sempat
melewati 4 GiB; server mengelompokkan teks sepanjang serupa agar padding tidak
meledak.

## 3. Ingest ke cloud

Jalankan dari laptop dengan `data/raw` sudah lengkap (`make fetch-data`).
Overlay env shell menimpa `.env` lokal:

```sh
DATABASE_URL='postgresql://...' \
QDRANT_URL='https://...' \
QDRANT_API_KEY='...' \
EMBEDDING_URL='https://<model-url>/embed?key=<MODEL_API_KEY>' \
EMBEDDING_TIMEOUT=300s \
make ingest
```

Ingest idempoten: menjalankan ulang tidak menggandakan data. Embedding yang
dipakai saat ingest harus model dan revisi yang sama dengan yang melayani query.
Instance model akan tetap panas selama ingest berjalan.

Ingest juga membuat indeks payload `status` (keyword) pada koleksi Qdrant.
Qdrant Cloud menolak filter payload tanpa indeks tersebut, jadi langkah ini
wajib ada saat memulihkan koleksi dari nol; panggilannya idempoten.

## 4. Build dan deploy backend Go ke Cloud Run

```sh
gcloud builds submit backend \
  --tag "asia-southeast1-docker.pkg.dev/$GCP_PROJECT/$GCP_REPOSITORY/backend:latest" \
  --project="$GCP_PROJECT"
```

Deploy dengan env runtime (nilai rahasia dibaca dari `.env.deploy` dan `.env`
lokal, jangan ditulis di dokumen):

```sh
gcloud run deploy "$CLOUD_RUN_BACKEND" \
  --image "asia-southeast1-docker.pkg.dev/$GCP_PROJECT/$GCP_REPOSITORY/backend:latest" \
  --region "$GCP_REGION" --project "$GCP_PROJECT" \
  --platform managed --allow-unauthenticated \
  --port 8080 --memory 512Mi --cpu 1 \
  --concurrency 20 --min-instances 0 --max-instances 2 \
  --timeout 300 \
  --set-env-vars "PORT=8080,RETRIEVAL_MODE=hybrid,RETRIEVAL_FILTER_STATUS=true,..."
```

Env minimum backend:

- `DATABASE_URL` (Neon langsung)
- `QDRANT_URL`, `QDRANT_API_KEY` (gRPC TLS port 6334 diturunkan otomatis dari https)
- `EMBEDDING_URL` = `<model-url>/embed?key=<MODEL_API_KEY>`
- `RERANKER_URL` = `<model-url>/rerank?key=<MODEL_API_KEY>`
- `EMBEDDING_TIMEOUT=180s`, `RERANKER_TIMEOUT=180s` (menampung cold start model)
- `RERANKER_MIN_SCORE=0.30`, `RETRIEVAL_RERANK_K=20`
- `QUERY_REWRITE=true`, `QUERY_RELEVANCE_CHECK=true`, `QUERY_MAX_RETRIES=2`
- `LLM_API_KEY`, `LLM_MODEL_GENERATE`, `LLM_MODEL_JUDGE`
- `LOG_LEVEL=info` (log berformat JSON; URL model dengan `?key=...` disunting)
- `RATE_LIMIT_CHAT_PER_MINUTE=10`, `RATE_LIMIT_CHAT_BURST=3`,
  `RATE_LIMIT_GLOBAL_CHAT_PER_MINUTE=20`, `RATE_LIMIT_GLOBAL_CHAT_BURST=5`
- `RATE_LIMIT_RETRIEVE_PER_MINUTE=120`, `RATE_LIMIT_RETRIEVE_BURST=30`,
  `RATE_LIMIT_GLOBAL_RETRIEVE_PER_MINUTE=300`,
  `RATE_LIMIT_GLOBAL_RETRIEVE_BURST=100`
- `API_RETRIEVE_TIMEOUT=180s`, `API_CHAT_PREPARE_TIMEOUT=180s`, `DB_TIMEOUT=10s`
  (lebih kecil dari `--timeout 300` Cloud Run)

Rate limit per IP memakai alamat paling kanan `X-Forwarded-For` karena itulah
yang ditambahkan proxy; entri kiri bisa dipalsukan klien. Batas global menjaga
kuota Gemini dan kapasitas model meski banyak IP dipakai bergantian. Setiap
respons membawa `X-Request-ID` dan satu log akses JSON (`msg="akses"`) tanpa
teks pertanyaan. `/api/chat` dan `/api/retrieve` memakai `Cache-Control:
no-store`; `GET /api/pasal/{id}` boleh di-cache singkat (`max-age=300`).

URL publik backend berbentuk `https://tanya-pasal-api-....run.app`. Isi ke
`BACKEND_URL` di `.env.deploy`.

Smoke test:

```sh
curl -sS -X POST https://<backend-url>/api/retrieve \
  -H 'content-type: application/json' \
  -d '{"query":"Berapa lama cuti tahunan?"}'
```

## 5. Frontend Next.js di Vercel

Proyek Vercel memakai root direktori `frontend` dengan perintah build bawaan
(`npm run build`). Isi environment variable produksi `BACKEND_URL` dengan URL
Cloud Run backend **sebelum build**, karena rewrite `/api/*` di `next.config.ts`
dibaca saat build:

```sh
vercel link --cwd frontend --yes --project tanya-pasal
vercel env add BACKEND_URL production --cwd frontend
vercel deploy --prod --cwd frontend
```

`BACKEND_URL` bukan rahasia (hanya URL backend), dan jangan memberi prefix
`NEXT_PUBLIC_` karena browser tetap memanggil `/api/*` di origin frontend.

## Pemulihan dan batas free tier

- Jika Neon atau Qdrant Cloud mati/tidur, jalankan ulang migrasi dan `make ingest`
  ke instance baru lalu perbarui env backend Cloud Run.
- Cloud Run scale-to-zero: permintaan pertama setelah idle menyalakan backend
  (~1 detik) dan server model (~30–90 detik). Neon juga scale-to-zero.
  Sebelum wawancara, buka aplikasi dan kirim satu pertanyaan pemanasan.
- Kuota gratis Cloud Run per bulan: 180.000 vCPU-detik, 360.000 GiB-detik,
  2 juta permintaan. Karena model memakai 2 vCPU / 8 GiB, setiap detik inference
  menghabiskan 2 vCPU-detik dan 8 GiB-detik; cold start memuat model juga
  dihitung. Pasang budget alert di Google Cloud untuk berjaga-jaga.
- Artifact Registry free tier 0,5 GB; image model (~1,2 GB) melewati kuota
  tersebut sehingga biaya penyimpanan kecil (~$0,1/bln). Hapus image lama bila
  tidak dipakai.
- Kuota free tier Gemini (500 request/hari per model) membatasi jumlah chat dan
  `eval-penuh`; rate limit per IP dan batas global chat di backend melindungi
  kuota ini.
- Input ke free tier penyedia LLM dapat dipakai untuk melatih model penyedia;
  jangan kirim data pribadi. Pertanyaan dicatat di `chat_log` tanpa identitas.
- Jangan pernah commit `.env.deploy`, `.env`, atau file rahasia lain.
