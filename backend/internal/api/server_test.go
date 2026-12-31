package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/uca-spider/tanya-pasal/backend/internal/model"
	"github.com/uca-spider/tanya-pasal/backend/internal/query"
	"github.com/uca-spider/tanya-pasal/backend/internal/retrieval"
)

type layananPalsu struct {
	hasil      model.HasilRetrieval
	err        error
	query      string
	finalK     int
	terpanggil bool
}

func (l *layananPalsu) Ambil(_ context.Context, query string, finalK int) (model.HasilRetrieval, error) {
	l.terpanggil = true
	l.query = query
	l.finalK = finalK
	return l.hasil, l.err
}

func loggerBisu() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func skorPtr(v float64) *float64 { return &v }

func TestRetrieveMengembalikanHasilBerperingkat(t *testing.T) {
	layanan := &layananPalsu{hasil: model.HasilRetrieval{
		Query: "pesangon",
		Hasil: []model.HasilPeringkat{
			{
				Peringkat:  1,
				PasalID:    "uu-27-2026-p156-a2",
				Status:     "berlaku",
				SkorRRF:    0.0325,
				SkorBM25:   skorPtr(0.2),
				SkorVektor: skorPtr(0.81),
			},
			{
				Peringkat:  2,
				PasalID:    "uu-27-2026-p157",
				Status:     "berlaku",
				SkorRRF:    0.016,
				SkorBM25:   nil,
				SkorVektor: skorPtr(0.6),
			},
		},
	}}
	handler := NewHandler(Deps{Retrieval: layanan, Logger: loggerBisu()})
	req := httptest.NewRequest(http.MethodPost, "/api/retrieve",
		strings.NewReader(`{"query":"  pesangon  ","final_k":3}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type = %q", ct)
	}
	if layanan.query != "pesangon" || layanan.finalK != 3 {
		t.Errorf("argumen layanan = %q/%d", layanan.query, layanan.finalK)
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode respons: %v", err)
	}
	if body["query"] != "pesangon" || body["ditolak"] != false {
		t.Errorf("body = %#v", body)
	}
	hasil, ok := body["hasil"].([]any)
	if !ok || len(hasil) != 2 {
		t.Fatalf("hasil = %#v", body["hasil"])
	}
	item0 := hasil[0].(map[string]any)
	if item0["pasal_id"] != "uu-27-2026-p156-a2" || item0["status"] != "berlaku" {
		t.Errorf("item0 = %#v", item0)
	}
	if item0["skor_bm25"] != 0.2 || item0["skor_vektor"] != 0.81 {
		t.Errorf("skor item0 = %#v", item0)
	}
	item1 := hasil[1].(map[string]any)
	if item1["skor_bm25"] != nil {
		t.Errorf("skor_bm25 item1 = %#v, mau null", item1["skor_bm25"])
	}
}

func TestRetrieveDitolakMengembalikanArrayKosong(t *testing.T) {
	layanan := &layananPalsu{hasil: model.HasilRetrieval{
		Query:       "resep kue",
		Ditolak:     true,
		AlasanTolak: "tidak ada kandidat di atas ambang relevansi",
		Hasil:       []model.HasilPeringkat{},
	}}
	handler := NewHandler(Deps{Retrieval: layanan, Logger: loggerBisu()})
	req := httptest.NewRequest(http.MethodPost, "/api/retrieve",
		strings.NewReader(`{"query":"resep kue"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Ditolak     bool             `json:"ditolak"`
		AlasanTolak string           `json:"alasan_tolak"`
		Hasil       []map[string]any `json:"hasil"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Ditolak || body.AlasanTolak == "" || body.Hasil == nil || len(body.Hasil) != 0 {
		t.Errorf("body = %+v", body)
	}
	if !strings.Contains(rec.Body.String(), `"hasil":[]`) {
		t.Errorf("respons harus memuat hasil:[]: %s", rec.Body.String())
	}
}

func TestRetrieveMenolakPermintaanTidakSah(t *testing.T) {
	tests := []struct {
		nama   string
		method string
		body   string
		status int
	}{
		{"json rusak", http.MethodPost, `{`, http.StatusBadRequest},
		{"field asing", http.MethodPost, `{"query":"x","asing":1}`, http.StatusBadRequest},
		{"dua objek", http.MethodPost, `{"query":"x"}{"query":"y"}`, http.StatusBadRequest},
		{"query kosong", http.MethodPost, `{"query":"   "}`, http.StatusBadRequest},
		{"query hilang", http.MethodPost, `{}`, http.StatusBadRequest},
		{"final_k negatif", http.MethodPost, `{"query":"x","final_k":-1}`, http.StatusBadRequest},
		{"final_k terlalu besar", http.MethodPost, `{"query":"x","final_k":101}`, http.StatusBadRequest},
		{"method salah", http.MethodGet, ``, http.StatusMethodNotAllowed},
		{"body raksasa", http.MethodPost, `{"query":"` + strings.Repeat("a", maxBodyBytes+10) + `"}`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.nama, func(t *testing.T) {
			layanan := &layananPalsu{}
			handler := NewHandler(Deps{Retrieval: layanan, Logger: loggerBisu()})
			req := httptest.NewRequest(tt.method, "/api/retrieve", strings.NewReader(tt.body))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tt.status {
				t.Fatalf("status = %d, mau %d, body = %s", rec.Code, tt.status, rec.Body.String())
			}
			if tt.status == http.StatusBadRequest && !strings.Contains(rec.Body.String(), `"error"`) {
				t.Errorf("body error tidak memuat error: %s", rec.Body.String())
			}
			if layanan.terpanggil {
				t.Error("layanan tidak boleh dipanggil untuk permintaan tidak sah")
			}
		})
	}
}

func TestRetrieveErrorInternalTidakMembocorkanDetail(t *testing.T) {
	layanan := &layananPalsu{err: errors.New("rahasia koneksi postgres")}
	handler := NewHandler(Deps{Retrieval: layanan, Logger: loggerBisu()})
	req := httptest.NewRequest(http.MethodPost, "/api/retrieve",
		strings.NewReader(`{"query":"pesangon"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "rahasia") {
		t.Errorf("detail error bocor: %s", rec.Body.String())
	}
}

func TestRetrieveErrQueryKosongDariLayanan(t *testing.T) {
	layanan := &layananPalsu{err: retrieval.ErrQueryKosong}
	handler := NewHandler(Deps{Retrieval: layanan, Logger: loggerBisu()})
	req := httptest.NewRequest(http.MethodPost, "/api/retrieve",
		strings.NewReader(`{"query":"x"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, mau 400", rec.Code)
	}
}

func TestRetrieveTanpaLayanan(t *testing.T) {
	handler := NewHandler(Deps{Logger: loggerBisu()})
	req := httptest.NewRequest(http.MethodPost, "/api/retrieve",
		strings.NewReader(`{"query":"x"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, mau 500", rec.Code)
	}
}

type layananAmbilCtx struct{}

func (l *layananAmbilCtx) Ambil(
	ctx context.Context, _ string, _ int,
) (model.HasilRetrieval, error) {
	<-ctx.Done()
	return model.HasilRetrieval{}, ctx.Err()
}

func TestRetrieveTimeoutMengembalikan504(t *testing.T) {
	handler := NewHandler(Deps{
		Retrieval:       &layananAmbilCtx{},
		RetrieveTimeout: 5 * time.Millisecond,
		Logger:          loggerBisu(),
	})
	req := httptest.NewRequest(http.MethodPost, "/api/retrieve",
		strings.NewReader(`{"query":"pesangon"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, mau 504, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("respons error harus no-store")
	}
}

func TestRetrieveRateLimitPerIPDanGlobal(t *testing.T) {
	t.Run("per IP", func(t *testing.T) {
		handler := NewHandler(Deps{
			Retrieval:                       &layananPalsu{},
			RateLimitRetrievePerMenit:       1,
			RateLimitRetrieveBurst:          1,
			RateLimitGlobalRetrievePerMenit: 100,
			RateLimitGlobalRetrieveBurst:    100,
			Logger:                          loggerBisu(),
		})
		kirim := func(ip string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodPost, "/api/retrieve",
				strings.NewReader(`{"query":"pesangon"}`))
			req.RemoteAddr = ip + ":1234"
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			return rec
		}
		if rec := kirim("203.0.113.1"); rec.Code != http.StatusOK {
			t.Fatalf("permintaan 1 status = %d", rec.Code)
		}
		if rec := kirim("203.0.113.1"); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("permintaan 2 status = %d, mau 429", rec.Code)
		}
		if rec := kirim("203.0.113.2"); rec.Code != http.StatusOK {
			t.Fatalf("IP lain status = %d, mau 200", rec.Code)
		}
	})

	t.Run("global", func(t *testing.T) {
		handler := NewHandler(Deps{
			Retrieval:                       &layananPalsu{},
			RateLimitRetrievePerMenit:       100,
			RateLimitRetrieveBurst:          100,
			RateLimitGlobalRetrievePerMenit: 1,
			RateLimitGlobalRetrieveBurst:    1,
			Logger:                          loggerBisu(),
		})
		kirim := func(ip string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodPost, "/api/retrieve",
				strings.NewReader(`{"query":"pesangon"}`))
			req.RemoteAddr = ip + ":1234"
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			return rec
		}
		if rec := kirim("203.0.113.1"); rec.Code != http.StatusOK {
			t.Fatalf("permintaan 1 status = %d", rec.Code)
		}
		if rec := kirim("203.0.113.2"); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("permintaan global 2 status = %d, mau 429", rec.Code)
		}
	})
}

type layananChatBlokir struct{}

func (l *layananChatBlokir) Siapkan(
	ctx context.Context, _ string,
) (query.Sesi, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestChatPrepareTimeoutMengembalikan504(t *testing.T) {
	handler := NewHandler(Deps{
		Chat:               &layananChatBlokir{},
		ChatPrepareTimeout: 5 * time.Millisecond,
		Logger:             loggerBisu(),
	})
	req := httptest.NewRequest(http.MethodPost, "/api/chat",
		strings.NewReader(`{"query":"cuti"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, mau 504, body = %s", rec.Code, rec.Body.String())
	}
}

func TestRequestIDDanAccessLogStruktur(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	handler := NewHandler(Deps{
		Retrieval: &layananPalsu{hasil: model.HasilRetrieval{
			Query: "rahasia pengguna",
			Hasil: []model.HasilPeringkat{},
		}},
		Logger: logger,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/retrieve?debug=1",
		strings.NewReader(`{"query":"rahasia pengguna"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	id := rec.Header().Get("X-Request-ID")
	if id == "" {
		t.Fatal("X-Request-ID harus diisi")
	}
	baris := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(baris) != 1 {
		t.Fatalf("jumlah log = %d, isi = %s", len(baris), buf.String())
	}
	var entri map[string]any
	if err := json.Unmarshal([]byte(baris[0]), &entri); err != nil {
		t.Fatalf("log bukan JSON: %v", err)
	}
	if entri["msg"] != "akses" || entri["path"] != "/api/retrieve" ||
		entri["request_id"] != id || entri["status"] != float64(http.StatusOK) {
		t.Errorf("entri log = %+v", entri)
	}
	if strings.Contains(buf.String(), "rahasia") {
		t.Errorf("teks query bocor ke log: %s", buf.String())
	}
}

func TestCacheHeaderEndpoint(t *testing.T) {
	t.Run("retrieve no-store", func(t *testing.T) {
		handler := NewHandler(Deps{
			Retrieval: &layananPalsu{hasil: model.HasilRetrieval{
				Query: "pesangon",
				Hasil: []model.HasilPeringkat{},
			}},
			Logger: loggerBisu(),
		})
		req := httptest.NewRequest(http.MethodPost, "/api/retrieve",
			strings.NewReader(`{"query":"pesangon"}`))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("Cache-Control = %q, mau no-store", rec.Header().Get("Cache-Control"))
		}
	})

	t.Run("pasal cache publik", func(t *testing.T) {
		layanan := &layananPasalPalsu{pasal: pasalUji()}
		handler := NewHandler(Deps{Pasal: layanan, Logger: loggerBisu()})
		req := httptest.NewRequest(http.MethodGet, "/api/pasal/uu-27-2026-p156", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		if rec.Header().Get("Cache-Control") != "public, max-age=300" {
			t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
		}
	})
}
