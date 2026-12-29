package query

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/uca-spider/tanya-pasal/backend/internal/llm"
	"github.com/uca-spider/tanya-pasal/backend/internal/model"
)

type retrievalSkripPalsu struct {
	balasan map[string]model.HasilRetrieval
	error   map[string]error
	queries []string
}

func (r *retrievalSkripPalsu) Ambil(
	_ context.Context, query string, _ int,
) (model.HasilRetrieval, error) {
	r.queries = append(r.queries, query)
	if err := r.error[query]; err != nil {
		return model.HasilRetrieval{}, err
	}
	if hasil, ok := r.balasan[query]; ok {
		return hasil, nil
	}
	return model.HasilRetrieval{Query: query, Ditolak: true, Hasil: []model.HasilPeringkat{}}, nil
}

type pasalPetaPalsu struct {
	peta      map[string]model.PasalLengkap
	panggilan [][]string
	error     error
}

func (p *pasalPetaPalsu) AmbilKonteks(
	_ context.Context, ids []string,
) ([]model.PasalLengkap, error) {
	p.panggilan = append(p.panggilan, append([]string(nil), ids...))
	if p.error != nil {
		return nil, p.error
	}
	hasil := make([]model.PasalLengkap, 0, len(ids))
	for _, id := range ids {
		pasal, ok := p.peta[id]
		if !ok {
			return nil, errors.New("pasal tidak ada: " + id)
		}
		hasil = append(hasil, pasal)
	}
	return hasil, nil
}

type generatorV2Palsu struct {
	generatorPalsu
	penalar func(llm.Permintaan) (string, error)
	masuk   []llm.Permintaan
}

func (g *generatorV2Palsu) Hasilkan(
	_ context.Context, permintaan llm.Permintaan,
) (string, error) {
	g.masuk = append(g.masuk, permintaan)
	if g.penalar == nil {
		return "", errors.New("tidak ada skrip penalar")
	}
	return g.penalar(permintaan)
}

func buatLayananV2(
	t *testing.T,
	retrieval Pencari,
	pasal PenyimpanPasal,
	generator llm.Generator,
	cfg KonfigurasiQuery,
) *Layanan {
	t.Helper()
	layanan, err := NewLayanan(
		retrieval, pasal, generator, &pencatatPalsu{}, nil,
		DenganKonfigurasiQuery(cfg),
	)
	if err != nil {
		t.Fatalf("NewLayanan() error = %v", err)
	}
	return layanan
}

func TestDenganKonfigurasiQueryMenolakMaksUlangNegatif(t *testing.T) {
	_, err := NewLayanan(
		&retrievalPalsu{}, &pasalPalsu{}, &generatorPalsu{}, &pencatatPalsu{}, nil,
		DenganKonfigurasiQuery(KonfigurasiQuery{MaksUlang: -1}),
	)
	if err == nil || !strings.Contains(err.Error(), "MaksUlang") {
		t.Fatalf("error = %v, mau menolak MaksUlang negatif", err)
	}
}

