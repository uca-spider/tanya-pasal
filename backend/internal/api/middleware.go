package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strconv"
	"time"
)

type kunciRequestID struct{}

// denganObservabilitas memberi setiap permintaan ID korelasi dan mencatat satu
// baris log akses terstruktur tanpa menyertakan teks query pengguna.
func (h *handler) denganObservabilitas(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := buatRequestID()
		r = r.WithContext(context.WithValue(r.Context(), kunciRequestID{}, id))
		w.Header().Set("X-Request-ID", id)

		perekam := &perekamStatus{ResponseWriter: w, status: http.StatusOK}
		mulai := time.Now()
		next.ServeHTTP(perekam, r)
		durasi := time.Since(mulai)

		attrs := []any{
			"request_id", id,
			"method", r.Method,
			"path", r.URL.Path,
			"status", perekam.status,
			"durasi_ms", durasi.Milliseconds(),
			"ip", ipKlien(r),
		}
		logger := h.logger
		switch {
		case perekam.status >= http.StatusInternalServerError:
			logger.Error("akses", attrs...)
		case perekam.status >= http.StatusBadRequest:
			logger.Warn("akses", attrs...)
		default:
			logger.Info("akses", attrs...)
		}
	})
}

func buatRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 36)
}

func requestIDDari(ctx context.Context) string {
	id, _ := ctx.Value(kunciRequestID{}).(string)
	return id
}

func loggerUntukRequest(r *http.Request, dasar *slog.Logger) *slog.Logger {
	if id := requestIDDari(r.Context()); id != "" {
		return dasar.With("request_id", id)
	}
	return dasar
}

type perekamStatus struct {
	http.ResponseWriter
	status int
}

func (p *perekamStatus) WriteHeader(status int) {
	p.status = status
	p.ResponseWriter.WriteHeader(status)
}

func (p *perekamStatus) Write(b []byte) (int, error) {
	return p.ResponseWriter.Write(b)
}

func (p *perekamStatus) Flush() {
	if f, ok := p.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (p *perekamStatus) Unwrap() http.ResponseWriter {
	return p.ResponseWriter
}
