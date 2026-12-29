# Server model tanya-pasal

Satu container untuk dua model:

- `POST /embed` — `bge-m3` dense head (`onnx-community/bge-m3-ONNX`, quantized).
- `POST /rerank` — `bge-reranker-v2-m3` (`onnx-community/bge-reranker-v2-m3-ONNX`, quantized), skor sigmoid 0..1.
- `GET /health` — `{"ok": true}`.

Kontrak HTTP sama dengan server lokal di laptop; backend Go memanggil keduanya
lewat `EMBEDDING_URL` dan `RERANKER_URL`. Model ONNX diunduh saat build image.

Variabel lingkungan:

- `PORT` (default `7860`).
- `MODEL_THREADS` (default `min(4, cpu)`; di Cloud Run 2 vCPU pakai `2`).
- `MODEL_API_KEY` opsional. Bila diisi, endpoint `POST` wajib membawa
  `X-API-Key: <kunci>` atau query `?key=<kunci>`; `/health` tetap terbuka.
- `EMBED_MODEL_DIR`, `RERANK_MODEL_DIR` untuk menunjuk direktori model di luar
  path default `models/embedding` dan `models/reranker`.

Embedding mengelompokkan teks sepanjang serupa dengan anggaran padding 2048
token agar batch panjang tidak meledak di memori; urutan hasil tetap sama
dengan urutan masukan.
