// Command server menjalankan HTTP API tanya-pasal.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/qdrant/go-client/qdrant"

	"github.com/uca-spider/tanya-pasal/backend/internal/api"
	"github.com/uca-spider/tanya-pasal/backend/internal/config"
	"github.com/uca-spider/tanya-pasal/backend/internal/llm"
	"github.com/uca-spider/tanya-pasal/backend/internal/query"
	"github.com/uca-spider/tanya-pasal/backend/internal/retrieval"
	"github.com/uca-spider/tanya-pasal/backend/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server gagal", "error", err)
		os.Exit(1)
	}
}

func run() error {
	if err := config.LoadDotEnv(".env", "../.env"); err != nil {
		return fmt.Errorf("muat .env: %w", err)
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("konfigurasi: %w", err)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)
	ctx := context.Background()

	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("koneksi postgres: %w", err)
	}
	defer pool.Close()
	pingCtx, cancelPing := context.WithTimeout(ctx, 5*time.Second)
	defer cancelPing()
	if err := pool.Ping(pingCtx); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}

	qdrantClient, err := qdrant.NewClient(&qdrant.Config{
		Host:   cfg.QdrantHost,
		Port:   cfg.QdrantPort,
		APIKey: cfg.QdrantAPIKey,
		UseTLS: cfg.QdrantUseTLS,
		Logger: logger,
	})
	if err != nil {
		return fmt.Errorf("koneksi qdrant: %w", err)
	}
	defer func() {
		if err := qdrantClient.Close(); err != nil {
			logger.Warn("gagal menutup client qdrant", "error", err)
		}
	}()

	embedder, err := retrieval.NewEmbeddingClient(
		cfg.EmbeddingURL, cfg.EmbeddingDim, cfg.EmbeddingTimeout,
	)
	if err != nil {
		return fmt.Errorf("klien embedding: %w", err)
	}

	toko, err := store.New(pool, store.DenganTimeout(cfg.DBTimeout))
	if err != nil {
		return fmt.Errorf("store postgres: %w", err)
	}

	bm25 := retrieval.NewPencariBM25Postgres(pool, cfg.DBTimeout)
	vektor := retrieval.NewPencariVektorQdrant(qdrantClient, embedder, cfg.QdrantCollection)
	opsiRetrieval := []retrieval.OpsiLayanan{}
	if cfg.RerankerURL != "" {
		reranker, errReranker := retrieval.NewRerankerClient(
			cfg.RerankerURL, cfg.RerankerTimeout,
		)
		if errReranker != nil {
			return fmt.Errorf("klien reranker: %w", errReranker)
		}
		opsiRetrieval = append(
			opsiRetrieval,
			retrieval.DenganReranker(reranker, toko, cfg.RerankerMinScore),
		)
		logger.Info(
			"reranker aktif",
			"url", retrieval.RedaksiURL(cfg.RerankerURL),
			"min_score", cfg.RerankerMinScore,
		)
	}
	layanan, err := retrieval.NewLayanan(bm25, vektor, retrieval.KonfigurasiRetrieval{
		Mode:         retrieval.ModeRetrieval(cfg.RetrievalMode),
		TopK:         cfg.RetrievalTopK,
		FinalK:       cfg.RetrievalFinalK,
		RerankK:      cfg.RetrievalRerankK,
		RRFK:         cfg.RRFK,
		MinScoreBM25: cfg.MinScoreBM25,
		MinScoreVek:  cfg.MinScoreVector,
		FilterStatus: cfg.FilterStatus,
	}, opsiRetrieval...)
	if err != nil {
		return fmt.Errorf("layanan retrieval: %w", err)
	}
	var generator llm.Generator
	if cfg.LLMAPIKey != "" {
		gemini, errGemini := llm.NewGemini(
			ctx, cfg.LLMAPIKey, cfg.LLMModelGenerate, cfg.LLMTimeout,
		)
		if errGemini != nil {
			return fmt.Errorf("klien llm: %w", errGemini)
		}
		generator = gemini
	}
	layananChat, err := query.NewLayanan(
		layanan, toko, generator, toko, logger,
		query.DenganKonfigurasiQuery(query.KonfigurasiQuery{
			Rewrite:      cfg.QueryRewrite,
			CekRelevansi: cfg.QueryCekRelevansi,
			MaksUlang:    cfg.QueryMaxRetries,
		}),
	)
	if err != nil {
		return fmt.Errorf("layanan chat: %w", err)
	}

	httpServer := &http.Server{
		Addr: ":" + cfg.Port,
		Handler: api.NewHandler(api.Deps{
			Retrieval:                       layanan,
			Pasal:                           toko,
			Chat:                            layananChat,
			RateLimitChatPerMenit:           cfg.RateLimitChat,
			RateLimitChatBurst:              cfg.RateLimitBurst,
			RateLimitRetrievePerMenit:       cfg.RateLimitRetrieve,
			RateLimitRetrieveBurst:          cfg.RateLimitRetrieveBurst,
			RateLimitGlobalChatPerMenit:     cfg.RateLimitGlobalChat,
			RateLimitGlobalChatBurst:        cfg.RateLimitGlobalBurst,
			RateLimitGlobalRetrievePerMenit: cfg.RateLimitGlobalRetrieve,
			RateLimitGlobalRetrieveBurst:    cfg.RateLimitGlobalRetrieveBurst,
			RetrieveTimeout:                 cfg.RetrieveTimeout,
			ChatPrepareTimeout:              cfg.ChatPrepareTimeout,
			Logger:                          logger,
		}),
		ReadHeaderTimeout: 5 * time.Second,
		// ReadTimeout membatasi body lambat; WriteTimeout sengaja nol supaya
		// stream SSE tidak diputus saat jawaban panjang.
		ReadTimeout: 15 * time.Second,
		IdleTimeout: 60 * time.Second,
	}

	sinyalCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("server mendengarkan", "addr", httpServer.Addr)
		errCh <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("http server: %w", err)
	case <-sinyalCtx.Done():
		logger.Info("server menghentikan diri")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown http server: %w", err)
		}
		return nil
	}
}
