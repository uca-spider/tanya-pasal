"""Unduh model embedding dan reranker yang dipakai server model."""

from pathlib import Path

from huggingface_hub import hf_hub_download

ROOT = Path("/models")

MODELS = {
    "embedding": (
        "onnx-community/bge-m3-ONNX",
        [
            "onnx/model_quantized.onnx",
            "tokenizer.json",
            "tokenizer_config.json",
            "special_tokens_map.json",
            "config.json",
        ],
    ),
    "reranker": (
        "onnx-community/bge-reranker-v2-m3-ONNX",
        [
            "onnx/model_quantized.onnx",
            "tokenizer.json",
            "tokenizer_config.json",
            "special_tokens_map.json",
            "config.json",
        ],
    ),
}


def main() -> None:
    for nama, (repo, files) in MODELS.items():
        tujuan = ROOT / nama
        tujuan.mkdir(parents=True, exist_ok=True)
        for file in files:
            path = hf_hub_download(repo_id=repo, filename=file)
            isi = Path(path).read_bytes()
            target = tujuan / Path(file).name
            target.write_bytes(isi)
            print(f"{repo}/{file} -> {target} ({len(isi)} byte)")


if __name__ == "__main__":
    main()
