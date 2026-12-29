package retrieval

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/uca-spider/tanya-pasal/backend/internal/model"
)

type bm25Palsu struct {
	hasil []model.HasilBM25
	err   error
	query string
	topK  int
	opsi  OpsiCari
}

func (b *bm25Palsu) Cari(
	_ context.Context, query string, topK int, opsi OpsiCari,
) ([]model.HasilBM25, error) {
	b.query = query
	b.topK = topK
	b.opsi = opsi
	return b.hasil, b.err
}

type vektorPalsu struct {
	hasil []model.HasilVektor
	err   error
	query string
	topK  int
	opsi  OpsiCari
}

func (v *vektorPalsu) Cari(
	_ context.Context, query string, topK int, opsi OpsiCari,
) ([]model.HasilVektor, error) {
	v.query = query
	v.topK = topK
	v.opsi = opsi
	return v.hasil, v.err
}

func layananUji(bm25 *bm25Palsu, vektor *vektorPalsu) *Layanan {
	l, err := NewLayanan(bm25, vektor, KonfigurasiRetrieval{
		TopK:         20,
		FinalK:       5,
		RRFK:         60,
		MinScoreBM25: 0.05,
		MinScoreVek:  0.5,
	})
	if err != nil {
		panic(err)
	}
	return l
}

func TestLayananMenggabungkanDanMemotongFinalK(t *testing.T) {
	bm25 := &bm25Palsu{hasil: []model.HasilBM25{
		{PasalID: "p1", Status: "berlaku", Skor: 0.3},
		{PasalID: "p2", Status: "berlaku", Skor: 0.02}, // di bawah ambang
		{PasalID: "p3", Status: "dicabut", Skor: 0.1},
	}}
	vektor := &vektorPalsu{hasil: []model.HasilVektor{
		{PasalID: "p3", Status: "dicabut", Skor: 0.8},
		{PasalID: "p4", Status: "berlaku_bersyarat", Skor: 0.49}, // di bawah ambang
		{PasalID: "p5", Status: "berlaku", Skor: 0.7},
	}}
	layanan := layananUji(bm25, vektor)
	hasil, err := layanan.Ambil(context.Background(), "pesangon", 2)
	if err != nil {
		t.Fatalf("Ambil error = %v", err)
	}
	if bm25.query != "pesangon" || bm25.topK != 20 || vektor.query != "pesangon" || vektor.topK != 20 {
		t.Errorf("argumen jalur salah: bm25=%+v vektor=%+v", bm25, vektor)
	}
	if hasil.Ditolak || len(hasil.Hasil) != 2 {
		t.Fatalf("hasil = %+v, mau 2 item dan tidak ditolak", hasil)
	}
	if hasil.Hasil[0].PasalID != "p3" {
		t.Errorf("peringkat 1 = %q, mau p3", hasil.Hasil[0].PasalID)
	}
	for _, item := range hasil.Hasil {
		if item.PasalID == "p2" || item.PasalID == "p4" {
			t.Errorf("kandidat di bawah ambang lolos: %+v", item)
		}
	}
}

func TestLayananMenolakBilaSemuaDiBawahAmbang(t *testing.T) {
	bm25 := &bm25Palsu{hasil: []model.HasilBM25{{PasalID: "p1", Skor: 0.049}}}
	vektor := &vektorPalsu{hasil: []model.HasilVektor{{PasalID: "p2", Skor: 0.499}}}
	layanan := layananUji(bm25, vektor)
	hasil, err := layanan.Ambil(context.Background(), "di luar cakupan", 0)
	if err != nil {
		t.Fatalf("Ambil error = %v", err)
	}
	if !hasil.Ditolak || len(hasil.Hasil) != 0 || hasil.AlasanTolak == "" {
		t.Fatalf("hasil = %+v, mau ditolak", hasil)
	}
	if hasil.Hasil == nil {
		t.Error("Hasil harus slice kosong non-nil agar JSON menjadi []")
	}
}

