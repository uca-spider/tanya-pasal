package retrieval

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRerankerClientMengirimPermintaanDanMembacaSkor(t *testing.T) {
	var diterima permintaanReranker
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, mau POST", r.Method)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		if err := json.NewDecoder(r.Body).Decode(&diterima); err != nil {
			t.Errorf("decode permintaan: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"scores": []float64{0.9, 0.2}})
	}))
	defer server.Close()

	klien, err := NewRerankerClient(server.URL, 5*time.Second)
	if err != nil {
		t.Fatalf("NewRerankerClient() error = %v", err)
	}
	skor, err := klien.Nilai(context.Background(), "cuti tahunan", []string{"teks satu", "teks dua"})
	if err != nil {
		t.Fatalf("Nilai() error = %v", err)
	}
	if len(skor) != 2 || skor[0] != 0.9 || skor[1] != 0.2 {
		t.Fatalf("skor = %v, mau [0.9 0.2]", skor)
	}
	if diterima.Query != "cuti tahunan" || len(diterima.Texts) != 2 ||
		diterima.Texts[0] != "teks satu" || diterima.Texts[1] != "teks dua" {
		t.Errorf("permintaan = %+v", diterima)
	}
}

func TestRerankerClientKasusKosongDanValidasi(t *testing.T) {
	if _, err := NewRerankerClient("", time.Second); err == nil {
		t.Error("URL kosong harus error")
	}
	if _, err := NewRerankerClient("http://contoh", 0); err == nil {
		t.Error("timeout nol harus error")
	}
	klien, err := NewRerankerClient("http://127.0.0.1:1", time.Second)
	if err != nil {
		t.Fatalf("NewRerankerClient() error = %v", err)
	}
	if _, err := klien.Nilai(context.Background(), "", []string{"x"}); err == nil {
		t.Error("query kosong harus error")
	}
	skor, err := klien.Nilai(context.Background(), "cuti", nil)
	if err != nil || len(skor) != 0 {
		t.Errorf("texts kosong = %v, %v; mau slice kosong tanpa error", skor, err)
	}
}

func TestRerankerClientMenolakResponsTidakSah(t *testing.T) {
	tests := []struct {
		nama   string
		status int
		body   string
		pesan  string
	}{
		{"HTTP galat", http.StatusInternalServerError, `{"error":"meledak"}`, "HTTP 500"},
		{"bukan JSON", http.StatusOK, "bukan json", "bukan JSON"},
		{"jumlah skor salah", http.StatusOK, `{"scores":[0.5]}`, "tidak sama"},
		{"skor teks", http.StatusOK, `{"scores":["tinggi"]}`, "bukan JSON"},
		{"skor tak berhingga", http.StatusOK, `{"scores":[1e999]}`, "bukan JSON"},
	}
	for _, tt := range tests {
		t.Run(tt.nama, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			klien, err := NewRerankerClient(server.URL, 2*time.Second)
			if err != nil {
				t.Fatalf("NewRerankerClient() error = %v", err)
			}
			_, err = klien.Nilai(context.Background(), "cuti", []string{"satu", "dua"})
			if err == nil || !strings.Contains(err.Error(), tt.pesan) {
				t.Fatalf("error = %v, mau mengandung %q", err, tt.pesan)
			}
		})
	}
}

func TestRerankerClientMenghormatiTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(200 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"scores": []float64{0.5}})
	}))
	defer server.Close()
	klien, err := NewRerankerClient(server.URL, 20*time.Millisecond)
	if err != nil {
		t.Fatalf("NewRerankerClient() error = %v", err)
	}
	_, err = klien.Nilai(context.Background(), "cuti", []string{"satu"})
	if err == nil || !strings.Contains(err.Error(), "gagal menghubungi") {
		t.Fatalf("error = %v, mau timeout", err)
	}
}

func TestRerankerClientRedaksiKunciDiError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL + "/rerank?key=rahasia-model-key"
	server.Close()
	klien, err := NewRerankerClient(url, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = klien.Nilai(context.Background(), "cuti", []string{"satu"})
	if err == nil {
		t.Fatal("mau error koneksi")
	}
	if strings.Contains(err.Error(), "rahasia-model-key") || strings.Contains(err.Error(), "key=") {
		t.Fatalf("error membocorkan kunci: %v", err)
	}
	if !strings.Contains(err.Error(), "/rerank") {
		t.Errorf("error = %v, mau tetap menyebut path", err)
	}
}