func TestSiapkanV2RewriteLaluJawab(t *testing.T) {
	retrieval := &retrievalSkripPalsu{balasan: map[string]model.HasilRetrieval{
		"syarat PKWT tertulis bahasa Indonesia": {
			Query: "syarat PKWT tertulis bahasa Indonesia",
			Hasil: []model.HasilPeringkat{{PasalID: "p83", Status: "berlaku"}},
		},
	}}
	pasal := &pasalPetaPalsu{peta: map[string]model.PasalLengkap{
		"p83": konteksPasal("p83", "berlaku", "PKWT dibuat tertulis dengan bahasa Indonesia."),
	}}
	generator := &generatorV2Palsu{
		generatorPalsu: generatorPalsu{potongan: []string{"PKWT harus tertulis [[pasal:p83]]."}},
		penalar: func(p llm.Permintaan) (string, error) {
			if p.Sistem == llm.BangunPromptRewrite("x").Sistem {
				return `{"query":"syarat PKWT tertulis bahasa Indonesia"}`, nil
			}
			return `{"relevan":true,"query_baru":""}`, nil
		},
	}
	layanan := buatLayananV2(t, retrieval, pasal, generator, KonfigurasiQuery{
		Rewrite: true, CekRelevansi: true, MaksUlang: 2,
	})
	sesi, err := layanan.Siapkan(context.Background(), "Bagaimana syarat PKWT?")
	if err != nil {
		t.Fatalf("Siapkan() error = %v", err)
	}
	if got, want := retrieval.queries, []string{"syarat PKWT tertulis bahasa Indonesia"}; !samaString(got, want) {
		t.Errorf("query retrieval = %v, mau %v", got, want)
	}
	if len(generator.masuk) != 2 {
		t.Errorf("panggilan penalar = %d, mau 2 (rewrite + relevansi)", len(generator.masuk))
	}
	if !strings.Contains(generator.masuk[1].Pengguna, "p83") {
		t.Errorf("prompt relevansi tidak memuat kandidat: %s", generator.masuk[1].Pengguna)
	}
	var teks strings.Builder
	hasil, err := sesi.Alirkan(context.Background(), func(s string) error {
		teks.WriteString(s)
		return nil
	})
	if err != nil {
		t.Fatalf("Alirkan() error = %v", err)
	}
	if hasil.Teks != "PKWT harus tertulis [[pasal:p83]]." || teks.String() != hasil.Teks {
		t.Errorf("hasil = %+v, teks = %q", hasil, teks.String())
	}
}

func TestSiapkanV2UlangiPencarianSaatTidakRelevan(t *testing.T) {
	retrieval := &retrievalSkripPalsu{balasan: map[string]model.HasilRetrieval{
		"q awal": {
			Query: "q awal",
			Hasil: []model.HasilPeringkat{{PasalID: "p1", Status: "berlaku"}},
		},
		"q ulang": {
			Query: "q ulang",
			Hasil: []model.HasilPeringkat{{PasalID: "p2", Status: "berlaku"}},
		},
	}}
	pasal := &pasalPetaPalsu{peta: map[string]model.PasalLengkap{
		"p1": konteksPasal("p1", "berlaku", "Pasal satu."),
		"p2": konteksPasal("p2", "berlaku", "Pasal dua."),
	}}
	relevansiKe := 0
	generator := &generatorV2Palsu{
		generatorPalsu: generatorPalsu{potongan: []string{"Jawaban [[pasal:p2]]."}},
		penalar: func(p llm.Permintaan) (string, error) {
			if p.Sistem == llm.BangunPromptRewrite("x").Sistem {
				return `{"query":"q awal"}`, nil
			}
			relevansiKe++
			if relevansiKe == 1 {
				return `{"relevan":false,"query_baru":"q ulang"}`, nil
			}
			return `{"relevan":true,"query_baru":""}`, nil
		},
	}
	layanan := buatLayananV2(t, retrieval, pasal, generator, KonfigurasiQuery{
		Rewrite: true, CekRelevansi: true, MaksUlang: 2,
	})
	sesi, err := layanan.Siapkan(context.Background(), "pertanyaan awal")
	if err != nil {
		t.Fatalf("Siapkan() error = %v", err)
	}
	if got, want := retrieval.queries, []string{"q awal", "q ulang"}; !samaString(got, want) {
		t.Errorf("query retrieval = %v, mau %v", got, want)
	}
	if relevansiKe != 2 {
		t.Errorf("cek relevansi dipanggil %d kali, mau 2", relevansiKe)
	}
	if len(sesi.(*sesiChat).konteks) != 1 || sesi.(*sesiChat).konteks[0].ID != "p2" {
		t.Errorf("konteks akhir = %+v, mau p2", sesi.(*sesiChat).konteks)
	}
}

