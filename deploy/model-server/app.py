"""Server model tanya-pasal untuk Hugging Face Space (embedding + reranker).

Dua endpoint dalam satu proses:
    POST /embed  {"texts": [...]}          -> {"embeddings": [[...1024...], ...]}
    POST /rerank {"query": "...", "texts": [...]} -> {"scores": [...]}

Model:
    - bge-m3 dense head (onnx-community/bge-m3-ONNX, model_quantized.onnx)
    - bge-reranker-v2-m3 (onnx-community/bge-reranker-v2-m3-ONNX,
      model_quantized.onnx), skor sigmoid 0..1

Dijalankan di dalam container HF Space (CPU, port 7860). Di luar Space,
direktori model bisa diatur lewat EMBED_MODEL_DIR dan RERANK_MODEL_DIR.
"""

from __future__ import annotations

import json
import os
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlparse

import numpy as np
import onnxruntime as ort
from tokenizers import Tokenizer

BASE_DIR = Path(__file__).resolve().parent
EMBED_MODEL_DIR = Path(os.environ.get("EMBED_MODEL_DIR", BASE_DIR / "models" / "embedding"))
RERANK_MODEL_DIR = Path(os.environ.get("RERANK_MODEL_DIR", BASE_DIR / "models" / "reranker"))
MODEL_THREADS = int(os.environ.get("MODEL_THREADS", str(min(4, os.cpu_count() or 4))))
MODEL_API_KEY = os.environ.get("MODEL_API_KEY", "").strip()
RERANK_MAX_LEN = 512
EMBED_MAX_LEN = 8192
PAD_ID = 1
MAKS_BODY_BYTES = 32 * 1024 * 1024


class _Model:
    def __init__(self, directory: Path) -> None:
        self.tokenizer = Tokenizer.from_file(str(directory / "tokenizer.json"))
        options = ort.SessionOptions()
        options.intra_op_num_threads = MODEL_THREADS
        self.session = ort.InferenceSession(
            str(directory / "model_quantized.onnx"),
            options,
            providers=["CPUExecutionProvider"],
        )
        self.input_names = {i.name for i in self.session.get_inputs()}
        self.lock = threading.Lock()

    def kotak(self, input_ids: np.ndarray, attention_mask: np.ndarray) -> dict[str, np.ndarray]:
        feeds: dict[str, np.ndarray] = {
            "input_ids": input_ids,
            "attention_mask": attention_mask,
        }
        if "token_type_ids" in self.input_names:
            feeds["token_type_ids"] = np.zeros_like(input_ids)
        return {name: value for name, value in feeds.items() if name in self.input_names}


EMBED = _Model(EMBED_MODEL_DIR)
RERANK = _Model(RERANK_MODEL_DIR)
RERANK.tokenizer.enable_truncation(max_length=RERANK_MAX_LEN)

print(
    "model siap:",
    EMBED_MODEL_DIR,
    RERANK_MODEL_DIR,
    "threads=",
    MODEL_THREADS,
    file=sys.stderr,
    flush=True,
)


EMBED_PADDED_TOKEN_BUDGET = 2048


def _embed_kelompok(encoded: list[list[int]], idxs: list[int]) -> list[list[float]]:
    width = max(len(encoded[i]) for i in idxs)
    input_ids = np.full((len(idxs), width), PAD_ID, dtype=np.int64)
    attention_mask = np.zeros((len(idxs), width), dtype=np.int64)
    for row, i in enumerate(idxs):
        ids = encoded[i]
        input_ids[row, : len(ids)] = ids
        attention_mask[row, : len(ids)] = 1
    feeds = EMBED.kotak(input_ids, attention_mask)
    with EMBED.lock:
        outputs = EMBED.session.run(None, feeds)
    first = outputs[0]
    if first.ndim == 3:
        # BGE-M3 dense memakai representasi token [CLS], bukan mean pooling.
        vec = first[:, 0, :].astype(np.float32)
    else:
        vec = first.astype(np.float32)
    norm = np.linalg.norm(vec, axis=1, keepdims=True)
    vec = vec / np.clip(norm, 1e-12, None)
    return vec.tolist()


