// Package config membaca seluruh konfigurasi backend dari environment variable.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultDatabaseURL                 = "postgres://tanyapasal:tanyapasal@localhost:5432/tanyapasal?sslmode=disable"
	defaultQdrantURL                   = "http://localhost:6333"
	defaultQdrantCollection            = "pasal"
	defaultEmbeddingURL                = "http://localhost:8080/embed"
	defaultEmbeddingDim                = 1024
	defaultEmbeddingTimeout            = 90 * time.Second
	defaultRetrievalTopK               = 20
	defaultRetrievalFinalK             = 5
	defaultRetrievalRerankK            = 20
	defaultRRFK                        = 60
	defaultMinScoreVector              = 0.50
	defaultMinScoreBM25                = 0.05
	defaultRetrievalMode               = "hybrid"
	defaultRerankerTimeout             = 30 * time.Second
	defaultRerankerMinScore            = 0.30
	defaultQueryMaxRetries             = 2
	defaultLLMTimeout                  = 30 * time.Second
	defaultRateLimitChat               = 10
	defaultRateLimitBurst              = 3
	defaultRateLimitRetrieve           = 120
	defaultRateLimitRetrieveBurst      = 30
	defaultRateLimitGlobalChat         = 20
	defaultRateLimitGlobalBurst        = 5
	defaultRateLimitGlobalRetrieve     = 300
	defaultRateLimitGlobalRetrievBurst = 100
	defaultRetrieveTimeout             = 180 * time.Second
	defaultChatPrepareTimeout          = 180 * time.Second
	defaultDBTimeout                   = 10 * time.Second
	defaultPort                        = "8000"
	defaultQdrantGRPCPort              = 6334
	defaultQdrantHTTPPort              = 6333
	maxDotEnvLineLengthBytes           = 1 << 20
)

// Config adalah konfigurasi backend yang sudah tervalidasi.
type Config struct {
	Port                         string
	DatabaseURL                  string
	QdrantHost                   string
	QdrantPort                   int
	QdrantUseTLS                 bool
	QdrantAPIKey                 string
	QdrantCollection             string
	EmbeddingURL                 string
	EmbeddingDim                 int
	EmbeddingTimeout             time.Duration
	RetrievalTopK                int
	RetrievalFinalK              int
	RetrievalRerankK             int
	RetrievalMode                string
	FilterStatus                 bool
	RRFK                         int
	MinScoreBM25                 float64
	MinScoreVector               float64
	RerankerURL                  string
	RerankerTimeout              time.Duration
	RerankerMinScore             float64
	QueryRewrite                 bool
	QueryCekRelevansi            bool
	QueryMaxRetries              int
	LLMAPIKey                    string
	LLMModelGenerate             string
	LLMModelJudge                string
	LLMTimeout                   time.Duration
	LogLevel                     slog.Level
	RateLimitChat                int
	RateLimitBurst               int
	RateLimitRetrieve            int
	RateLimitRetrieveBurst       int
	RateLimitGlobalChat          int
	RateLimitGlobalBurst         int
	RateLimitGlobalRetrieve      int
	RateLimitGlobalRetrieveBurst int
	RetrieveTimeout              time.Duration
	ChatPrepareTimeout           time.Duration
	DBTimeout                    time.Duration
}

