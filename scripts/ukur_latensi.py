"""Ukur latensi token pertama `/api/chat` dan retrieval `/api/retrieve`.

Dijalankan lewat `make latensi` saat backend hidup dan embedding sudah panas.
Satu panggilan pemanasan dilakukan untuk masing-masing jalur lalu tidak dihitung.
Hasil disimpan sebagai JSON bertanggal di `eval/results/`.
"""

from __future__ import annotations

import argparse
import json
import math
import os
import sys
import time
from collections.abc import Sequence
from datetime import UTC, datetime
from pathlib import Path
from typing import Any

import httpx

ROOT = Path(__file__).resolve().parent.parent
TESTSET_DIR = ROOT / "eval" / "testset"
RESULTS_DIR = ROOT / "eval" / "results"
KATEGORI_LUAR = "di_luar_cakupan"


def muat_env(path: Path) -> None:
    """Muat pasangan KEY=VALUE dari .env tanpa menimpa env yang sudah ada."""
    if not path.exists():
        return
    for baris in path.read_text(encoding="utf-8").splitlines():
        isi = baris.strip()
        if not isi or isi.startswith("#") or "=" not in isi:
            continue
        kunci, nilai = isi.split("=", 1)
        kunci = kunci.strip()
        if not kunci or not (kunci[0].isalpha() or kunci[0] == "_"):
            continue
        if not all(c.isalnum() or c == "_" for c in kunci):
            continue
        nilai = nilai.strip()
        if len(nilai) >= 2 and nilai[0] == nilai[-1] and nilai[0] in ("'", '"'):
            nilai = nilai[1:-1]
        os.environ.setdefault(kunci, nilai)


def muat_pertanyaan(path: Path) -> list[dict[str, Any]]:
    """Baca semua butir test set JSONL."""
    hasil: list[dict[str, Any]] = []
    for file in sorted(path.glob("*.jsonl")):
        for baris in file.read_text(encoding="utf-8").splitlines():
            if baris.strip():
                hasil.append(json.loads(baris))
    return hasil