func TestSiapkanV2TolakSetelahBatasUlang(t *testing.T) {
	retrieval := &retrievalSkripPalsu{balasan: map[string]model.HasilRetrieval{
		"q awal": {
			Query: "q awal",
			Hasil: []model.HasilPeringkat{{PasalID: "p1", Status: "berlaku"}},
		},
		"q ulang": {
			Query: "q ulang",
			Hasil: []model.HasilPeringkat{{PasalID: "p2", Status: "berlaku"}},
		},
	}}
	pasal := &pasalPetaPalsu{peta: map[string]model.PasalLengkap{
		"p1": konteksPasal("p1", "berlaku", "Pasal satu."),
		"p2": konteksPasal("p2", "berlaku", "Pasal dua."),
	}}
	generator := &generatorV2Palsu{
		generatorPalsu: generatorPalsu{potongan: []string{"tidak boleh dipakai"}},
		penalar: func(p llm.Permintaan) (string, error) {
			if p.Sistem == llm.BangunPromptRewrite("x").Sistem {
				return `{"query":"q awal"}`, nil
			}
			return `{"relevan":false,"query_baru":"q ulang"}`, nil
		},
	}
	layanan := buatLayananV2(t, retrieval, pasal, generator, KonfigurasiQuery{
		Rewrite: true, CekRelevansi: true, MaksUlang: 1,
	})
	sesi, err := layanan.Siapkan(context.Background(), "pertanyaan di luar")
	if err != nil {
		t.Fatalf("Siapkan() error = %v", err)
	}
	if got, want := retrieval.queries, []string{"q awal", "q ulang"}; !samaString(got, want) {
		t.Errorf("query retrieval = %v, mau %v", got, want)
	}
	if len(retrieval.queries) != 2 {
		t.Errorf("jumlah retrieval = %d, mau 2 (awal + 1 ulang)", len(retrieval.queries))
	}
	hasil, err := sesi.Alirkan(context.Background(), func(string) error { return nil })
	if err != nil {
		t.Fatalf("Alirkan() error = %v", err)
	}
	if !hasil.Ditolak || hasil.Teks != PesanTidakDitemukan {
		t.Errorf("hasil = %+v, mau ditolak", hasil)
	}
	if generator.terpanggil {
		t.Error("generator tidak boleh dipanggil saat ditolak")
	}
}

func TestSiapkanV2RewriteDitolakFallbackKePertanyaanAsli(t *testing.T) {
	retrieval := &retrievalSkripPalsu{balasan: map[string]model.HasilRetrieval{
		"pertanyaan asli": {
			Query: "pertanyaan asli",
			Hasil: []model.HasilPeringkat{{PasalID: "p1", Status: "berlaku"}},
		},
	}}
	pasal := &pasalPetaPalsu{peta: map[string]model.PasalLengkap{
		"p1": konteksPasal("p1", "berlaku", "Pasal satu."),
	}}
	generator := &generatorV2Palsu{
		generatorPalsu: generatorPalsu{potongan: []string{"Jawaban [[pasal:p1]]."}},
		penalar: func(p llm.Permintaan) (string, error) {
			if p.Sistem == llm.BangunPromptRewrite("x").Sistem {
				return `{"query":"kueri jelek"}`, nil
			}
			return `{"relevan":true}`, nil
		},
	}
	layanan := buatLayananV2(t, retrieval, pasal, generator, KonfigurasiQuery{
		Rewrite: true, CekRelevansi: true, MaksUlang: 2,
	})
	if _, err := layanan.Siapkan(context.Background(), "pertanyaan asli"); err != nil {
		t.Fatalf("Siapkan() error = %v", err)
	}
	if got, want := retrieval.queries, []string{"kueri jelek", "pertanyaan asli"}; !samaString(got, want) {
		t.Errorf("query retrieval = %v, mau %v", got, want)
	}
}