func TestLayananMenerimaBilaSatuJalurLolos(t *testing.T) {
	bm25 := &bm25Palsu{hasil: nil}
	vektor := &vektorPalsu{hasil: []model.HasilVektor{{PasalID: "p1", Status: "berlaku", Skor: 0.7}}}
	hasil, err := layananUji(bm25, vektor).Ambil(context.Background(), "cuti", 0)
	if err != nil {
		t.Fatalf("Ambil error = %v", err)
	}
	if hasil.Ditolak || len(hasil.Hasil) != 1 || hasil.Hasil[0].PasalID != "p1" {
		t.Fatalf("hasil = %+v", hasil)
	}
}

func TestLayananErrorJalurDanQueryKosong(t *testing.T) {
	t.Run("bm25 gagal", func(t *testing.T) {
		bm25 := &bm25Palsu{err: errors.New("postgres mati")}
		_, err := layananUji(bm25, &vektorPalsu{}).Ambil(context.Background(), "x", 0)
		if err == nil || !strings.Contains(err.Error(), "postgres mati") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("vektor gagal", func(t *testing.T) {
		vektor := &vektorPalsu{err: errors.New("qdrant mati")}
		_, err := layananUji(&bm25Palsu{}, vektor).Ambil(context.Background(), "x", 0)
		if err == nil || !strings.Contains(err.Error(), "qdrant mati") {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("query kosong", func(t *testing.T) {
		bm25 := &bm25Palsu{}
		vektor := &vektorPalsu{}
		_, err := layananUji(bm25, vektor).Ambil(context.Background(), "   ", 0)
		if !errors.Is(err, ErrQueryKosong) {
			t.Fatalf("error = %v, mau ErrQueryKosong", err)
		}
		if bm25.query != "" || vektor.query != "" {
			t.Error("pencari tidak boleh dipanggil untuk query kosong")
		}
	})
}

func TestNewLayananValidasi(t *testing.T) {
	if _, err := NewLayanan(nil, &vektorPalsu{}, KonfigurasiRetrieval{TopK: 1, FinalK: 1, RRFK: 1}); err == nil {
		t.Error("bm25 nil harus error")
	}
	if _, err := NewLayanan(&bm25Palsu{}, nil, KonfigurasiRetrieval{TopK: 1, FinalK: 1, RRFK: 1}); err == nil {
		t.Error("vektor nil harus error")
	}
	if _, err := NewLayanan(&bm25Palsu{}, &vektorPalsu{}, KonfigurasiRetrieval{}); err == nil {
		t.Error("konfigurasi nol harus error")
	}
	if _, err := NewLayanan(&bm25Palsu{}, &vektorPalsu{}, KonfigurasiRetrieval{
		TopK: 1, FinalK: 1, RRFK: 1, Mode: "ngawur",
	}); err == nil {
		t.Error("mode tidak dikenal harus error")
	}
}

func TestMenyebutHukumDicabut(t *testing.T) {
	tests := []struct {
		query   string
		dicabut bool
	}{
		{"Berapa uang pesangon menurut UU 13 Tahun 2003 untuk masa kerja 5 tahun?", true},
		{"Menurut UU No. 13/2003, apa itu mogok kerja?", true},
		{"Menurut UU 6 Tahun 2023, apa itu PKWT?", true},
		{"Apa aturan Cipta Kerja soal alih daya?", true},
		{"Berapa ketentuan waktu kerja normal menurut UU 27 Tahun 2026?", false},
		{"Berapa lama hak cuti tahunan bagi pekerja/buruh?", false},
		{"Apa syarat membuat paspor baru?", false},
	}
	for _, tt := range tests {
		if got := menyebutHukumDicabut(tt.query); got != tt.dicabut {
			t.Errorf("menyebutHukumDicabut(%q) = %v, mau %v", tt.query, got, tt.dicabut)
		}
	}
}

func TestLayananFilterStatusHanyaUntukPertanyaanBaru(t *testing.T) {
	bm25 := &bm25Palsu{hasil: []model.HasilBM25{
		{PasalID: "lama", Status: "dicabut", Skor: 0.4},
		{PasalID: "baru", Status: "berlaku", Skor: 0.3},
	}}
	vektor := &vektorPalsu{hasil: []model.HasilVektor{
		{PasalID: "lama", Status: "dicabut", Skor: 0.9},
		{PasalID: "baru", Status: "berlaku", Skor: 0.7},
	}}
	layanan, err := NewLayanan(bm25, vektor, KonfigurasiRetrieval{
		TopK: 20, FinalK: 5, RRFK: 60,
		MinScoreBM25: 0.05, MinScoreVek: 0.5, FilterStatus: true,
	})
	if err != nil {
		t.Fatalf("NewLayanan() error = %v", err)
	}

	hasil, err := layanan.Ambil(context.Background(), "apa itu cuti tahunan", 0)
	if err != nil {
		t.Fatalf("Ambil error = %v", err)
	}
	if !bm25.opsi.TanpaDicabut || !vektor.opsi.TanpaDicabut {
		t.Error("opsi TanpaDicabut harus diteruskan ke kedua pencari")
	}
	if len(hasil.Hasil) != 1 || hasil.Hasil[0].PasalID != "baru" {
		t.Errorf("hasil = %+v, mau hanya pasal berlaku", hasil.Hasil)
	}

	// Pencari palsu tetap mengembalikan data lama; layanan menyaringnya.
	hasilLama, err := layanan.Ambil(
		context.Background(), "Menurut UU 13 Tahun 2003 apa itu cuti?", 0,
	)
	if err != nil {
		t.Fatalf("Ambil lama error = %v", err)
	}
	if bm25.opsi.TanpaDicabut || vektor.opsi.TanpaDicabut {
		t.Error("pertanyaan tentang hukum dicabut tidak boleh disaring")
	}
	if len(hasilLama.Hasil) == 0 || hasilLama.Hasil[0].PasalID != "lama" {
		t.Errorf("hasil lama = %+v, mau pasal dicabut ikut", hasilLama.Hasil)
	}
}

func TestLayananModeVektorTidakMemanggilBM25(t *testing.T) {
	bm25 := &bm25Palsu{hasil: []model.HasilBM25{{PasalID: "bm25", Skor: 1}}}
	vektor := &vektorPalsu{hasil: []model.HasilVektor{
		{PasalID: "vektor", Status: "berlaku", Skor: 0.8},
	}}
	layanan, err := NewLayanan(bm25, vektor, KonfigurasiRetrieval{
		Mode: ModeVektor, TopK: 20, FinalK: 5, RRFK: 60,
		MinScoreBM25: 0.05, MinScoreVek: 0.5,
	})
	if err != nil {
		t.Fatalf("NewLayanan() error = %v", err)
	}
	hasil, err := layanan.Ambil(context.Background(), "cuti", 0)
	if err != nil {
		t.Fatalf("Ambil error = %v", err)
	}
	if bm25.query != "" {
		t.Error("BM25 tidak boleh dipanggil pada mode vektor")
	}
	if len(hasil.Hasil) != 1 || hasil.Hasil[0].PasalID != "vektor" {
		t.Errorf("hasil = %+v", hasil.Hasil)
	}
	if hasil.Hasil[0].SkorBM25 != nil || hasil.Hasil[0].SkorVektor == nil {
		t.Errorf("skor jalur = %+v", hasil.Hasil[0])
	}
}

type rerankerPalsu struct {
	skor  []float64
	err   error
	query string
	teks  []string
}

func (r *rerankerPalsu) Nilai(
	_ context.Context, query string, texts []string,
) ([]float64, error) {
	r.query = query
	r.teks = append([]string(nil), texts...)
	return r.skor, r.err
}

type konteksPalsu struct {
	pasal []model.PasalLengkap
	ids   []string
}

func (k *konteksPalsu) AmbilKonteks(
	_ context.Context, ids []string,
) ([]model.PasalLengkap, error) {
	k.ids = append([]string(nil), ids...)
	hasil := make([]model.PasalLengkap, 0, len(ids))
	for _, id := range ids {
		for _, p := range k.pasal {
			if p.ID == id {
				hasil = append(hasil, p)
			}
		}
	}
	return hasil, nil
}

func TestLayananRerankerMengurutkanUlangDanMenolak(t *testing.T) {
	bm25 := &bm25Palsu{hasil: []model.HasilBM25{
		{PasalID: "p1", Status: "berlaku", Skor: 0.3},
		{PasalID: "p2", Status: "berlaku", Skor: 0.2},
	}}
	vektor := &vektorPalsu{hasil: []model.HasilVektor{
		{PasalID: "p1", Status: "berlaku", Skor: 0.8},
		{PasalID: "p2", Status: "berlaku", Skor: 0.7},
	}}
	reranker := &rerankerPalsu{skor: []float64{0.2, 0.9}}
	konteks := &konteksPalsu{pasal: []model.PasalLengkap{
		{ID: "p1", NomorPasal: "1", Teks: "teks satu"},
		{ID: "p2", NomorPasal: "2", Teks: "teks dua"},
	}}
	layanan, err := NewLayanan(bm25, vektor, KonfigurasiRetrieval{
		TopK: 20, FinalK: 5, RerankK: 20, RRFK: 60,
		MinScoreBM25: 0.05, MinScoreVek: 0.5,
	}, DenganReranker(reranker, konteks, 0.3))
	if err != nil {
		t.Fatalf("NewLayanan() error = %v", err)
	}
	hasil, err := layanan.Ambil(context.Background(), "cuti", 0)
	if err != nil {
		t.Fatalf("Ambil error = %v", err)
	}
	if len(hasil.Hasil) != 1 || hasil.Hasil[0].PasalID != "p2" {
		t.Fatalf("hasil = %+v, mau hanya p2 di atas ambang", hasil.Hasil)
	}
	if hasil.Hasil[0].SkorReranker == nil || *hasil.Hasil[0].SkorReranker != 0.9 {
		t.Errorf("skor reranker = %v", hasil.Hasil[0].SkorReranker)
	}
	if reranker.query != "cuti" || len(reranker.teks) != 2 {
		t.Errorf("argumen reranker = %q/%d", reranker.query, len(reranker.teks))
	}
	if !strings.Contains(reranker.teks[0], "teks satu") {
		t.Errorf("teks kandidat = %q", reranker.teks[0])
	}

	reranker.skor = []float64{0.1, 0.2}
	hasil, err = layanan.Ambil(context.Background(), "cuti", 0)
	if err != nil {
		t.Fatalf("Ambil ditolak error = %v", err)
	}
	if !hasil.Ditolak || len(hasil.Hasil) != 0 || hasil.AlasanTolak == "" {
		t.Errorf("hasil = %+v, mau ditolak semua di bawah ambang reranker", hasil)
	}
}

func TestLayananRerankerMeneruskanError(t *testing.T) {
	bm25 := &bm25Palsu{hasil: []model.HasilBM25{{PasalID: "p1", Status: "berlaku", Skor: 0.3}}}
	vektor := &vektorPalsu{}
	reranker := &rerankerPalsu{err: errors.New("server reranker mati")}
	konteks := &konteksPalsu{pasal: []model.PasalLengkap{{ID: "p1", Teks: "teks"}}}
	layanan, err := NewLayanan(bm25, vektor, KonfigurasiRetrieval{
		TopK: 20, FinalK: 5, RRFK: 60, MinScoreBM25: 0.05, MinScoreVek: 0.5,
	}, DenganReranker(reranker, konteks, 0.3))
	if err != nil {
		t.Fatalf("NewLayanan() error = %v", err)
	}
	_, err = layanan.Ambil(context.Background(), "cuti", 0)
	if err == nil || !strings.Contains(err.Error(), "reranker") {
		t.Fatalf("error = %v, mau mengandung reranker", err)
	}
}
