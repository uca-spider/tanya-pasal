package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Penalar adalah kontrak LLM non-streaming untuk tugas bantu alur query v2:
// menulis ulang kueri pencarian dan memeriksa relevansi kandidat pasal.
type Penalar interface {
	Hasilkan(ctx context.Context, permintaan Permintaan) (string, error)
}

const promptSistemRewrite = `Anda adalah penulis ulang kueri pencarian untuk basis data peraturan ketenagakerjaan Indonesia.

Tugas Anda HANYA menulis ulang pertanyaan pengguna menjadi satu kueri pencarian yang ringkas dan padat kata kunci.

Aturan wajib:
1. Jangan menjawab pertanyaan pengguna.
2. Pertahankan maksud, batasan, dan angka yang disebut pengguna.
3. Tulis kepanjangan dari singkatan ketenagakerjaan yang lazim (PKWT, PKWTT, PHK, K3, SMK3, dan sejenisnya) agar cocok dengan teks peraturan.
4. Bila pengguna menyebut undang-undang atau nomor tahun, pertahankan penyebutan itu.
5. Balas HANYA dengan satu objek JSON valid tanpa teks lain: {"query": "..."}.`

const promptSistemRelevansi = `Anda adalah pemeriksa relevansi hasil pencarian peraturan ketenagakerjaan Indonesia.

Diberikan PERTANYAAN dan daftar KANDIDAT PASAL. Tentukan apakah kandidat tersebut cukup relevan sebagai dasar menjawab pertanyaan.

Aturan wajib:
1. Beri nilai relevan=true bila setidaknya satu kandidat membahas topik yang ditanyakan, walaupun belum memuat seluruh jawaban.
2. Beri nilai relevan=false hanya bila tidak ada kandidat yang membahas topik pertanyaan atau pertanyaan berada di luar cakupan peraturan ketenagakerjaan.
3. Bila relevan=false, tulis query_baru berupa kueri pencarian yang lebih baik untuk mencoba lagi. Bila relevan=true, query_baru boleh string kosong.
4. Jangan menjawab pertanyaan pengguna.
5. Balas HANYA dengan satu objek JSON valid tanpa teks lain: {"relevan": true, "query_baru": "..."}.`

// KandidatRelevansi adalah ringkasan satu pasal yang dinilai pada tahap cek relevansi.
type KandidatRelevansi struct {
	ID        string
	Status    string
	Peraturan string
	Nomor     string
	Teks      string
}

// HasilRewrite adalah keluaran terstruktur tahap rewrite kueri.
type HasilRewrite struct {
	Query string `json:"query"`
}

// HasilRelevansi adalah keluaran terstruktur tahap cek relevansi.
type HasilRelevansi struct {
	Relevan   bool   `json:"relevan"`
	QueryBaru string `json:"query_baru"`
}

// BangunPromptRewrite menyusun permintaan rewrite untuk satu pertanyaan pengguna.
func BangunPromptRewrite(pertanyaan string) Permintaan {
	pengguna := "PERTANYAAN:\n" + pertanyaan + "\n"
	return Permintaan{Sistem: promptSistemRewrite, Pengguna: pengguna}
}

// BangunPromptRelevansi menyusun permintaan cek relevansi untuk kandidat pasal.
func BangunPromptRelevansi(pertanyaan string, kandidat []KandidatRelevansi) Permintaan {
	var b strings.Builder
	b.WriteString("PERTANYAAN:\n")
	b.WriteString(pertanyaan)
	b.WriteString("\n\nKANDIDAT PASAL:\n")
	for i, k := range kandidat {
		fmt.Fprintf(&b, "\n[%d] pasal_id: %s\n", i+1, k.ID)
		fmt.Fprintf(&b, "status: %s\n", k.Status)
		if k.Peraturan != "" {
			fmt.Fprintf(&b, "peraturan: %s\n", k.Peraturan)
		}
		if k.Nomor != "" {
			fmt.Fprintf(&b, "nomor_pasal: %s\n", k.Nomor)
		}
		b.WriteString("teks:\n")
		b.WriteString(strings.TrimSpace(k.Teks))
		b.WriteString("\n")
	}
	return Permintaan{Sistem: promptSistemRelevansi, Pengguna: b.String()}
}

// UraiRewrite mengurai JSON keluaran tahap rewrite dan mengambil kueri barunya.
func UraiRewrite(teks string) (string, error) {
	obj, err := ambilObjekJSON(teks)
	if err != nil {
		return "", fmt.Errorf("llm rewrite: %w", err)
	}
	var hasil HasilRewrite
	if err := json.Unmarshal([]byte(obj), &hasil); err != nil {
		return "", fmt.Errorf("llm rewrite: JSON tidak sah: %w", err)
	}
	hasil.Query = strings.TrimSpace(hasil.Query)
	if hasil.Query == "" {
		return "", errors.New("llm rewrite: field query kosong")
	}
	return hasil.Query, nil
}

// UraiRelevansi mengurai JSON keluaran tahap cek relevansi.
func UraiRelevansi(teks string) (HasilRelevansi, error) {
	obj, err := ambilObjekJSON(teks)
	if err != nil {
		return HasilRelevansi{}, fmt.Errorf("llm relevansi: %w", err)
	}
	var mentah map[string]json.RawMessage
	if err := json.Unmarshal([]byte(obj), &mentah); err != nil {
		return HasilRelevansi{}, fmt.Errorf("llm relevansi: JSON tidak sah: %w", err)
	}
	rawRelevan, ok := mentah["relevan"]
	if !ok {
		return HasilRelevansi{}, errors.New("llm relevansi: field relevan tidak ada")
	}
	var relevan bool
	if err := json.Unmarshal(rawRelevan, &relevan); err != nil {
		return HasilRelevansi{}, fmt.Errorf("llm relevansi: field relevan harus boolean: %w", err)
	}
	var hasil HasilRelevansi
	hasil.Relevan = relevan
	if rawQuery, ada := mentah["query_baru"]; ada {
		var q string
		if err := json.Unmarshal(rawQuery, &q); err != nil {
			return HasilRelevansi{}, fmt.Errorf("llm relevansi: field query_baru harus string: %w", err)
		}
		hasil.QueryBaru = strings.TrimSpace(q)
	}
	return hasil, nil
}

// ambilObjekJSON mengambil objek JSON pertama dari teks, termasuk bila LLM
// membungkusnya dengan pagar kode markdown atau kalimat pembuka.
func ambilObjekJSON(teks string) (string, error) {
	teks = strings.TrimSpace(teks)
	if teks == "" {
		return "", errors.New("keluaran kosong")
	}
	if mulai := strings.Index(teks, "{"); mulai >= 0 {
		akhir := strings.LastIndex(teks, "}")
		if akhir > mulai {
			return teks[mulai : akhir+1], nil
		}
	}
	return "", errors.New("objek JSON tidak ditemukan")
}
