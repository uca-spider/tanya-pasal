"""Jalankan demo lokal tanya-pasal dengan satu perintah (`make demo`).

Target Make ``demo`` sudah menyalakan PostgreSQL + Qdrant dan menjalankan
migrasi. Skrip ini menyiapkan dependency frontend bila perlu, membangun backend
Go, lalu menjalankan backend (port 8000) dan Next.js (port 3000) bersamaan.
Tekan Ctrl+C untuk menghentikan keduanya.
"""

from __future__ import annotations

import argparse
import os
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
FRONTEND = ROOT / "frontend"
DEFAULT_BACKEND_PORT = 8000
DEFAULT_FRONTEND_PORT = 3000


def muat_env(path: Path) -> dict[str, str]:
    """Baca .env menjadi environment anak tanpa menimpa env yang sudah ada."""
    env = dict(os.environ)
    if not path.exists():
        return env
    for baris in path.read_text(encoding="utf-8").splitlines():
        isi = baris.strip()
        if not isi or isi.startswith("#") or "=" not in isi:
            continue
        if isi.startswith("export "):
            isi = isi[len("export ") :].strip()
        kunci, nilai = isi.split("=", 1)
        kunci = kunci.strip()
        if not kunci or not (kunci[0].isalpha() or kunci[0] == "_"):
            continue
        if not all(c.isalnum() or c == "_" for c in kunci):
            continue
        nilai = nilai.strip()
        if len(nilai) >= 2 and nilai[0] == nilai[-1] and nilai[0] in ("'", '"'):
            nilai = nilai[1:-1]
        env.setdefault(kunci, nilai)
    return env


def port_terpakai(port: int) -> bool:
    """Kembalikan True bila ada proses yang menerima koneksi di port lokal."""
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.settimeout(0.2)
        return s.connect_ex(("127.0.0.1", port)) == 0


def tunggu_port(port: int, proses: subprocess.Popen[bytes], nama: str, timeout: float) -> None:
    """Tunggu port siap; gagal cepat bila proses anak sudah berhenti."""
    batas = time.monotonic() + timeout
    while time.monotonic() < batas:
        if proses.poll() is not None:
            raise SystemExit(f"GAGAL: {nama} berhenti sebelum port {port} siap.")
        if port_terpakai(port):
            return
        time.sleep(0.25)
    raise SystemExit(f"GAGAL: {nama} tidak membuka port {port} dalam {timeout:.0f} detik.")


def perintah_npm(args: list[str]) -> list[str]:
    """Susun perintah npm yang bisa dijalankan di Windows maupun POSIX."""
    npm = shutil.which("npm")
    if npm is None:
        raise SystemExit("GAGAL: npm tidak ditemukan di PATH.")
    if os.name == "nt":
        return ["cmd", "/c", npm, *args]
    return [npm, *args]


def hentikan(proses: subprocess.Popen[bytes] | None) -> None:
    """Hentikan proses beserta pohon anaknya."""
    if proses is None or proses.poll() is not None:
        return
    if os.name == "nt":
        subprocess.run(
            ["taskkill", "/PID", str(proses.pid), "/T", "/F"],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            check=False,
        )
    else:
        try:
            os.killpg(os.getpgid(proses.pid), signal.SIGTERM)
        except ProcessLookupError:
            pass
    try:
        proses.wait(timeout=5)
    except subprocess.TimeoutExpired:
        proses.kill()


def main(argv: list[str] | None = None) -> int:
    pengurai = argparse.ArgumentParser(description=__doc__)
    pengurai.add_argument("--backend-port", type=int, default=DEFAULT_BACKEND_PORT)
    pengurai.add_argument("--frontend-port", type=int, default=DEFAULT_FRONTEND_PORT)
    argumen = pengurai.parse_args(argv)

    if not (ROOT / ".env").exists():
        raise SystemExit("GAGAL: .env belum ada. Salin .env.example ke .env lalu isi konfigurasi.")
    if shutil.which("go") is None:
        raise SystemExit("GAGAL: go tidak ditemukan di PATH.")
    if shutil.which("npm") is None:
        raise SystemExit("GAGAL: npm tidak ditemukan di PATH.")
    for port, nama in (
        (argumen.backend_port, "backend"),
        (argumen.frontend_port, "frontend"),
    ):
        if port_terpakai(port):
            raise SystemExit(
                f"GAGAL: port {port} ({nama}) sudah dipakai. Hentikan proses itu lalu coba lagi."
            )

    env = muat_env(ROOT / ".env")
    env["PORT"] = str(argumen.backend_port)
    if "BACKEND_URL" not in env:
        env["BACKEND_URL"] = f"http://127.0.0.1:{argumen.backend_port}"

    if not (FRONTEND / "node_modules").exists():
        print("Memasang dependency frontend (npm ci)...", flush=True)
        subprocess.run(perintah_npm(["--prefix", "frontend", "ci"]), cwd=ROOT, env=env, check=True)

    temp_dir = Path(tempfile.gettempdir()) / "tanya-pasal-demo"
    temp_dir.mkdir(parents=True, exist_ok=True)
    exe = temp_dir / ("tanya-pasal-server.exe" if os.name == "nt" else "tanya-pasal-server")
    print("Membangun backend Go...", flush=True)
    subprocess.run(
        ["go", "build", "-C", "backend", "-o", str(exe), "./cmd/server"],
        cwd=ROOT,
        env=env,
        check=True,
    )

    proses: list[subprocess.Popen[bytes]] = []
    populasi = {}
    if os.name == "nt":
        populasi["creationflags"] = subprocess.CREATE_NEW_PROCESS_GROUP
    else:
        populasi["start_new_session"] = True
    backend: subprocess.Popen[bytes] | None = None
    frontend: subprocess.Popen[bytes] | None = None
    try:
        backend = subprocess.Popen([str(exe)], cwd=ROOT, env=env, **populasi)
        proses.append(backend)
        tunggu_port(argumen.backend_port, backend, "backend", timeout=60)

        env_frontend = dict(env)
        # Selalu lewat rewrite Next (/api/*) supaya browser tetap satu origin
        # dan tidak membutuhkan CORS di backend.
        env_frontend["NEXT_PUBLIC_API_URL"] = ""
        frontend = subprocess.Popen(
            perintah_npm(
                ["--prefix", "frontend", "run", "dev", "--", "--port", str(argumen.frontend_port)]
            ),
            cwd=ROOT,
            env=env_frontend,
            **populasi,
        )
        proses.append(frontend)
        tunggu_port(argumen.frontend_port, frontend, "frontend", timeout=120)

        print(
            f"\nDemo siap di http://localhost:{argumen.frontend_port}\n"
            "Tekan Ctrl+C untuk menghentikan backend dan frontend.\n",
            flush=True,
        )
        while True:
            for p in proses:
                kode = p.poll()
                if kode is not None:
                    raise SystemExit(f"GAGAL: proses demo berhenti dengan kode {kode}.")
            time.sleep(0.5)
    except KeyboardInterrupt:
        print("\nMenghentikan demo...", flush=True)
        return 0
    finally:
        for p in reversed(proses):
            hentikan(p)


if __name__ == "__main__":
    sys.exit(main())
