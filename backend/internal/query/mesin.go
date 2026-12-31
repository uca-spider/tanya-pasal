package query

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/uca-spider/tanya-pasal/backend/internal/llm"
	"github.com/uca-spider/tanya-pasal/backend/internal/model"
)

// keadaan adalah status eksplisit mesin alur query v2.
type keadaan int

const (
	keadaanRewrite keadaan = iota
	keadaanCari
	keadaanCekRelevansi
	keadaanRujukanSilang
	keadaanStatus
	keadaanSelesai
)

const (
	maksKandidatRelevansi = 5
	maksPanjangTeksNilai  = 700
	maksRujukanTambahan   = 5
)

// mesinQuery menjalankan satu permintaan chat melewati state machine v2 tanpa
// framework: rewrite -> hybrid search (+rerank di layanan retrieval) -> cek
// relevansi (ulangi maks. 2x) -> rujukan silang -> status -> siap generate.
type mesinQuery struct {
	layanan    *Layanan
	penalar    llm.Penalar
	pertanyaan string
	queryCari  string
	mulai      time.Time

	keadaan      keadaan
	ulang        int
	queryAsliTry bool
	konteks      []model.PasalLengkap
	ditolak      bool
}

func (m *mesinQuery) langkah(ctx context.Context) error {
	switch m.keadaan {
	case keadaanRewrite:
		return m.tahapRewrite(ctx)
	case keadaanCari:
		return m.tahapCari(ctx)
	case keadaanCekRelevansi:
		return m.tahapCekRelevansi(ctx)
	case keadaanRujukanSilang:
		return m.tahapRujukanSilang(ctx)
	case keadaanStatus:
		return m.tahapStatus()
	default:
		return fmt.Errorf("query: keadaan tidak dikenal %d", m.keadaan)
	}
}

func (m *mesinQuery) tahapRewrite(ctx context.Context) error {
	if m.layanan.cfg.Rewrite && m.penalar != nil {
		baru, err := tulisUlangKueri(ctx, m.penalar, m.pertanyaan)
		if err != nil {
			m.layanan.logger.Warn("query rewrite gagal, memakai pertanyaan asli", "error", err)
		} else if baru != "" {
			m.queryCari = baru
			// Teks pertanyaan tidak dicatat ke log; cukup panjangnya untuk
			// debug tanpa menyalin isi percakapan pengguna.
			m.layanan.logger.Debug(
				"kueri ditulis ulang",
				"panjang_asli", len([]rune(m.pertanyaan)),
				"panjang_baru", len([]rune(baru)),
			)
		}
	}
	m.keadaan = keadaanCari
	return nil
}

func (m *mesinQuery) tahapCari(ctx context.Context) error {
	hasil, err := m.layanan.retrieval.Ambil(ctx, m.queryCari, 0)
	if err != nil {
		return fmt.Errorf("query retrieval: %w", err)
	}
	if hasil.Ditolak || len(hasil.Hasil) == 0 {
		// Rewrite bisa menghasilkan kueri yang justru ditolak; coba pertanyaan
		// asli sekali sebelum memutuskan menolak.
		if !m.queryAsliTry && m.queryCari != m.pertanyaan {
			m.queryAsliTry = true
			m.queryCari = m.pertanyaan
			return nil
		}
		m.ditolak = true
		m.keadaan = keadaanSelesai
		return nil
	}

	ids := make([]string, 0, len(hasil.Hasil))
	for _, item := range hasil.Hasil {
		ids = append(ids, item.PasalID)
	}
	konteks, err := m.layanan.pasal.AmbilKonteks(ctx, ids)
	if err != nil {
		return fmt.Errorf("query ambil konteks: %w", err)
	}
	m.konteks = konteks
	m.keadaan = keadaanCekRelevansi
	return nil
}

func (m *mesinQuery) tahapCekRelevansi(ctx context.Context) error {
	if !m.layanan.cfg.CekRelevansi || m.penalar == nil {
		m.keadaan = keadaanRujukanSilang
		return nil
	}
	nilai, err := nilaiRelevansi(ctx, m.penalar, m.pertanyaan, m.konteks)
	if err != nil {
		// Kegagalan tugas bantu tidak boleh menggagalkan jawaban; lanjutkan
		// dengan kandidat yang sudah lolos ambang retrieval.
		m.layanan.logger.Warn("query cek relevansi gagal, lanjut dengan kandidat", "error", err)
		m.keadaan = keadaanRujukanSilang
		return nil
	}
	if nilai.Relevan {
		m.keadaan = keadaanRujukanSilang
		return nil
	}
	if m.ulang < m.layanan.cfg.MaksUlang {
		baru := nilai.QueryBaru
		if baru == "" {
			baru, err = tulisUlangKueri(ctx, m.penalar, m.pertanyaan)
			if err != nil {
				m.layanan.logger.Warn("query rewrite ulang gagal", "error", err)
				baru = ""
			}
		}
		if baru != "" && baru != m.queryCari {
			m.ulang++
			m.queryCari = baru
			m.layanan.logger.Info("kandidat belum relevan, ulangi pencarian", "ulang", m.ulang)
			m.keadaan = keadaanCari
			return nil
		}
	}
	m.ditolak = true
	m.keadaan = keadaanSelesai
	return nil
}