func TestSiapkanV2ErrorTugasBantuTetapLanjut(t *testing.T) {
	retrieval := &retrievalSkripPalsu{balasan: map[string]model.HasilRetrieval{
		"apa hak": {
			Query: "apa hak",
			Hasil: []model.HasilPeringkat{{PasalID: "p1", Status: "berlaku"}},
		},
	}}
	pasal := &pasalPetaPalsu{peta: map[string]model.PasalLengkap{
		"p1": konteksPasal("p1", "berlaku", "Pasal satu."),
	}}
	panggilan := 0
	generator := &generatorV2Palsu{
		generatorPalsu: generatorPalsu{potongan: []string{"Jawaban [[pasal:p1]]."}},
		penalar: func(p llm.Permintaan) (string, error) {
			panggilan++
			if p.Sistem == llm.BangunPromptRewrite("x").Sistem {
				return "", errors.New("gemini timeout")
			}
			return "bukan json", nil
		},
	}
	layanan := buatLayananV2(t, retrieval, pasal, generator, KonfigurasiQuery{
		Rewrite: true, CekRelevansi: true, MaksUlang: 2,
	})
	sesi, err := layanan.Siapkan(context.Background(), "apa hak")
	if err != nil {
		t.Fatalf("Siapkan() error = %v", err)
	}
	if panggilan != 2 {
		t.Errorf("panggilan penalar = %d, mau 2", panggilan)
	}
	if got, want := retrieval.queries, []string{"apa hak"}; !samaString(got, want) {
		t.Errorf("query retrieval = %v, mau %v", got, want)
	}
	hasil, err := sesi.Alirkan(context.Background(), func(string) error { return nil })
	if err != nil {
		t.Fatalf("Alirkan() error = %v", err)
	}
	if hasil.Ditolak {
		t.Error("kegagalan tugas bantu tidak boleh menolak jawaban")
	}
}

func TestSiapkanV2MengikutiRujukanSilang(t *testing.T) {
	retrieval := &retrievalSkripPalsu{balasan: map[string]model.HasilRetrieval{
		"hak pekerja": {
			Query: "hak pekerja",
			Hasil: []model.HasilPeringkat{{PasalID: "p239", Status: "berlaku"}},
		},
	}}
	p239 := konteksPasal("p239", "berlaku", "Pekerja berhak atas uang pesangon.")
	p239.Dirujuk = []string{"p232-a2", "p232-a4", "p239"}
	pasal := &pasalPetaPalsu{peta: map[string]model.PasalLengkap{
		"p239":    p239,
		"p232-a2": konteksPasal("p232-a2", "berlaku", "Pesangon dihitung dua kali."),
		"p232-a4": konteksPasal("p232-a4", "berlaku", "Uang penggantian hak meliputi cuti."),
	}}
	generator := &generatorV2Palsu{
		generatorPalsu: generatorPalsu{potongan: []string{
			"Hak dihitung [[pasal:p232-a2]] dan [[pasal:p239]].",
		}},
		penalar: func(llm.Permintaan) (string, error) {
			return `{"relevan":true,"query_baru":""}`, nil
		},
	}
	layanan := buatLayananV2(t, retrieval, pasal, generator, KonfigurasiQuery{
		Rewrite: false, CekRelevansi: true, MaksUlang: 2,
	})
	sesi, err := layanan.Siapkan(context.Background(), "hak pekerja")
	if err != nil {
		t.Fatalf("Siapkan() error = %v", err)
	}
	if len(pasal.panggilan) != 2 {
		t.Fatalf("panggilan AmbilKonteks = %d, mau 2", len(pasal.panggilan))
	}
	if got, want := pasal.panggilan[1], []string{"p232-a2", "p232-a4"}; !samaString(got, want) {
		t.Errorf("rujukan yang diambil = %v, mau %v", got, want)
	}
	hasil, err := sesi.Alirkan(context.Background(), func(string) error { return nil })
	if err != nil {
		t.Fatalf("Alirkan() error = %v", err)
	}
	if got, want := hasil.PasalIDs, []string{"p232-a2", "p239"}; !samaString(got, want) {
		t.Errorf("PasalIDs = %v, mau %v", got, want)
	}
	if !strings.Contains(generator.req.Pengguna, "Pesangon dihitung dua kali.") {
		t.Error("teks pasal rujukan harus masuk prompt")
	}
}