def embed(texts: list[str]) -> list[list[float]]:
    if not texts:
        return []
    encoded = [EMBED.tokenizer.encode(t).ids[:EMBED_MAX_LEN] for t in texts]
    hasil: list[list[float]] = [[] for _ in encoded]
    # Kelompokkan teks sepanjang serupa supaya padding tidak meledak ke teks
    # terpanjang (batch 32 teks campuran pernah memakai >8 GiB di Cloud Run).
    urutan = sorted(range(len(encoded)), key=lambda i: len(encoded[i]))
    pos = 0
    while pos < len(urutan):
        kelompok = [urutan[pos]]
        max_len = len(encoded[urutan[pos]])
        pos += 1
        while pos < len(urutan):
            calon = urutan[pos]
            panjang = len(encoded[calon])
            max_baru = max(max_len, panjang)
            if len(kelompok) >= 32 or max_baru * (len(kelompok) + 1) > EMBED_PADDED_TOKEN_BUDGET:
                break
            kelompok.append(calon)
            max_len = max_baru
            pos += 1
        vektor = _embed_kelompok(encoded, kelompok)
        for i, vec in zip(kelompok, vektor, strict=True):
            hasil[i] = vec
    return hasil


def _skor_satu(ids: list[int]) -> float:
    input_ids = np.array([ids], dtype=np.int64)
    attention_mask = np.ones_like(input_ids)
    feeds = RERANK.kotak(input_ids, attention_mask)
    outputs = RERANK.session.run(None, feeds)
    logit = float(outputs[0].reshape(-1)[0])
    return float(1.0 / (1.0 + np.exp(-logit)))


def rerank(query: str, texts: list[str]) -> list[float]:
    if not texts:
        return []
    encodings = [RERANK.tokenizer.encode(query, text) for text in texts]
    # Satu per satu, dari terpendek, supaya tidak padding ke teks terpanjang.
    urutan = sorted(range(len(encodings)), key=lambda i: len(encodings[i].ids))
    hasil = [0.0] * len(encodings)
    with RERANK.lock:
        for i in urutan:
            hasil[i] = _skor_satu(encodings[i].ids)
    return hasil


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt: str, *args: object) -> None:
        pass

    def _kirim(self, code: int, obj: object) -> None:
        isi = json.dumps(obj).encode("utf-8")
        self.send_response(code)
        self.send_header("content-type", "application/json")
        self.send_header("content-length", str(len(isi)))
        self.end_headers()
        self.wfile.write(isi)

    def _baca_json(self) -> object:
        try:
            panjang = int(self.headers.get("content-length", "0"))
        except ValueError as exc:
            raise ValueError("content-length tidak sah") from exc
        if panjang < 0 or panjang > MAKS_BODY_BYTES:
            raise ValueError("ukuran body tidak sah")
        return json.loads(self.rfile.read(panjang) or b"{}")

    def _terautorisasi(self, query: dict[str, list[str]]) -> bool:
        if not MODEL_API_KEY:
            return True
        header = self.headers.get("x-api-key", "")
        if header == MODEL_API_KEY:
            return True
        return query.get("key", [""])[0] == MODEL_API_KEY

    def do_GET(self) -> None:
        if urlparse(self.path).path == "/health":
            self._kirim(200, {"ok": True})
        else:
            self._kirim(404, {"error": "tidak ditemukan"})

    def do_POST(self) -> None:
        parsed = urlparse(self.path)
        if not self._terautorisasi(parse_qs(parsed.query)):
            self._kirim(401, {"error": "tidak diizinkan"})
        elif parsed.path == "/embed":
            self._tangani_embed()
        elif parsed.path == "/rerank":
            self._tangani_rerank()
        else:
            self._kirim(404, {"error": "tidak ditemukan"})

    def _tangani_embed(self) -> None:
        try:
            data = self._baca_json()
            if not isinstance(data, dict):
                raise ValueError("body harus objek JSON")
            texts = data.get("texts")
            if not isinstance(texts, list) or not all(isinstance(x, str) for x in texts):
                raise ValueError("texts harus daftar string")
            hasil = embed(texts)
        except Exception as exc:  # noqa: BLE001
            self._kirim(500, {"error": str(exc)})
            return
        self._kirim(200, {"embeddings": hasil})

    def _tangani_rerank(self) -> None:
        try:
            data = self._baca_json()
            if not isinstance(data, dict):
                raise ValueError("body harus objek JSON")
            query = data.get("query")
            texts = data.get("texts")
            if not isinstance(query, str):
                raise ValueError("query harus string")
            if not isinstance(texts, list) or not all(isinstance(x, str) for x in texts):
                raise ValueError("texts harus daftar string")
            hasil = rerank(query, texts)
        except Exception as exc:  # noqa: BLE001
            self._kirim(500, {"error": str(exc)})
            return
        self._kirim(200, {"scores": hasil})


if __name__ == "__main__":
    port = int(os.environ.get("PORT", "7860"))
    print(f"model server di http://0.0.0.0:{port}", flush=True)
    ThreadingHTTPServer(("0.0.0.0", port), Handler).serve_forever()
