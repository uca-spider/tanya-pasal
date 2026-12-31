package retrieval

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/uca-spider/tanya-pasal/backend/internal/model"
)

// ErrQueryKosong dikembalikan bila pertanyaan kosong.
var ErrQueryKosong = errors.New("query tidak boleh kosong")

// PencariBM25 adalah kontrak jalur full-text search.
type PencariBM25 interface {
	Cari(ctx context.Context, query string, topK int, opsi OpsiCari) ([]model.HasilBM25, error)
}

// PencariVektor adalah kontrak jalur pencarian vektor.
type PencariVektor interface {
	Cari(ctx context.Context, query string, topK int, opsi OpsiCari) ([]model.HasilVektor, error)
}

// OpsiCari membawa filter status yang diterapkan di sisi pencari.
type OpsiCari struct {
	TanpaDicabut bool
}

// PenyediaKonteks mengambil teks pasal untuk bahan reranker.
type PenyediaKonteks interface {
	AmbilKonteks(ctx context.Context, ids []string) ([]model.PasalLengkap, error)
}

// ModeRetrieval menentukan jalur pencarian yang dipakai.
type ModeRetrieval string

const (
	// ModeHybrid memakai BM25 dan vektor lalu RRF.
	ModeHybrid ModeRetrieval = "hybrid"
	// ModeVektor hanya memakai jalur vektor.
	ModeVektor ModeRetrieval = "vektor"
)

// KonfigurasiRetrieval mengatur topK per jalur, jumlah akhir, dan ambang.
type KonfigurasiRetrieval struct {
	Mode         ModeRetrieval
	TopK         int
	FinalK       int
	RerankK      int
	RRFK         int
	MinScoreBM25 float64
	MinScoreVek  float64
	FilterStatus bool
}

// OpsiLayanan mengatur dependensi opsional layanan retrieval.
type OpsiLayanan func(*Layanan) error

// DenganReranker memasang reranker cross-encoder beserta penyedia teks kandidat.
func DenganReranker(
	reranker Reranker, konteks PenyediaKonteks, minScore float64,
) OpsiLayanan {
	return func(l *Layanan) error {
		if reranker == nil {
			return errors.New("retrieval: reranker tidak boleh nil")
		}
		if konteks == nil {
			return errors.New("retrieval: penyedia konteks tidak boleh nil")
		}
		l.reranker = reranker
		l.konteks = konteks
		l.minScoreReranker = minScore
		return nil
	}
}

// Layanan menjalankan hybrid search, rerank opsional, dan memutuskan penolakan.
type Layanan struct {
	bm25             PencariBM25
	vektor           PencariVektor
	cfg              KonfigurasiRetrieval
	reranker         Reranker
	konteks          PenyediaKonteks
	minScoreReranker float64
}