// Load membaca konfigurasi dari environment dan memvalidasinya.
func Load() (Config, error) {
	cfg := Config{
		Port:             envString("PORT", defaultPort),
		DatabaseURL:      envString("DATABASE_URL", defaultDatabaseURL),
		QdrantAPIKey:     envString("QDRANT_API_KEY", ""),
		QdrantCollection: envString("QDRANT_COLLECTION", defaultQdrantCollection),
		EmbeddingURL:     envString("EMBEDDING_URL", defaultEmbeddingURL),
		LLMAPIKey:        envString("LLM_API_KEY", ""),
		LLMModelGenerate: envString("LLM_MODEL_GENERATE", ""),
		LLMModelJudge:    envString("LLM_MODEL_JUDGE", ""),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL tidak boleh kosong")
	}
	if cfg.EmbeddingURL == "" {
		return Config{}, errors.New("EMBEDDING_URL tidak boleh kosong")
	}
	if cfg.QdrantCollection == "" {
		return Config{}, errors.New("QDRANT_COLLECTION tidak boleh kosong")
	}

	var err error
	if cfg.QdrantHost, cfg.QdrantPort, cfg.QdrantUseTLS, err = parseQdrant(
		envString("QDRANT_URL", defaultQdrantURL),
		envString("QDRANT_GRPC_ADDR", ""),
	); err != nil {
		return Config{}, err
	}
	if cfg.EmbeddingDim, err = envInt("EMBEDDING_DIM", defaultEmbeddingDim, 1); err != nil {
		return Config{}, err
	}
	if cfg.EmbeddingTimeout, err = envDuration("EMBEDDING_TIMEOUT", defaultEmbeddingTimeout); err != nil {
		return Config{}, err
	}
	if cfg.RetrievalTopK, err = envInt("RETRIEVAL_TOP_K", defaultRetrievalTopK, 1); err != nil {
		return Config{}, err
	}
	if cfg.RetrievalFinalK, err = envInt("RETRIEVAL_FINAL_K", defaultRetrievalFinalK, 1); err != nil {
		return Config{}, err
	}
	if cfg.RetrievalRerankK, err = envInt("RETRIEVAL_RERANK_K", defaultRetrievalRerankK, 1); err != nil {
		return Config{}, err
	}
	cfg.RetrievalMode = strings.ToLower(envString("RETRIEVAL_MODE", defaultRetrievalMode))
	if cfg.RetrievalMode != "hybrid" && cfg.RetrievalMode != "vektor" {
		return Config{}, fmt.Errorf("RETRIEVAL_MODE harus hybrid atau vektor: %q", cfg.RetrievalMode)
	}
	if cfg.FilterStatus, err = envBool("RETRIEVAL_FILTER_STATUS", true); err != nil {
		return Config{}, err
	}
	if cfg.RRFK, err = envInt("RRF_K", defaultRRFK, 1); err != nil {
		return Config{}, err
	}
	if cfg.MinScoreVector, err = envFloat("RETRIEVAL_MIN_SCORE_VECTOR", defaultMinScoreVector); err != nil {
		return Config{}, err
	}
	if cfg.MinScoreBM25, err = envFloat("RETRIEVAL_MIN_SCORE_BM25", defaultMinScoreBM25); err != nil {
		return Config{}, err
	}
	cfg.RerankerURL = envString("RERANKER_URL", "")
	if cfg.RerankerURL != "" {
		if cfg.RerankerTimeout, err = envDuration("RERANKER_TIMEOUT", defaultRerankerTimeout); err != nil {
			return Config{}, err
		}
		if cfg.RerankerMinScore, err = envFloat("RERANKER_MIN_SCORE", defaultRerankerMinScore); err != nil {
			return Config{}, err
		}
	}
	if cfg.QueryRewrite, err = envBool("QUERY_REWRITE", true); err != nil {
		return Config{}, err
	}
	if cfg.QueryCekRelevansi, err = envBool("QUERY_RELEVANCE_CHECK", true); err != nil {
		return Config{}, err
	}
	if cfg.QueryMaxRetries, err = envInt("QUERY_MAX_RETRIES", defaultQueryMaxRetries, 0); err != nil {
		return Config{}, err
	}
	if cfg.QueryMaxRetries > 2 {
		return Config{}, fmt.Errorf("QUERY_MAX_RETRIES maksimal 2: %d", cfg.QueryMaxRetries)
	}
	if cfg.LLMAPIKey != "" && cfg.LLMModelGenerate == "" {
		return Config{}, errors.New("LLM_MODEL_GENERATE wajib diisi bila LLM_API_KEY diisi")
	}
	if cfg.LLMAPIKey == "" && cfg.LLMModelGenerate != "" {
		return Config{}, errors.New("LLM_API_KEY wajib diisi bila LLM_MODEL_GENERATE diisi")
	}
	if cfg.LLMTimeout, err = envDuration("LLM_TIMEOUT", defaultLLMTimeout); err != nil {
		return Config{}, err
	}
	if cfg.LogLevel, err = envLogLevel("LOG_LEVEL", slog.LevelInfo); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitChat, err = envInt("RATE_LIMIT_CHAT_PER_MINUTE", defaultRateLimitChat, 1); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitBurst, err = envInt("RATE_LIMIT_CHAT_BURST", defaultRateLimitBurst, 1); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitRetrieve, err = envInt(
		"RATE_LIMIT_RETRIEVE_PER_MINUTE", defaultRateLimitRetrieve, 1,
	); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitRetrieveBurst, err = envInt(
		"RATE_LIMIT_RETRIEVE_BURST", defaultRateLimitRetrieveBurst, 1,
	); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitGlobalChat, err = envInt(
		"RATE_LIMIT_GLOBAL_CHAT_PER_MINUTE", defaultRateLimitGlobalChat, 1,
	); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitGlobalBurst, err = envInt(
		"RATE_LIMIT_GLOBAL_CHAT_BURST", defaultRateLimitGlobalBurst, 1,
	); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitGlobalRetrieve, err = envInt(
		"RATE_LIMIT_GLOBAL_RETRIEVE_PER_MINUTE", defaultRateLimitGlobalRetrieve, 1,
	); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitGlobalRetrieveBurst, err = envInt(
		"RATE_LIMIT_GLOBAL_RETRIEVE_BURST", defaultRateLimitGlobalRetrievBurst, 1,
	); err != nil {
		return Config{}, err
	}
	if cfg.RetrieveTimeout, err = envDuration("API_RETRIEVE_TIMEOUT", defaultRetrieveTimeout); err != nil {
		return Config{}, err
	}
	if cfg.ChatPrepareTimeout, err = envDuration(
		"API_CHAT_PREPARE_TIMEOUT", defaultChatPrepareTimeout,
	); err != nil {
		return Config{}, err
	}
	if cfg.DBTimeout, err = envDuration("DB_TIMEOUT", defaultDBTimeout); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// LoadDotEnv memuat pasangan KEY=VALUE dari file .env yang pertama ditemukan.
// Variabel yang sudah ada di environment tidak ditimpa. File yang tidak ada
// dilewati diam-diam supaya konfigurasi default tetap bisa dipakai.
func LoadDotEnv(paths ...string) error {
	for _, path := range paths {
		if path == "" {
			continue
		}
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("stat %s: %w", path, err)
		}
		if info.IsDir() {
			continue
		}
		if err := loadDotEnvFile(path); err != nil {
			return err
		}
		return nil
	}
	return nil
}

func loadDotEnvFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("buka %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), maxDotEnvLineLengthBytes)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if !isEnvName(key) {
			return fmt.Errorf("%s:%d: nama variabel tidak sah: %q", path, lineNo, key)
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			if (value[0] == '\'' && value[len(value)-1] == '\'') ||
				(value[0] == '"' && value[len(value)-1] == '"') {
				value = value[1 : len(value)-1]
			}
		}
		if _, exists := os.LookupEnv(key); !exists {
			if err := os.Setenv(key, value); err != nil {
				return fmt.Errorf("set %s: %w", key, err)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("baca %s: %w", path, err)
	}
	return nil
}

func isEnvName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
			continue
		}
		if i > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return true
}

func envString(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func envInt(name string, fallback, minimum int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s harus bilangan bulat: %q", name, raw)
	}
	if value < minimum {
		return 0, fmt.Errorf("%s harus minimal %d: %d", name, minimum, value)
	}
	return value, nil
}

func envLogLevel(name string, fallback slog.Level) (slog.Level, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback, nil
	}
	switch strings.ToLower(raw) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("%s harus debug, info, warn, atau error: %q", name, raw)
	}
}

func envFloat(name string, fallback float64) (float64, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, fmt.Errorf("%s harus angka berhingga: %q", name, raw)
	}
	return value, nil
}

