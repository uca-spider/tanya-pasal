package llm

import (
	"strings"
	"testing"
)

func TestUraiRewrite(t *testing.T) {
	tests := []struct {
		nama     string
		teks     string
		ingin    string
		inginErr bool
	}{
		{"objek polos", `{"query":"syarat PKWT tertulis"}`, "syarat PKWT tertulis", false},
		{"dengan pagar kode", "```json\n{\"query\":\"  cuti tahunan  \"}\n```", "cuti tahunan", false},
		{"kalimat pembuka", "Berikut hasilnya: {\"query\":\"pesangon\"} selesai.", "pesangon", false},
		{"query kosong", `{"query":"   "}`, "", true},
		{"bukan json", "tidak ada json", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.nama, func(t *testing.T) {
			hasil, err := UraiRewrite(tt.teks)
			if tt.inginErr {
				if err == nil {
					t.Fatalf("UraiRewrite() error = nil, hasil = %q", hasil)
				}
				return
			}
			if err != nil {
				t.Fatalf("UraiRewrite() error = %v", err)
			}
			if hasil != tt.ingin {
				t.Errorf("hasil = %q, mau %q", hasil, tt.ingin)
			}
		})
	}
}

func TestUraiRelevansi(t *testing.T) {
	tests := []struct {
		nama     string
		teks     string
		relevan  bool
		query    string
		inginErr bool
	}{
		{
			nama:    "relevan",
			teks:    `{"relevan":true,"query_baru":""}`,
			relevan: true,
		},
		{
			nama:  "tidak relevan dengan kueri baru",
			teks:  "```json\n{\"relevan\": false, \"query_baru\": \" PKWT tertulis \"}\n```",
			query: "PKWT tertulis",
		},
		{
			nama:     "field relevan hilang",
			teks:     `{"query_baru":"x"}`,
			inginErr: true,
		},
		{
			nama:     "relevan bukan boolean",
			teks:     `{"relevan":"ya"}`,
			inginErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.nama, func(t *testing.T) {
			hasil, err := UraiRelevansi(tt.teks)
			if tt.inginErr {
				if err == nil {
					t.Fatalf("UraiRelevansi() error = nil, hasil = %+v", hasil)
				}
				return
			}
			if err != nil {
				t.Fatalf("UraiRelevansi() error = %v", err)
			}
			if hasil.Relevan != tt.relevan || hasil.QueryBaru != tt.query {
				t.Errorf("hasil = %+v, mau relevan=%v query=%q", hasil, tt.relevan, tt.query)
			}
		})
	}
}

func TestBangunPromptRewriteDanRelevansi(t *testing.T) {
	rewrite := BangunPromptRewrite("Berapa pesangon?")
	if !strings.Contains(rewrite.Pengguna, "Berapa pesangon?") || rewrite.Sistem == "" {
		t.Errorf("prompt rewrite tidak lengkap: %+v", rewrite)
	}
	relevansi := BangunPromptRelevansi("Berapa pesangon?", []KandidatRelevansi{{
		ID: "uu-27-2026-p1", Status: "berlaku", Peraturan: "UU No. 27 Tahun 2026", Nomor: "1", Teks: "Isi pasal.",
	}})
	for _, frasa := range []string{
		"Berapa pesangon?", "uu-27-2026-p1", "status: berlaku", "Isi pasal.",
	} {
		if !strings.Contains(relevansi.Pengguna, frasa) {
			t.Errorf("prompt relevansi tidak memuat %q: %s", frasa, relevansi.Pengguna)
		}
	}
}