// NewLayanan membuat layanan retrieval dari kedua pencari dan opsi tambahan.
func NewLayanan(
	bm25 PencariBM25, vektor PencariVektor, cfg KonfigurasiRetrieval, opsi ...OpsiLayanan,
) (*Layanan, error) {
	if bm25 == nil || vektor == nil {
		return nil, errors.New("pencari BM25 dan vektor wajib diisi")
	}
	if cfg.TopK <= 0 || cfg.FinalK <= 0 || cfg.RRFK <= 0 {
		return nil, errors.New("TopK, FinalK, dan RRFK harus positif")
	}
	if cfg.Mode == "" {
		cfg.Mode = ModeHybrid
	}
	if cfg.Mode != ModeHybrid && cfg.Mode != ModeVektor {
		return nil, fmt.Errorf("mode retrieval tidak dikenal: %q", cfg.Mode)
	}
	if cfg.RerankK <= 0 {
		cfg.RerankK = cfg.TopK
	}
	layanan := &Layanan{bm25: bm25, vektor: vektor, cfg: cfg}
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

type hasilJalur[T any] struct {
	data []T
	err  error
}

var polaHukumDicabut = regexp.MustCompile(
	`(?i)(?:\buu\b|undang[- ]undang)[\s-]*(?:no\.?[\s-]*|nomor[\s-]*)?` +
		`(?:13[\s-]*(?:/[\s-]*2003|tahun[\s-]*2003)|6[\s-]*(?:/[\s-]*2023|tahun[\s-]*2023))`,
)

var polaCiptaKerja = regexp.MustCompile(`(?i)\bcipta[\s-]+kerja\b`)

// menyebutHukumDicabut benar bila pertanyaan secara eksplisit menanyakan
// peraturan yang sudah dicabut (UU 13/2003 atau UU 6/2023). Pertanyaan seperti
// ini boleh mengambil pasal berstatus dicabut; pertanyaan lain disaring agar
// tidak dijawab dari aturan lama.
func menyebutHukumDicabut(query string) bool {
	return polaHukumDicabut.MatchString(query) || polaCiptaKerja.MatchString(query)
}

// Ambil menjalankan jalur pencarian sesuai mode, menyaring kandidat di bawah
// ambang skor mentah masing-masing, menggabungkannya dengan RRF, lalu
// mererangking ulang dengan reranker bila terpasang.
// finalK <= 0 berarti memakai nilai dari konfigurasi.
func (l *Layanan) Ambil(ctx context.Context, query string, finalK int) (model.HasilRetrieval, error) {
	if strings.TrimSpace(query) == "" {
		return model.HasilRetrieval{}, ErrQueryKosong
	}
	if finalK <= 0 {
		finalK = l.cfg.FinalK
	}
	tanpaDicabut := l.cfg.FilterStatus && !menyebutHukumDicabut(query)
	opsi := OpsiCari{TanpaDicabut: tanpaDicabut}

	var resBM25 []model.HasilBM25
	var resVektor []model.HasilVektor
	if l.cfg.Mode == ModeVektor {
		data, err := l.vektor.Cari(ctx, query, l.cfg.TopK, opsi)
		if err != nil {
			return model.HasilRetrieval{}, fmt.Errorf("retrieval jalur vektor: %w", err)
		}
		resVektor = data
	} else {
		ctxCari, batal := context.WithCancel(ctx)
		defer batal()
		chBM25 := make(chan hasilJalur[model.HasilBM25], 1)
		chVektor := make(chan hasilJalur[model.HasilVektor], 1)
		go func() {
			data, err := l.bm25.Cari(ctxCari, query, l.cfg.TopK, opsi)
			chBM25 <- hasilJalur[model.HasilBM25]{data: data, err: err}
		}()
		go func() {
			data, err := l.vektor.Cari(ctxCari, query, l.cfg.TopK, opsi)
			chVektor <- hasilJalur[model.HasilVektor]{data: data, err: err}
		}()

		for selesai := 0; selesai < 2; selesai++ {
			select {
			case resBM := <-chBM25:
				if resBM.err != nil {
					batal()
					return model.HasilRetrieval{}, fmt.Errorf("retrieval jalur bm25: %w", resBM.err)
				}
				resBM25 = resBM.data
			case resVek := <-chVektor:
				if resVek.err != nil {
					batal()
					return model.HasilRetrieval{}, fmt.Errorf("retrieval jalur vektor: %w", resVek.err)
				}
				resVektor = resVek.data
			case <-ctx.Done():
				batal()
				return model.HasilRetrieval{}, fmt.Errorf("retrieval dibatalkan: %w", ctx.Err())
			}
		}
	}

	if tanpaDicabut {
		resBM25 = saringStatusDicabutBM25(resBM25)
		resVektor = saringStatusDicabutVektor(resVektor)
	}
	bm25Lolos := saring(
		resBM25,
		l.cfg.MinScoreBM25,
		func(item model.HasilBM25) float64 { return item.Skor },
	)
	vektorLolos := saring(
		resVektor,
		l.cfg.MinScoreVek,
		func(item model.HasilVektor) float64 { return item.Skor },
	)
	if len(bm25Lolos) == 0 && len(vektorLolos) == 0 {
		return model.HasilRetrieval{
			Query:       query,
			Ditolak:     true,
			AlasanTolak: "tidak ada kandidat di atas ambang relevansi",
			Hasil:       []model.HasilPeringkat{},
		}, nil
	}

	gabungan := GabungkanRRF(l.cfg.RRFK, bm25Lolos, vektorLolos)
	if l.reranker != nil {
		return l.rerankan(ctx, query, gabungan, finalK)
	}
	if len(gabungan) > finalK {
		gabungan = gabungan[:finalK]
	}
	return model.HasilRetrieval{
		Query:   query,
		Ditolak: false,
		Hasil:   gabungan,
	}, nil
}

func (l *Layanan) rerankan(
	ctx context.Context, query string, kandidat []model.HasilPeringkat, finalK int,
) (model.HasilRetrieval, error) {
	if len(kandidat) > l.cfg.RerankK {
		kandidat = kandidat[:l.cfg.RerankK]
	}
	ids := make([]string, 0, len(kandidat))
	for _, item := range kandidat {
		ids = append(ids, item.PasalID)
	}
	konteks, err := l.konteks.AmbilKonteks(ctx, ids)
	if err != nil {
		return model.HasilRetrieval{}, fmt.Errorf("retrieval ambil konteks reranker: %w", err)
	}
	peta := make(map[string]model.PasalLengkap, len(konteks))
	for _, p := range konteks {
		peta[p.ID] = p
	}
	teks := make([]string, len(kandidat))
	for i, item := range kandidat {
		p, ok := peta[item.PasalID]
		if !ok {
			return model.HasilRetrieval{}, fmt.Errorf(
				"retrieval: konteks pasal %s tidak ditemukan untuk reranker", item.PasalID,
			)
		}
		teks[i] = teksKandidatReranker(p)
	}
	skor, err := l.reranker.Nilai(ctx, query, teks)
	if err != nil {
		return model.HasilRetrieval{}, fmt.Errorf("retrieval reranker: %w", err)
	}
	if len(skor) != len(kandidat) {
		return model.HasilRetrieval{}, fmt.Errorf(
			"retrieval: jumlah skor reranker %d, seharusnya %d", len(skor), len(kandidat),
		)
	}

	type kandidatSkor struct {
		item model.HasilPeringkat
		skor float64
	}
	lolos := make([]kandidatSkor, 0, len(kandidat))
	for i, item := range kandidat {
		salinan := skor[i]
		item.SkorReranker = &salinan
		if salinan < l.minScoreReranker {
			continue
		}
		lolos = append(lolos, kandidatSkor{item: item, skor: salinan})
	}
	if len(lolos) == 0 {
		return model.HasilRetrieval{
			Query:       query,
			Ditolak:     true,
			AlasanTolak: "tidak ada kandidat di atas ambang relevansi reranker",
			Hasil:       []model.HasilPeringkat{},
		}, nil
	}
	sort.SliceStable(lolos, func(i, j int) bool {
		if lolos[i].skor != lolos[j].skor {
			return lolos[i].skor > lolos[j].skor
		}
		return lolos[i].item.PasalID < lolos[j].item.PasalID
	})
	if len(lolos) > finalK {
		lolos = lolos[:finalK]
	}
	hasil := make([]model.HasilPeringkat, 0, len(lolos))
	for i, item := range lolos {
		item.item.Peringkat = i + 1
		hasil = append(hasil, item.item)
	}
	return model.HasilRetrieval{
		Query:   query,
		Ditolak: false,
		Hasil:   hasil,
	}, nil
}

func teksKandidatReranker(p model.PasalLengkap) string {
	var b strings.Builder
	fmt.Fprintf(
		&b,
		"%s No. %d Tahun %d tentang %s. Pasal %s",
		p.Peraturan.Jenis, p.Peraturan.Nomor, p.Peraturan.Tahun,
		p.Peraturan.Judul, p.NomorPasal,
	)
	if p.NomorAyat > 0 {
		fmt.Fprintf(&b, " ayat (%d)", p.NomorAyat)
	}
	if p.Huruf != "" {
		fmt.Fprintf(&b, " huruf %s", p.Huruf)
	}
	b.WriteString("\n\n")
	b.WriteString(p.Teks)
	return b.String()
}

func saringStatusDicabutBM25(data []model.HasilBM25) []model.HasilBM25 {
	hasil := make([]model.HasilBM25, 0, len(data))
	for _, item := range data {
		if item.Status != "dicabut" {
			hasil = append(hasil, item)
		}
	}
	return hasil
}

func saringStatusDicabutVektor(data []model.HasilVektor) []model.HasilVektor {
	hasil := make([]model.HasilVektor, 0, len(data))
	for _, item := range data {
		if item.Status != "dicabut" {
			hasil = append(hasil, item)
		}
	}
	return hasil
}

func saring[T any](data []T, ambang float64, skor func(T) float64) []T {
	hasil := make([]T, 0, len(data))
	for _, item := range data {
		if skor(item) >= ambang {
			hasil = append(hasil, item)
		}
	}
	return hasil
}
