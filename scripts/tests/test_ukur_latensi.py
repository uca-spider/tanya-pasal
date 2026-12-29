import json
from pathlib import Path

import httpx
import pytest

from scripts.ukur_latensi import (
    persentil,
    pilih_pertanyaan,
    ringkas,
    ukur_ttft,
)


def test_persentil_dan_ringkas() -> None:
    data = [10.0, 20.0, 30.0, 40.0]
    assert persentil(data, 0.50) == 25.0
    assert persentil(data, 0.95) == pytest.approx(38.5)
    assert persentil([], 0.50) == 0.0
    assert ringkas(data) == {
        "p50": 25.0,
        "p95": 38.5,
        "min": 10.0,
        "max": 40.0,
        "rata_rata": 25.0,
    }


def test_pilih_pertanyaan_mengambil_sampel_dalam_cakupan() -> None:
    butir = [
        {
            "id": f"q{i}",
            "pertanyaan": f"Pertanyaan {i}",
            "kategori": "di_luar_cakupan" if i % 5 == 0 else "biasa",
        }
        for i in range(30)
    ]
    retrieval, chat = pilih_pertanyaan(butir)
    assert len(retrieval) == 20
    assert len(chat) == 10
    assert all("Pertanyaan" in q for q in retrieval)
    assert all(int(q.split()[-1]) % 5 != 0 for q in chat)


def test_ukur_ttft_mengukur_sampai_token_pertama() -> None:
    sse = (
        'event: token\ndata: {"teks":""}\n\n'
        'event: token\ndata: {"teks":"Hak"}\n\n'
        'event: selesai\ndata: {"pasal_ids":["p1"],"ditolak":false}\n\n'
    )

    def handler(request: httpx.Request) -> httpx.Response:
        assert str(request.url) == "http://api.test/api/chat"
        return httpx.Response(200, content=sse.encode("utf-8"))

    client = httpx.Client(transport=httpx.MockTransport(handler))
    hasil = ukur_ttft(client, "http://api.test", "Apa hak cuti?")
    assert hasil >= 0.0


def test_ukur_ttft_memberi_petunjuk_saat_429() -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(429, json={"error": "terlalu banyak permintaan"})

    client = httpx.Client(transport=httpx.MockTransport(handler))
    with pytest.raises(RuntimeError, match="RATE_LIMIT_CHAT_PER_MINUTE"):
        ukur_ttft(client, "http://api.test", "x")


def test_ukur_ttft_gagal_bila_stream_tanpa_token() -> None:
    sse = 'event: selesai\ndata: {"pasal_ids":[],"ditolak":true}\n\n'

    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, content=sse.encode("utf-8"))

    client = httpx.Client(transport=httpx.MockTransport(handler))
    with pytest.raises(RuntimeError, match="tanpa token pertama"):
        ukur_ttft(client, "http://api.test", "x")


def test_jalankan_tanpa_chat_hanya_mengukur_retrieval() -> None:
    from scripts.ukur_latensi import jalankan

    def handler(request: httpx.Request) -> httpx.Response:
        assert request.url.path == "/api/retrieve"
        return httpx.Response(200, json={"ditolak": True, "hasil": []})

    client = httpx.Client(transport=httpx.MockTransport(handler))
    hasil = jalankan(client, "http://api.test", ["A?"], ["A?"], 3, 0)
    assert hasil["jumlah_retrieve"] == 3
    assert hasil["retrieve_ms"]["p95"] >= 0.0
    assert "ttft_ms" not in hasil
    assert "jumlah_chat" not in hasil


def test_ringkas_konfigurasi_mencatat_reranker_dan_mode(
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    from scripts.ukur_latensi import _ringkas_konfigurasi

    monkeypatch.setenv("RETRIEVAL_MODE", "vektor")
    monkeypatch.setenv("RERANKER_URL", "")
    monkeypatch.setenv("RETRIEVAL_FILTER_STATUS", "false")
    assert _ringkas_konfigurasi() == {
        "retrieval_mode": "vektor",
        "filter_status": "false",
        "reranker_aktif": False,
        "query_rewrite": "true",
        "query_relevance_check": "true",
    }


def test_muat_pertanyaan_dari_jsonl(tmp_path: Path) -> None:
    from scripts.ukur_latensi import muat_pertanyaan

    (tmp_path / "a.jsonl").write_text(
        json.dumps({"id": "a", "pertanyaan": "A?"}) + "\n\n",
        encoding="utf-8",
    )
    assert muat_pertanyaan(tmp_path) == [{"id": "a", "pertanyaan": "A?"}]
