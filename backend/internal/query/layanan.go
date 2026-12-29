// Package query menjalankan alur query v2 sebagai state machine: rewrite,
// retrieval, cek relevansi, rujukan silang, status, lalu generate.
package query

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/uca-spider/tanya-pasal/backend/internal/llm"
	"github.com/uca-spider/tanya-pasal/backend/internal/model"
)

var (
	// ErrPertanyaanKosong dikembalikan bila pertanyaan kosong.
	ErrPertanyaanKosong = errors.New("pertanyaan tidak boleh kosong")
	// ErrLLMBelumDikonfigurasi dikembalikan bila LLM_API_KEY belum diisi.
	ErrLLMBelumDikonfigurasi = errors.New("layanan LLM belum dikonfigurasi")
)

// PesanTidakDitemukan adalah jawaban tetap saat retrieval menolak pertanyaan.
const PesanTidakDitemukan = "Maaf, aturan yang ditanyakan tidak ditemukan dalam korpus peraturan ketenagakerjaan yang tersedia."

// Pencari adalah kontrak retrieval yang dipakai alur query.
type Pencari interface {
	Ambil(ctx context.Context, query string, finalK int) (model.HasilRetrieval, error)
}

// PenyimpanPasal adalah kontrak pengambilan teks pasal untuk konteks.
type PenyimpanPasal interface {
	AmbilKonteks(ctx context.Context, ids []string) ([]model.PasalLengkap, error)
}

// PencatatChat adalah kontrak pencatatan pertanyaan ke chat_log.
type PencatatChat interface {
	CatatChat(ctx context.Context, catatan model.CatatanChat) error
}

// Sesi adalah satu pertanyaan yang sudah lolos retrieval dan siap dialirkan.
type Sesi interface {
	Alirkan(ctx context.Context, kirim func(teks string) error) (model.HasilChat, error)
}

// LayananChat adalah kontrak layanan yang dipakai handler HTTP.
type LayananChat interface {
	Siapkan(ctx context.Context, pertanyaan string) (Sesi, error)
}

// KonfigurasiQuery mengatur langkah opsional alur query v2.
type KonfigurasiQuery struct {
	Rewrite      bool
	CekRelevansi bool
	MaksUlang    int
}

// OpsiLayanan mengatur konfigurasi alur query.
type OpsiLayanan func(*Layanan) error

// DenganKonfigurasiQuery memasang konfigurasi alur query v2.
func DenganKonfigurasiQuery(cfg KonfigurasiQuery) OpsiLayanan {
	return func(l *Layanan) error {
		if cfg.MaksUlang < 0 {
			return errors.New("query: MaksUlang tidak boleh negatif")
		}
		l.cfg = cfg
		return nil
	}
}

// Layanan menjalankan alur query v2 sebagai state machine: rewrite, retrieval,
// cek relevansi, rujukan silang, lalu streaming jawaban dengan validasi sitasi.
type Layanan struct {
	retrieval Pencari
	pasal     PenyimpanPasal
	generator llm.Generator
	pencatat  PencatatChat
	logger    *slog.Logger
	cfg       KonfigurasiQuery
}

// NewLayanan membuat alur query v2. Generator boleh nil supaya server tetap bisa
// melayani /api/retrieve dan /api/pasal saat API key LLM belum tersedia.
func NewLayanan(
	retrieval Pencari,
	pasal PenyimpanPasal,
	generator llm.Generator,
	pencatat PencatatChat,
	logger *slog.Logger,
	opsi ...OpsiLayanan,
) (*Layanan, error) {
	if retrieval == nil {
		return nil, errors.New("query: layanan retrieval wajib diisi")
	}
	if pasal == nil {
		return nil, errors.New("query: penyimpan pasal wajib diisi")
	}
	if pencatat == nil {
		return nil, errors.New("query: pencatat chat wajib diisi")
	}
	if logger == nil {
		logger = slog.Default()
	}
	layanan := &Layanan{
		retrieval: retrieval,
		pasal:     pasal,
		generator: generator,
		pencatat:  pencatat,
		logger:    logger,
		cfg: KonfigurasiQuery{
			Rewrite:      true,
			CekRelevansi: true,
			MaksUlang:    2,
		},
	}
	for _, fn := range opsi {
		if fn == nil {
			continue
		}
		if err := fn(layanan); err != nil {
			return nil, err
		}
	}
	return layanan, nil
}

