package retrieval

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"time"
)

const maxRerankerBodySize = 16 << 20

// Reranker adalah kontrak endpoint rerank bge-reranker-v2-m3.
//
// Nilai mengembalikan skor relevansi untuk setiap teks sesuai urutan masukan.
type Reranker interface {
	Nilai(ctx context.Context, query string, texts []string) ([]float64, error)
}

// RerankerClient memanggil endpoint reranker lewat HTTP.
//
// Kontrak:
//
//	POST {"query": "...", "texts": [...]} -> {"scores": [...]}
type RerankerClient struct {
	url    string
	client *http.Client
}

type permintaanReranker struct {
	Query string   `json:"query"`
	Texts []string `json:"texts"`
}

type responsReranker struct {
	Scores []float64 `json:"scores"`
}

// NewRerankerClient membuat klien reranker dengan timeout dari konfigurasi.
func NewRerankerClient(url string, timeout time.Duration) (*RerankerClient, error) {
	if url == "" {
		return nil, errors.New("URL reranker tidak boleh kosong")
	}
	if timeout <= 0 {
		return nil, fmt.Errorf("timeout reranker harus positif: %s", timeout)
	}
	return &RerankerClient{
		url:    url,
		client: &http.Client{Timeout: timeout},
	}, nil
}

// Nilai meminta skor reranker untuk daftar teks kandidat.
func (c *RerankerClient) Nilai(
	ctx context.Context, query string, texts []string,
) ([]float64, error) {
	if query == "" {
		return nil, errors.New("reranker: query tidak boleh kosong")
	}
	if len(texts) == 0 {
		return []float64{}, nil
	}
	body, err := json.Marshal(permintaanReranker{Query: query, Texts: texts})
	if err != nil {
		return nil, fmt.Errorf("reranker marshal permintaan: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("reranker buat permintaan: %w", redaksiErrorURL(err))
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf(
			"gagal menghubungi server reranker %s: %w", RedaksiURL(c.url), redaksiErrorURL(err),
		)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxRerankerBodySize))
	if err != nil {
		return nil, fmt.Errorf("reranker baca respons: %w", err)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		potongan := string(respBody)
		if len(potongan) > 300 {
			potongan = potongan[:300]
		}
		return nil, fmt.Errorf("server reranker mengembalikan HTTP %d: %s", resp.StatusCode, potongan)
	}

	var data responsReranker
	if err := json.Unmarshal(respBody, &data); err != nil {
		return nil, fmt.Errorf("respons server reranker bukan JSON yang sah: %w", err)
	}
	if len(data.Scores) != len(texts) {
		return nil, fmt.Errorf(
			"jumlah skor reranker %d tidak sama dengan jumlah teks %d",
			len(data.Scores), len(texts),
		)
	}
	for i, skor := range data.Scores {
		if math.IsNaN(skor) || math.IsInf(skor, 0) {
			return nil, fmt.Errorf("skor reranker ke-%d tidak berhingga", i)
		}
	}
	return data.Scores, nil
}