def pilih_pertanyaan(butir: Sequence[dict[str, Any]]) -> tuple[list[str], list[str]]:
    """Ambil sampel pertanyaan retrieval dan chat dalam cakupan."""
    if not butir:
        raise SystemExit("GAGAL: test set kosong.")
    retrieval: list[str] = []
    for i in range(0, len(butir), max(1, len(butir) // 20)):
        item = butir[i]
        if isinstance(item.get("pertanyaan"), str):
            retrieval.append(item["pertanyaan"])
        if len(retrieval) >= 20:
            break
    chat = [
        item["pertanyaan"]
        for item in butir
        if item.get("kategori") != KATEGORI_LUAR and isinstance(item.get("pertanyaan"), str)
    ]
    if len(chat) < 10:
        raise SystemExit("GAGAL: butir dalam cakupan kurang dari 10.")
    return retrieval, chat[:10]


def persentil(nilai: Sequence[float], p: float) -> float:
    """Persentil dengan interpolasi linear; mengembalikan 0 bila kosong."""
    data = sorted(nilai)
    if not data:
        return 0.0
    posisi = (len(data) - 1) * p
    bawah = math.floor(posisi)
    atas = math.ceil(posisi)
    if bawah == atas:
        return data[bawah]
    pecahan = posisi - bawah
    return data[bawah] * (1 - pecahan) + data[atas] * pecahan


def ringkas(nilai: Sequence[float]) -> dict[str, float]:
    """Ringkas daftar latensi (ms) menjadi statistik yang dilaporkan."""
    if not nilai:
        return {"p50": 0.0, "p95": 0.0, "min": 0.0, "max": 0.0, "rata_rata": 0.0}
    return {
        "p50": round(persentil(nilai, 0.50), 1),
        "p95": round(persentil(nilai, 0.95), 1),
        "min": round(min(nilai), 1),
        "max": round(max(nilai), 1),
        "rata_rata": round(sum(nilai) / len(nilai), 1),
    }


def ukur_retrieve(client: httpx.Client, api_url: str, pertanyaan: str) -> float:
    """Kembalikan latensi satu panggilan /api/retrieve dalam milidetik."""
    url = f"{api_url}/api/retrieve"
    mulai = time.perf_counter()
    respons = client.post(url, json={"query": pertanyaan})
    if respons.status_code != 200:
        raise RuntimeError(f"{url} mengembalikan HTTP {respons.status_code}: {respons.text[:200]}")
    return (time.perf_counter() - mulai) * 1000


def ukur_ttft(client: httpx.Client, api_url: str, pertanyaan: str) -> float:
    """Ukur waktu sampai event token pertama SSE /api/chat (milidetik)."""
    url = f"{api_url}/api/chat"
    mulai = time.perf_counter()
    event: str | None = None
    data: list[str] = []
    with client.stream("POST", url, json={"query": pertanyaan}) as respons:
        if respons.status_code != 200:
            badan = respons.read().decode("utf-8", errors="replace")
            petunjuk = (
                " (naikkan RATE_LIMIT_CHAT_PER_MINUTE/BURST saat pengukuran)"
                if respons.status_code == 429
                else ""
            )
            raise RuntimeError(
                f"{url} mengembalikan HTTP {respons.status_code}{petunjuk}: {badan[:200]}"
            )
        for baris in respons.iter_lines():
            if baris == "":
                if event == "token":
                    try:
                        obj = json.loads("\n".join(data))
                    except json.JSONDecodeError:
                        obj = None
                    if isinstance(obj, dict) and isinstance(obj.get("teks"), str):
                        if obj["teks"].strip():
                            return (time.perf_counter() - mulai) * 1000
                elif event == "error":
                    raise RuntimeError(f"{url}: event error: {' '.join(data)[:200]}")
                event = None
                data = []
                continue
            if baris.startswith("event:"):
                event = baris[len("event:") :].strip()
            elif baris.startswith("data:"):
                data.append(baris[len("data:") :].lstrip())
    raise RuntimeError(f"{url}: stream berakhir tanpa token pertama")


def jalankan(
    client: httpx.Client,
    api_url: str,
    pertanyaan_retrieve: Sequence[str],
    pertanyaan_chat: Sequence[str],
    jumlah_retrieve: int,
    jumlah_chat: int,
) -> dict[str, Any]:
    """Jalankan pemanasan lalu ukur kedua jalur secara berurutan."""
    if not pertanyaan_retrieve or not pertanyaan_chat:
        raise ValueError("daftar pertanyaan tidak boleh kosong")

    if jumlah_retrieve < 0 or jumlah_chat < 0:
        raise ValueError("jumlah pengukuran tidak boleh negatif")

    # Pemanasan retrieval: pastikan embedding server dan koneksi DB sudah panas.
    ukur_retrieve(client, api_url, pertanyaan_retrieve[0])
    latensi_retrieve: list[float] = []
    for i in range(jumlah_retrieve):
        pertanyaan = pertanyaan_retrieve[i % len(pertanyaan_retrieve)]
        latensi_retrieve.append(ukur_retrieve(client, api_url, pertanyaan))

    hasil: dict[str, Any] = {
        "waktu": datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "api_url": api_url,
        "jumlah_retrieve": jumlah_retrieve,
        "retrieve_ms": ringkas(latensi_retrieve),
    }
    if jumlah_chat == 0:
        # Pengukuran TTFT butuh kuota LLM; retrieval tetap bisa diukur tanpa LLM.
        return hasil

    # Pemanasan chat: panggilan pertama tidak dihitung (cold start diabaikan).
    ukur_ttft(client, api_url, pertanyaan_chat[0])
    latensi_ttft: list[float] = []
    for i in range(jumlah_chat):
        pertanyaan = pertanyaan_chat[i % len(pertanyaan_chat)]
        latensi_ttft.append(ukur_ttft(client, api_url, pertanyaan))

    hasil["jumlah_chat"] = jumlah_chat
    hasil["ttft_ms"] = ringkas(latensi_ttft)
    return hasil


def _ringkas_konfigurasi() -> dict[str, Any]:
    """Snapshot konfigurasi non-rahasia agar hasil latensi bisa dibedakan."""

    def env(kunci: str) -> str:
        return os.environ.get(kunci, "").strip()

    return {
        "retrieval_mode": env("RETRIEVAL_MODE") or "hybrid",
        "filter_status": env("RETRIEVAL_FILTER_STATUS") or "true",
        "reranker_aktif": bool(env("RERANKER_URL")),
        "query_rewrite": env("QUERY_REWRITE") or "true",
        "query_relevance_check": env("QUERY_RELEVANCE_CHECK") or "true",
    }


def main(argv: list[str] | None = None) -> int:
    muat_env(ROOT / ".env")
    pengurai = argparse.ArgumentParser(description=__doc__)
    pengurai.add_argument("--api-url", default=os.environ.get("API_URL", "http://127.0.0.1:8000"))
    pengurai.add_argument("--jumlah-retrieve", type=int, default=20)
    pengurai.add_argument("--jumlah-chat", type=int, default=10)
    pengurai.add_argument("--output", type=Path, default=RESULTS_DIR)
    argumen = pengurai.parse_args(argv)

    try:
        butir = muat_pertanyaan(TESTSET_DIR)
        pertanyaan_retrieve, pertanyaan_chat = pilih_pertanyaan(butir)
        with httpx.Client(timeout=httpx.Timeout(120.0, connect=10.0)) as client:
            hasil = jalankan(
                client,
                argumen.api_url.rstrip("/"),
                pertanyaan_retrieve,
                pertanyaan_chat,
                argumen.jumlah_retrieve,
                argumen.jumlah_chat,
            )
        hasil["konfigurasi"] = _ringkas_konfigurasi()
        argumen.output.mkdir(parents=True, exist_ok=True)
        waktu = datetime.now(UTC).strftime("%Y%m%dT%H%M%SZ")
        path = argumen.output / f"latensi-{waktu}.json"
        path.write_text(json.dumps(hasil, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    except Exception as exc:  # noqa: BLE001 - CLI harus gagal dengan pesan jelas
        print(f"GAGAL: {exc}", file=sys.stderr)
        return 1

    print(f"Retrieval  ({argumen.jumlah_retrieve} panggilan): {hasil['retrieve_ms']}")
    if "ttft_ms" in hasil:
        print(f"TTFT chat  ({argumen.jumlah_chat} panggilan): {hasil['ttft_ms']}")
    else:
        print("TTFT chat  : dilewati (--jumlah-chat 0)")
    print(f"Hasil disimpan ke: {path}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