func TestSiapkanV2TidakMengikutRujukanDicabutDariKonteksBerlaku(t *testing.T) {
	retrieval := &retrievalSkripPalsu{balasan: map[string]model.HasilRetrieval{
		"hak pekerja": {
			Query: "hak pekerja",
			Hasil: []model.HasilPeringkat{{PasalID: "p239", Status: "berlaku"}},
		},
	}}
	p239 := konteksPasal("p239", "berlaku", "Pekerja berhak atas uang pesangon.")
	p239.Dirujuk = []string{"lama", "baru"}
	pasal := &pasalPetaPalsu{peta: map[string]model.PasalLengkap{
		"p239": p239,
		"lama": konteksPasal("lama", "dicabut", "Aturan lama sudah dicabut."),
		"baru": konteksPasal("baru", "berlaku", "Aturan pelaksana yang berlaku."),
	}}
	generator := &generatorV2Palsu{
		generatorPalsu: generatorPalsu{potongan: []string{"Jawaban [[pasal:p239]] [[pasal:baru]]."}},
		penalar: func(llm.Permintaan) (string, error) {
			return `{"relevan":true,"query_baru":""}`, nil
		},
	}
	layanan := buatLayananV2(t, retrieval, pasal, generator, KonfigurasiQuery{
		Rewrite: false, CekRelevansi: true, MaksUlang: 2,
	})
	sesi, err := layanan.Siapkan(context.Background(), "hak pekerja")
	if err != nil {
		t.Fatalf("Siapkan() error = %v", err)
	}
	konteks := sesi.(*sesiChat).konteks
	if len(konteks) != 2 || konteks[0].ID != "p239" || konteks[1].ID != "baru" {
		t.Fatalf("konteks = %+v, mau p239 dan baru tanpa pasal dicabut", konteks)
	}
}

func TestSiapkanV2MengikutRujukanDicabutBilaKonteksSemuaDicabut(t *testing.T) {
	retrieval := &retrievalSkripPalsu{balasan: map[string]model.HasilRetrieval{
		"UU 13 2003 mogok kerja": {
			Query: "UU 13 2003 mogok kerja",
			Hasil: []model.HasilPeringkat{{PasalID: "lama-1", Status: "dicabut"}},
		},
	}}
	lama1 := konteksPasal("lama-1", "dicabut", "Mogok kerja adalah hak pekerja.")
	lama1.Dirujuk = []string{"lama-2"}
	pasal := &pasalPetaPalsu{peta: map[string]model.PasalLengkap{
		"lama-1": lama1,
		"lama-2": konteksPasal("lama-2", "dicabut", "Tata cara mogok kerja diatur lebih lanjut."),
	}}
	generator := &generatorV2Palsu{
		generatorPalsu: generatorPalsu{potongan: []string{"Aturan dicabut [[pasal:lama-1]]."}},
		penalar: func(llm.Permintaan) (string, error) {
			return `{"relevan":true,"query_baru":""}`, nil
		},
	}
	layanan := buatLayananV2(t, retrieval, pasal, generator, KonfigurasiQuery{
		Rewrite: false, CekRelevansi: true, MaksUlang: 2,
	})
	sesi, err := layanan.Siapkan(context.Background(), "UU 13 2003 mogok kerja")
	if err != nil {
		t.Fatalf("Siapkan() error = %v", err)
	}
	konteks := sesi.(*sesiChat).konteks
	if len(konteks) != 2 || konteks[1].ID != "lama-2" {
		t.Fatalf("konteks = %+v, mau rujukan dicabut ikut bila semua dicabut", konteks)
	}
}

func TestSiapkanV2TanpaPenalarTidakMenjalankanTugasBantu(t *testing.T) {
	retrieval := &retrievalPalsu{hasil: model.HasilRetrieval{
		Query: "apa",
		Hasil: []model.HasilPeringkat{{PasalID: "p1", Status: "berlaku"}},
	}}
	pasal := &pasalPalsu{konteks: []model.PasalLengkap{
		konteksPasal("p1", "berlaku", "Pasal satu."),
	}}
	layanan := buatLayananV2(t, retrieval, pasal, &generatorPalsu{
		potongan: []string{"Jawaban [[pasal:p1]]."},
	}, KonfigurasiQuery{Rewrite: true, CekRelevansi: true, MaksUlang: 2})
	if _, err := layanan.Siapkan(context.Background(), "apa"); err != nil {
		t.Fatalf("Siapkan() error = %v", err)
	}
	if retrieval.query != "apa" {
		t.Errorf("query = %q, mau apa", retrieval.query)
	}
}
