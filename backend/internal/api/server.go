// Package api berisi handler HTTP backend tanya-pasal.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/uca-spider/tanya-pasal/backend/internal/model"
	"github.com/uca-spider/tanya-pasal/backend/internal/query"
	"github.com/uca-spider/tanya-pasal/backend/internal/retrieval"
)

const (
	maxBodyBytes = 1 << 20
	maxFinalK    = 100
)

const (
	defaultRateLimitChatPerMenit           = 10
	defaultRateLimitChatBurst              = 3
	defaultRateLimitRetrievePerMenit       = 120
	defaultRateLimitRetrieveBurst          = 30
	defaultRateLimitGlobalChatPerMenit     = 20
	defaultRateLimitGlobalChatBurst        = 5
	defaultRateLimitGlobalRetrievePerMenit = 300
	defaultRateLimitGlobalRetrieveBurst    = 100
	defaultRetrieveTimeout                 = 180 * time.Second
	defaultChatPrepareTimeout              = 180 * time.Second
)

// LayananRetrieval adalah kontrak retrieval yang dipakai handler HTTP.
type LayananRetrieval interface {
	Ambil(ctx context.Context, query string, finalK int) (model.HasilRetrieval, error)
}

// LayananPasal adalah kontrak pengambilan teks pasal untuk panel sitasi.
type LayananPasal interface {
	AmbilPasal(ctx context.Context, id string) (model.PasalLengkap, error)
}

// Deps adalah dependensi handler HTTP.
type Deps struct {
	Retrieval                       LayananRetrieval
	Pasal                           LayananPasal
	Chat                            query.LayananChat
	RateLimitChatPerMenit           int
	RateLimitChatBurst              int
	RateLimitRetrievePerMenit       int
	RateLimitRetrieveBurst          int
	RateLimitGlobalChatPerMenit     int
	RateLimitGlobalChatBurst        int
	RateLimitGlobalRetrievePerMenit int
	RateLimitGlobalRetrieveBurst    int
	RetrieveTimeout                 time.Duration
	ChatPrepareTimeout              time.Duration
	Logger                          *slog.Logger
}

type handler struct {
	retrieval             LayananRetrieval
	layananPasal          LayananPasal
	layananChat           query.LayananChat
	limiterChat           *rateLimiter
	limiterGlobalChat     *rateLimiter
	limiterRetrieve       *rateLimiter
	limiterGlobalRetrieve *rateLimiter
	retrieveTimeout       time.Duration
	chatPrepareTimeout    time.Duration
	logger                *slog.Logger
}

type retrieveRequest struct {
	Query  string `json:"query"`
	FinalK int    `json:"final_k,omitempty"`
}

type retrieveResponse struct {
	Query       string         `json:"query"`
	Ditolak     bool           `json:"ditolak"`
	AlasanTolak string         `json:"alasan_tolak,omitempty"`
	Hasil       []retrieveItem `json:"hasil"`
}

type retrieveItem struct {
	Peringkat  int      `json:"peringkat"`
	PasalID    string   `json:"pasal_id"`
	Status     string   `json:"status"`
	SkorRRF    float64  `json:"skor_rrf"`
	SkorBM25   *float64 `json:"skor_bm25"`
	SkorVektor *float64 `json:"skor_vektor"`
}

type errorResponse struct {
	Error string `json:"error"`
}