func (m *mesinQuery) tahapRujukanSilang(ctx context.Context) error {
	ada := make(map[string]struct{}, len(m.konteks))
	for _, p := range m.konteks {
		ada[p.ID] = struct{}{}
	}
	semuaDicabut := len(m.konteks) > 0
	for _, p := range m.konteks {
		if p.Status != "dicabut" {
			semuaDicabut = false
			break
		}
	}
	tambahan := make([]string, 0, maksRujukanTambahan)
	for _, p := range m.konteks {
		for _, id := range p.Dirujuk {
			if id == "" {
				continue
			}
			if _, ok := ada[id]; ok {
				continue
			}
			ada[id] = struct{}{}
			tambahan = append(tambahan, id)
			if len(tambahan) >= maksRujukanTambahan {
				break
			}
		}
		if len(tambahan) >= maksRujukanTambahan {
			break
		}
	}
	if len(tambahan) > 0 {
		rujukan, err := m.layanan.pasal.AmbilKonteks(ctx, tambahan)
		if err != nil {
			m.layanan.logger.Warn("query ambil pasal rujukan gagal", "error", err)
		} else {
			for _, p := range rujukan {
				// Rujukan ke pasal yang sudah dicabut hanya ikut bila seluruh
				// konteks memang tentang aturan lama; selain itu pasal dicabut
				// tidak boleh menggeser dasar jawaban aturan yang berlaku.
				if !semuaDicabut && p.Status == "dicabut" {
					continue
				}
				m.konteks = append(m.konteks, p)
			}
		}
	}
	m.keadaan = keadaanStatus
	return nil
}

func (m *mesinQuery) tahapStatus() error {
	// Filter status dicabut sudah dilakukan di lapisan retrieval sesuai query;
	// tahap ini menjaga konteks tidak kosong dan membiarkan status asli tiap
	// pasal (berlaku/berlaku_bersyarat/dicabut) diteruskan ke prompt.
	if len(m.konteks) == 0 {
		m.ditolak = true
	}
	m.keadaan = keadaanSelesai
	return nil
}

func tulisUlangKueri(ctx context.Context, penalar llm.Penalar, pertanyaan string) (string, error) {
	teks, err := penalar.Hasilkan(ctx, llm.BangunPromptRewrite(pertanyaan))
	if err != nil {
		return "", fmt.Errorf("query rewrite: %w", err)
	}
	baru, err := llm.UraiRewrite(teks)
	if err != nil {
		return "", err
	}
	if len([]rune(baru)) > 1000 {
		baru = string([]rune(baru)[:1000])
	}
	return baru, nil
}

func nilaiRelevansi(
	ctx context.Context, penalar llm.Penalar, pertanyaan string, konteks []model.PasalLengkap,
) (llm.HasilRelevansi, error) {
	jumlah := len(konteks)
	if jumlah > maksKandidatRelevansi {
		jumlah = maksKandidatRelevansi
	}
	kandidat := make([]llm.KandidatRelevansi, 0, jumlah)
	for _, p := range konteks[:jumlah] {
		kandidat = append(kandidat, llm.KandidatRelevansi{
			ID:     p.ID,
			Status: p.Status,
			Peraturan: fmt.Sprintf(
				"%s No. %d Tahun %d tentang %s",
				p.Peraturan.Jenis, p.Peraturan.Nomor, p.Peraturan.Tahun, p.Peraturan.Judul,
			),
			Nomor: p.NomorPasal,
			Teks:  potongTeks(p.Teks, maksPanjangTeksNilai),
		})
	}
	teks, err := penalar.Hasilkan(ctx, llm.BangunPromptRelevansi(pertanyaan, kandidat))
	if err != nil {
		return llm.HasilRelevansi{}, fmt.Errorf("query cek relevansi: %w", err)
	}
	hasil, err := llm.UraiRelevansi(teks)
	if err != nil {
		return llm.HasilRelevansi{}, err
	}
	return hasil, nil
}

func potongTeks(teks string, maks int) string {
	teks = strings.TrimSpace(teks)
	r := []rune(teks)
	if len(r) <= maks {
		return teks
	}
	return string(r[:maks]) + "..."
}