// Siapkan menjalankan state machine query v2 sampai konteks pasal siap
// dialirkan atau pertanyaan diputuskan ditolak.
func (l *Layanan) Siapkan(ctx context.Context, pertanyaan string) (Sesi, error) {
	pertanyaan = strings.TrimSpace(pertanyaan)
	if pertanyaan == "" {
		return nil, ErrPertanyaanKosong
	}
	if l.generator == nil {
		return nil, ErrLLMBelumDikonfigurasi
	}
	penalar, _ := l.generator.(llm.Penalar)
	mesin := &mesinQuery{
		layanan:    l,
		penalar:    penalar,
		pertanyaan: pertanyaan,
		queryCari:  pertanyaan,
		mulai:      time.Now(),
		keadaan:    keadaanRewrite,
	}
	for mesin.keadaan != keadaanSelesai {
		if err := mesin.langkah(ctx); err != nil {
			return nil, err
		}
	}
	sesi := &sesiChat{
		layanan:    l,
		pertanyaan: pertanyaan,
		mulai:      mesin.mulai,
		ids:        []string{},
		ditolak:    mesin.ditolak,
		konteks:    mesin.konteks,
	}
	if !sesi.ditolak {
		sesi.ids = make([]string, 0, len(mesin.konteks))
		for _, p := range mesin.konteks {
			sesi.ids = append(sesi.ids, p.ID)
		}
	}
	return sesi, nil
}

type sesiChat struct {
	layanan    *Layanan
	pertanyaan string
	mulai      time.Time
	ditolak    bool
	ids        []string
	konteks    []model.PasalLengkap
}

func (s *sesiChat) Alirkan(
	ctx context.Context, kirim func(teks string) error,
) (model.HasilChat, error) {
	if kirim == nil {
		return model.HasilChat{}, errors.New("query: callback kirim wajib diisi")
	}
	var jawaban strings.Builder
	var saringan *llm.SaringanSitasi
	defer func() {
		s.catat(jawaban.String())
	}()

	kirimPotongan := func(teks string) error {
		if teks == "" {
			return nil
		}
		if err := kirim(teks); err != nil {
			return fmt.Errorf("query kirim teks: %w", err)
		}
		jawaban.WriteString(teks)
		return nil
	}

	if s.ditolak {
		if err := kirimPotongan(PesanTidakDitemukan); err != nil {
			return model.HasilChat{}, err
		}
		return model.HasilChat{
			Teks:     PesanTidakDitemukan,
			PasalIDs: []string{},
			Ditolak:  true,
		}, nil
	}
	if s.layanan.generator == nil {
		return model.HasilChat{}, ErrLLMBelumDikonfigurasi
	}

	idsDiizinkan := make([]string, 0, len(s.konteks))
	for _, p := range s.konteks {
		idsDiizinkan = append(idsDiizinkan, p.ID)
	}
	saringan = llm.NewSaringanSitasi(idsDiizinkan, func(id string) {
		s.layanan.logger.Error("sitasi di luar konteks dibuang", "pasal_id", id)
	})

	if catatan := catatanSemuaDicabut(s.konteks); catatan != "" {
		if err := kirimPotongan(saringan.Tulis(catatan)); err != nil {
			return model.HasilChat{}, err
		}
	}

	permintaan := llm.BangunPrompt(s.pertanyaan, s.konteks)
	err := s.layanan.generator.Alirkan(ctx, permintaan, func(potongan string) error {
		return kirimPotongan(saringan.Tulis(potongan))
	})
	if err != nil {
		hasil := model.HasilChat{
			Teks:     jawaban.String(),
			PasalIDs: saringan.Sitasi(),
		}
		return hasil, fmt.Errorf("query generate: %w", err)
	}
	if err := kirimPotongan(saringan.Selesai()); err != nil {
		return model.HasilChat{}, err
	}

	hasil := model.HasilChat{
		Teks:     jawaban.String(),
		PasalIDs: saringan.Sitasi(),
	}
	return hasil, nil
}

func (s *sesiChat) catat(jawaban string) {
	if s.layanan.pencatat == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ids := make([]string, len(s.ids))
	copy(ids, s.ids)
	catatan := model.CatatanChat{
		Pertanyaan: s.pertanyaan,
		ChunkIDs:   ids,
		Jawaban:    jawaban,
		LatensiMS:  int(time.Since(s.mulai).Milliseconds()),
	}
	if err := s.layanan.pencatat.CatatChat(ctx, catatan); err != nil {
		s.layanan.logger.Warn("gagal mencatat chat", "error", err)
	}
}

// catatanSemuaDicabut menyiapkan pernyataan status yang pasti muncul bila
// seluruh konteks berasal dari pasal yang sudah dicabut. Isi penjelasan lama
// tetap diserahkan ke LLM, tetapi pernyataan statusnya tidak bergantung prompt.
func catatanSemuaDicabut(konteks []model.PasalLengkap) string {
	if len(konteks) == 0 {
		return ""
	}
	for _, p := range konteks {
		if p.Status != "dicabut" {
			return ""
		}
	}
	penanda := make([]string, 0, len(konteks))
	for _, p := range konteks {
		penanda = append(penanda, llm.FormatSitasi(p.ID))
	}
	return "Pasal-pasal yang ditemukan berstatus dicabut dan sudah tidak berlaku lagi " +
		strings.Join(penanda, " ") +
		". Aturan tersebut telah digantikan oleh UU No. 27 Tahun 2026 tentang Pelindungan Ketenagakerjaan.\n\n"
}
