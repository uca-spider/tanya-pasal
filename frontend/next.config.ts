import type { NextConfig } from "next";

// Browser memanggil /api/* di origin yang sama; Next meneruskan ke backend Go.
// Dengan begitu smoke test lokal tidak butuh CORS dan kontrak API backend tetap.
const backendUrl = (process.env.BACKEND_URL ?? "http://127.0.0.1:8000").replace(
  /\/+$/,
  "",
);

const nextConfig: NextConfig = {
  reactStrictMode: true,
  // Kompresi bawaan Next menggumpalkan SSE sampai buffer penuh, sehingga
  // token pertama baru sampai ke browser setelah jawaban selesai. Backend
  // sudah mengirim header `x-accel-buffering: no`; matikan kompresi di sini
  // supaya streaming lewat rewrite tetap per token.
  compress: false,
  // Sembunyikan indikator dev Next di sudut kiri bawah supaya tampilan demo
  // dan tangkapan layar bersih.
  devIndicators: false,
  async rewrites() {
    return [
      {
        source: "/api/:path*",
        destination: `${backendUrl}/api/:path*`,
      },
    ];
  },
};

export default nextConfig;