func envBool(name string, fallback bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback, nil
	}
	switch strings.ToLower(raw) {
	case "1", "true", "ya":
		return true, nil
	case "0", "false", "tidak":
		return false, nil
	default:
		return false, fmt.Errorf("%s harus boolean (true/false): %q", name, raw)
	}
}

func envDuration(name string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback, nil
	}
	if value, err := time.ParseDuration(raw); err == nil {
		if value <= 0 {
			return 0, fmt.Errorf("%s harus lebih dari nol: %q", name, raw)
		}
		return value, nil
	}
	// Terima juga angka tanpa satuan sebagai detik, selaras dengan ingest Python.
	seconds, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 {
		return 0, fmt.Errorf("%s harus durasi yang sah, misalnya 90s: %q", name, raw)
	}
	return time.Duration(seconds * float64(time.Second)), nil
}

func parseQdrant(qdrantURL, grpcAddr string) (host string, port int, useTLS bool, err error) {
	parsed, err := url.Parse(qdrantURL)
	if err != nil || parsed.Host == "" {
		return "", 0, false, fmt.Errorf("QDRANT_URL tidak sah: %q", qdrantURL)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", 0, false, fmt.Errorf("QDRANT_URL harus memakai http atau https: %q", qdrantURL)
	}
	host = parsed.Hostname()
	useTLS = parsed.Scheme == "https"
	port = defaultQdrantGRPCPort
	if rawPort := parsed.Port(); rawPort != "" {
		p, convErr := strconv.Atoi(rawPort)
		if convErr != nil {
			return "", 0, false, fmt.Errorf("port QDRANT_URL tidak sah: %q", rawPort)
		}
		if p == defaultQdrantHTTPPort {
			port = defaultQdrantGRPCPort
		} else {
			port = p
		}
	}

	if grpcAddr != "" {
		if strings.Contains(grpcAddr, "://") {
			parsedGRPC, parseErr := url.Parse(grpcAddr)
			if parseErr != nil || parsedGRPC.Host == "" {
				return "", 0, false, fmt.Errorf("QDRANT_GRPC_ADDR tidak sah: %q", grpcAddr)
			}
			host = parsedGRPC.Hostname()
			switch parsedGRPC.Scheme {
			case "http":
				useTLS = false
			case "https":
				useTLS = true
			default:
				return "", 0, false, fmt.Errorf("QDRANT_GRPC_ADDR harus memakai http atau https: %q", grpcAddr)
			}
			if rawPort := parsedGRPC.Port(); rawPort != "" {
				p, convErr := strconv.Atoi(rawPort)
				if convErr != nil {
					return "", 0, false, fmt.Errorf("port QDRANT_GRPC_ADDR tidak sah: %q", rawPort)
				}
				port = p
			} else {
				port = defaultQdrantGRPCPort
			}
		} else {
			h, rawPort, splitErr := net.SplitHostPort(grpcAddr)
			if splitErr != nil {
				// Alamat tanpa port dianggap host saja; port default 6334.
				host = strings.Trim(grpcAddr, "[]")
			} else {
				host = h
				p, convErr := strconv.Atoi(rawPort)
				if convErr != nil {
					return "", 0, false, fmt.Errorf("port QDRANT_GRPC_ADDR tidak sah: %q", rawPort)
				}
				port = p
			}
		}
	}
	if host == "" {
		return "", 0, false, errors.New("host Qdrant tidak boleh kosong")
	}
	if port < 1 || port > 65535 {
		return "", 0, false, fmt.Errorf("port Qdrant di luar rentang 1-65535: %d", port)
	}
	return host, port, useTLS, nil
}