// NewHandler membuat router HTTP untuk ketiga endpoint API.
func NewHandler(deps Deps) http.Handler {
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	chatPerMenit := nilaiPositif(deps.RateLimitChatPerMenit, defaultRateLimitChatPerMenit)
	chatBurst := nilaiPositif(deps.RateLimitChatBurst, defaultRateLimitChatBurst)
	retrievePerMenit := nilaiPositif(
		deps.RateLimitRetrievePerMenit, defaultRateLimitRetrievePerMenit,
	)
	retrieveBurst := nilaiPositif(deps.RateLimitRetrieveBurst, defaultRateLimitRetrieveBurst)
	globalChatPerMenit := nilaiPositif(
		deps.RateLimitGlobalChatPerMenit, defaultRateLimitGlobalChatPerMenit,
	)
	globalChatBurst := nilaiPositif(
		deps.RateLimitGlobalChatBurst, defaultRateLimitGlobalChatBurst,
	)
	globalRetrievePerMenit := nilaiPositif(
		deps.RateLimitGlobalRetrievePerMenit, defaultRateLimitGlobalRetrievePerMenit,
	)
	globalRetrieveBurst := nilaiPositif(
		deps.RateLimitGlobalRetrieveBurst, defaultRateLimitGlobalRetrieveBurst,
	)
	retrieveTimeout := deps.RetrieveTimeout
	if retrieveTimeout <= 0 {
		retrieveTimeout = defaultRetrieveTimeout
	}
	chatPrepareTimeout := deps.ChatPrepareTimeout
	if chatPrepareTimeout <= 0 {
		chatPrepareTimeout = defaultChatPrepareTimeout
	}
	h := &handler{
		retrieval:             deps.Retrieval,
		layananPasal:          deps.Pasal,
		layananChat:           deps.Chat,
		limiterChat:           newRateLimiter(chatPerMenit, chatBurst),
		limiterGlobalChat:     newRateLimiter(globalChatPerMenit, globalChatBurst),
		limiterRetrieve:       newRateLimiter(retrievePerMenit, retrieveBurst),
		limiterGlobalRetrieve: newRateLimiter(globalRetrievePerMenit, globalRetrieveBurst),
		retrieveTimeout:       retrieveTimeout,
		chatPrepareTimeout:    chatPrepareTimeout,
		logger:                logger,
	}
	mux := http.NewServeMux()
	mux.HandleFunc(
		"POST /api/retrieve",
		h.limiterRetrieve.bungkus(h.limiterGlobalRetrieve.bungkusGlobal(h.retrieve)),
	)
	mux.HandleFunc("GET /api/pasal/{id}", h.pasal)
	mux.HandleFunc(
		"POST /api/chat",
		h.limiterChat.bungkus(h.limiterGlobalChat.bungkusGlobal(h.chat)),
	)
	return h.denganObservabilitas(mux)
}

func nilaiPositif(nilai, bawaan int) int {
	if nilai <= 0 {
		return bawaan
	}
	return nilai
}

func (h *handler) retrieve(w http.ResponseWriter, r *http.Request) {
	if h.retrieval == nil {
		h.logger.Error("handler retrieve dipanggil tanpa layanan retrieval")
		tulisJSON(w, http.StatusInternalServerError, errorResponse{Error: "layanan retrieval tidak tersedia"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req retrieveRequest
	if err := dec.Decode(&req); err != nil {
		tulisJSON(w, http.StatusBadRequest, errorResponse{Error: "body JSON tidak sah"})
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		tulisJSON(w, http.StatusBadRequest, errorResponse{Error: "body hanya boleh berisi satu objek JSON"})
		return
	}
	req.Query = strings.TrimSpace(req.Query)
	if req.Query == "" {
		tulisJSON(w, http.StatusBadRequest, errorResponse{Error: "query tidak boleh kosong"})
		return
	}
	if req.FinalK < 0 || req.FinalK > maxFinalK {
		tulisJSON(
			w,
			http.StatusBadRequest,
			errorResponse{Error: "final_k harus di antara 0 dan 100"},
		)
		return
	}

	ctx, batal := context.WithTimeout(r.Context(), h.retrieveTimeout)
	defer batal()
	hasil, err := h.retrieval.Ambil(ctx, req.Query, req.FinalK)
	if err != nil {
		logger := loggerUntukRequest(r, h.logger)
		if errors.Is(err, retrieval.ErrQueryKosong) {
			tulisJSON(w, http.StatusBadRequest, errorResponse{Error: "query tidak boleh kosong"})
			return
		}
		if errors.Is(err, context.DeadlineExceeded) {
			logger.Error("retrieval melewati batas waktu", "error", err)
			tulisJSON(w, http.StatusGatewayTimeout, errorResponse{Error: "retrieval melewati batas waktu"})
			return
		}
		logger.Error("retrieval gagal", "error", err)
		tulisJSON(w, http.StatusInternalServerError, errorResponse{Error: "gagal melakukan retrieval"})
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	resp := retrieveResponse{
		Query:       hasil.Query,
		Ditolak:     hasil.Ditolak,
		AlasanTolak: hasil.AlasanTolak,
		Hasil:       make([]retrieveItem, 0, len(hasil.Hasil)),
	}
	for _, item := range hasil.Hasil {
		resp.Hasil = append(resp.Hasil, retrieveItem{
			Peringkat:  item.Peringkat,
			PasalID:    item.PasalID,
			Status:     item.Status,
			SkorRRF:    item.SkorRRF,
			SkorBM25:   item.SkorBM25,
			SkorVektor: item.SkorVektor,
		})
	}
	tulisJSON(w, http.StatusOK, resp)
}

func tulisJSON(w http.ResponseWriter, status int, payload any) {
	if status >= http.StatusBadRequest {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
