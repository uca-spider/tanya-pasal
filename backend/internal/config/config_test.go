package config

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var envTerkait = []string{
	"PORT",
	"DATABASE_URL",
	"QDRANT_URL",
	"QDRANT_GRPC_ADDR",
	"QDRANT_API_KEY",
	"QDRANT_COLLECTION",
	"EMBEDDING_URL",
	"EMBEDDING_DIM",
	"EMBEDDING_TIMEOUT",
	"RETRIEVAL_TOP_K",
	"RETRIEVAL_FINAL_K",
	"RETRIEVAL_RERANK_K",
	"RETRIEVAL_MODE",
	"RETRIEVAL_FILTER_STATUS",
	"RRF_K",
	"RETRIEVAL_MIN_SCORE_VECTOR",
	"RETRIEVAL_MIN_SCORE_BM25",
	"RERANKER_URL",
	"RERANKER_TIMEOUT",
	"RERANKER_MIN_SCORE",
	"QUERY_REWRITE",
	"QUERY_RELEVANCE_CHECK",
	"QUERY_MAX_RETRIES",
	"LLM_API_KEY",
	"LLM_MODEL_GENERATE",
	"LLM_MODEL_JUDGE",
	"LLM_TIMEOUT",
	"RATE_LIMIT_CHAT_PER_MINUTE",
	"RATE_LIMIT_CHAT_BURST",
	"RATE_LIMIT_RETRIEVE_PER_MINUTE",
	"RATE_LIMIT_RETRIEVE_BURST",
	"RATE_LIMIT_GLOBAL_CHAT_PER_MINUTE",
	"RATE_LIMIT_GLOBAL_CHAT_BURST",
	"RATE_LIMIT_GLOBAL_RETRIEVE_PER_MINUTE",
	"RATE_LIMIT_GLOBAL_RETRIEVE_BURST",
	"API_RETRIEVE_TIMEOUT",
	"API_CHAT_PREPARE_TIMEOUT",
	"DB_TIMEOUT",
	"LOG_LEVEL",
}

func kosongkanEnv(t *testing.T) {
	t.Helper()
	for _, key := range envTerkait {
		t.Setenv(key, "")
	}
}

func TestLoadDefaults(t *testing.T) {
	kosongkanEnv(t)
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Port != "8000" {
		t.Errorf("Port = %q, mau 8000", cfg.Port)
	}
	if cfg.QdrantHost != "localhost" || cfg.QdrantPort != 6334 || cfg.QdrantUseTLS {
		t.Errorf("Qdrant = %s:%d tls=%v, mau localhost:6334 tls=false", cfg.QdrantHost, cfg.QdrantPort, cfg.QdrantUseTLS)
	}
	if cfg.QdrantCollection != "pasal" {
		t.Errorf("QdrantCollection = %q", cfg.QdrantCollection)
	}
	if cfg.EmbeddingDim != 1024 {
		t.Errorf("EmbeddingDim = %d", cfg.EmbeddingDim)
	}
	if cfg.EmbeddingTimeout != 90*time.Second {
		t.Errorf("EmbeddingTimeout = %s", cfg.EmbeddingTimeout)
	}
	if cfg.RetrievalTopK != 20 || cfg.RetrievalFinalK != 5 || cfg.RRFK != 60 {
		t.Errorf("retrieval = %d/%d/%d", cfg.RetrievalTopK, cfg.RetrievalFinalK, cfg.RRFK)
	}
	if cfg.MinScoreVector != 0.50 || cfg.MinScoreBM25 != 0.05 {
		t.Errorf("ambang = %v/%v", cfg.MinScoreVector, cfg.MinScoreBM25)
	}
	if cfg.RetrievalRerankK != 20 || cfg.RetrievalMode != "hybrid" || !cfg.FilterStatus {
		t.Errorf("retrieval v2 default = rerankK:%d mode:%q filter:%v",
			cfg.RetrievalRerankK, cfg.RetrievalMode, cfg.FilterStatus)
	}
	if cfg.RerankerURL != "" {
		t.Errorf("RerankerURL default = %q, mau kosong", cfg.RerankerURL)
	}
	if !cfg.QueryRewrite || !cfg.QueryCekRelevansi || cfg.QueryMaxRetries != 2 {
		t.Errorf("query v2 default = rewrite:%v relevansi:%v retries:%d",
			cfg.QueryRewrite, cfg.QueryCekRelevansi, cfg.QueryMaxRetries)
	}
	if cfg.LLMAPIKey != "" || cfg.LLMModelGenerate != "" || cfg.LLMModelJudge != "" {
		t.Errorf("LLM default = %q/%q/%q, mau kosong", cfg.LLMAPIKey, cfg.LLMModelGenerate, cfg.LLMModelJudge)
	}
	if cfg.LLMTimeout != 30*time.Second {
		t.Errorf("LLMTimeout = %s, mau 30s", cfg.LLMTimeout)
	}
	if cfg.RateLimitChat != 10 || cfg.RateLimitBurst != 3 {
		t.Errorf("rate limit = %d/%d, mau 10/3", cfg.RateLimitChat, cfg.RateLimitBurst)
	}
	if cfg.RateLimitRetrieve != 120 || cfg.RateLimitRetrieveBurst != 30 {
		t.Errorf("rate limit retrieve = %d/%d, mau 120/30",
			cfg.RateLimitRetrieve, cfg.RateLimitRetrieveBurst)
	}
	if cfg.RateLimitGlobalChat != 20 || cfg.RateLimitGlobalBurst != 5 {
		t.Errorf("rate limit global chat = %d/%d, mau 20/5",
			cfg.RateLimitGlobalChat, cfg.RateLimitGlobalBurst)
	}
	if cfg.RateLimitGlobalRetrieve != 300 || cfg.RateLimitGlobalRetrieveBurst != 100 {
		t.Errorf("rate limit global retrieve = %d/%d, mau 300/100",
			cfg.RateLimitGlobalRetrieve, cfg.RateLimitGlobalRetrieveBurst)
	}
	if cfg.RetrieveTimeout != 180*time.Second || cfg.ChatPrepareTimeout != 180*time.Second ||
		cfg.DBTimeout != 10*time.Second {
		t.Errorf("timeout = %s/%s/%s, mau 180s/180s/10s",
			cfg.RetrieveTimeout, cfg.ChatPrepareTimeout, cfg.DBTimeout)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %s, mau info", cfg.LogLevel)
	}
}

func TestLoadOverridesDanQdrantCloud(t *testing.T) {
	kosongkanEnv(t)
	t.Setenv("PORT", "9000")
	t.Setenv("QDRANT_URL", "https://cloud.example:6333")
	t.Setenv("QDRANT_API_KEY", "rahasia")
	t.Setenv("EMBEDDING_TIMEOUT", "1.5")
	t.Setenv("RETRIEVAL_TOP_K", "30")
	t.Setenv("RETRIEVAL_FINAL_K", "7")
	t.Setenv("RRF_K", "10")
	t.Setenv("RETRIEVAL_MIN_SCORE_VECTOR", "0.6")
	t.Setenv("RETRIEVAL_MIN_SCORE_BM25", "0.2")
	t.Setenv("RETRIEVAL_RERANK_K", "15")
	t.Setenv("RETRIEVAL_MODE", "vektor")
	t.Setenv("RETRIEVAL_FILTER_STATUS", "false")
	t.Setenv("RERANKER_URL", "http://127.0.0.1:8081/rerank")
	t.Setenv("RERANKER_TIMEOUT", "12s")
	t.Setenv("RERANKER_MIN_SCORE", "0.42")
	t.Setenv("QUERY_REWRITE", "false")
	t.Setenv("QUERY_RELEVANCE_CHECK", "0")
	t.Setenv("QUERY_MAX_RETRIES", "1")
	t.Setenv("LLM_API_KEY", "rahasia-llm")
	t.Setenv("LLM_MODEL_GENERATE", "gemini-uji")
	t.Setenv("LLM_MODEL_JUDGE", "gemini-uji-kecil")
	t.Setenv("LLM_TIMEOUT", "45s")
	t.Setenv("RATE_LIMIT_CHAT_PER_MINUTE", "20")
	t.Setenv("RATE_LIMIT_CHAT_BURST", "5")
	t.Setenv("RATE_LIMIT_RETRIEVE_PER_MINUTE", "60")
	t.Setenv("RATE_LIMIT_RETRIEVE_BURST", "15")
	t.Setenv("RATE_LIMIT_GLOBAL_CHAT_PER_MINUTE", "45")
	t.Setenv("RATE_LIMIT_GLOBAL_CHAT_BURST", "9")
	t.Setenv("RATE_LIMIT_GLOBAL_RETRIEVE_PER_MINUTE", "180")
	t.Setenv("RATE_LIMIT_GLOBAL_RETRIEVE_BURST", "40")
	t.Setenv("API_RETRIEVE_TIMEOUT", "75s")
	t.Setenv("API_CHAT_PREPARE_TIMEOUT", "90s")
	t.Setenv("DB_TIMEOUT", "4s")
	t.Setenv("LOG_LEVEL", "debug")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Port != "9000" || cfg.EmbeddingTimeout != 1500*time.Millisecond {
		t.Errorf("port/timeout = %q/%s", cfg.Port, cfg.EmbeddingTimeout)
	}
	if cfg.QdrantHost != "cloud.example" || cfg.QdrantPort != 6334 || !cfg.QdrantUseTLS {
		t.Errorf("Qdrant = %s:%d tls=%v", cfg.QdrantHost, cfg.QdrantPort, cfg.QdrantUseTLS)
	}
	if cfg.QdrantAPIKey != "rahasia" || cfg.RRFK != 10 || cfg.RetrievalFinalK != 7 {
		t.Errorf("nilai override tidak terbaca: %+v", cfg)
	}
	if cfg.RetrievalRerankK != 15 || cfg.RetrievalMode != "vektor" || cfg.FilterStatus {
		t.Errorf("retrieval v2 override = %+v", cfg)
	}
	if cfg.RerankerURL != "http://127.0.0.1:8081/rerank" ||
		cfg.RerankerTimeout != 12*time.Second || cfg.RerankerMinScore != 0.42 {
		t.Errorf("reranker override = %+v", cfg)
	}
	if cfg.QueryRewrite || cfg.QueryCekRelevansi || cfg.QueryMaxRetries != 1 {
		t.Errorf("query v2 override = rewrite:%v relevansi:%v retries:%d",
			cfg.QueryRewrite, cfg.QueryCekRelevansi, cfg.QueryMaxRetries)
	}
	if cfg.LLMAPIKey != "rahasia-llm" || cfg.LLMModelGenerate != "gemini-uji" ||
		cfg.LLMModelJudge != "gemini-uji-kecil" || cfg.LLMTimeout != 45*time.Second {
		t.Errorf("konfigurasi LLM tidak terbaca: %+v", cfg)
	}
	if cfg.RateLimitChat != 20 || cfg.RateLimitBurst != 5 {
		t.Errorf("rate limit = %d/%d, mau 20/5", cfg.RateLimitChat, cfg.RateLimitBurst)
	}
	if cfg.RateLimitRetrieve != 60 || cfg.RateLimitRetrieveBurst != 15 ||
		cfg.RateLimitGlobalChat != 45 || cfg.RateLimitGlobalBurst != 9 ||
		cfg.RateLimitGlobalRetrieve != 180 || cfg.RateLimitGlobalRetrieveBurst != 40 {
		t.Errorf("rate limit baru = retrieve %d/%d global chat %d/%d global retrieve %d/%d",
			cfg.RateLimitRetrieve, cfg.RateLimitRetrieveBurst,
			cfg.RateLimitGlobalChat, cfg.RateLimitGlobalBurst,
			cfg.RateLimitGlobalRetrieve, cfg.RateLimitGlobalRetrieveBurst)
	}
	if cfg.RetrieveTimeout != 75*time.Second || cfg.ChatPrepareTimeout != 90*time.Second ||
		cfg.DBTimeout != 4*time.Second {
		t.Errorf("timeout override = %s/%s/%s",
			cfg.RetrieveTimeout, cfg.ChatPrepareTimeout, cfg.DBTimeout)
	}
	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %s, mau debug", cfg.LogLevel)
	}
}

func TestParseQdrantGRPCAddr(t *testing.T) {
	tests := []struct {
		name       string
		qdrantURL  string
		grpcAddr   string
		wantHost   string
		wantPort   int
		wantUseTLS bool
		wantErr    string
	}{
		{
			name:      "port http digeser ke grpc",
			qdrantURL: "http://localhost:6333",
			wantHost:  "localhost",
			wantPort:  6334,
		},
		{
			name:      "port khusus dipertahankan",
			qdrantURL: "http://localhost:7000",
			wantHost:  "localhost",
			wantPort:  7000,
		},
		{
			name:       "grpc addr menimpa host dan port",
			qdrantURL:  "https://cloud.example:6333",
			grpcAddr:   "grpc.example:7001",
			wantHost:   "grpc.example",
			wantPort:   7001,
			wantUseTLS: true,
		},
		{
			name:       "grpc url dengan skema http mematikan tls",
			qdrantURL:  "https://cloud.example:6333",
			grpcAddr:   "http://grpc.example:7002",
			wantHost:   "grpc.example",
			wantPort:   7002,
			wantUseTLS: false,
		},
		{
			name:      "grpc addr tanpa port memakai 6334",
			qdrantURL: "http://localhost:6333",
			grpcAddr:  "grpc.example",
			wantHost:  "grpc.example",
			wantPort:  6334,
		},
		{
			name:      "qdrant url bukan http",
			qdrantURL: "ftp://localhost:6333",
			wantErr:   "http atau https",
		},
		{
			name:      "port grpc bukan angka",
			qdrantURL: "http://localhost:6333",
			grpcAddr:  "grpc.example:abc",
			wantErr:   "port QDRANT_GRPC_ADDR",
		},
		{
			name:      "port qdrant di luar rentang",
			qdrantURL: "http://localhost:99999",
			wantErr:   "rentang",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			host, port, useTLS, err := parseQdrant(tt.qdrantURL, tt.grpcAddr)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, mau mengandung %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseQdrant() error = %v", err)
			}
			if host != tt.wantHost || port != tt.wantPort || useTLS != tt.wantUseTLS {
				t.Errorf("hasil = %s:%d tls=%v, mau %s:%d tls=%v",
					host, port, useTLS, tt.wantHost, tt.wantPort, tt.wantUseTLS)
			}
		})
	}
}

func TestLoadMenolakEnvTidakSah(t *testing.T) {
	tests := []struct {
		key   string
		value string
		pesan string
	}{
		{"EMBEDDING_DIM", "0", "minimal 1"},
		{"EMBEDDING_DIM", "bukan", "bilangan bulat"},
		{"EMBEDDING_TIMEOUT", "0", "lebih dari nol"},
		{"EMBEDDING_TIMEOUT", "bukan", "durasi"},
		{"RETRIEVAL_TOP_K", "0", "minimal 1"},
		{"RETRIEVAL_FINAL_K", "0", "minimal 1"},
		{"RRF_K", "-1", "minimal 1"},
		{"RETRIEVAL_MIN_SCORE_VECTOR", "NaN", "berhingga"},
		{"RETRIEVAL_MIN_SCORE_BM25", "Inf", "berhingga"},
		{"RETRIEVAL_RERANK_K", "0", "minimal 1"},
		{"RETRIEVAL_MODE", "bm25", "hybrid atau vektor"},
		{"RETRIEVAL_FILTER_STATUS", "mungkin", "boolean"},
		{"QUERY_REWRITE", "kadang", "boolean"},
		{"QUERY_RELEVANCE_CHECK", "mungkin", "boolean"},
		{"QUERY_MAX_RETRIES", "-1", "minimal 0"},
		{"QUERY_MAX_RETRIES", "3", "maksimal 2"},
		{"QDRANT_URL", "bukan-url", "tidak sah"},
		{"LLM_TIMEOUT", "0", "lebih dari nol"},
		{"RATE_LIMIT_CHAT_PER_MINUTE", "0", "minimal 1"},
		{"RATE_LIMIT_CHAT_BURST", "0", "minimal 1"},
		{"RATE_LIMIT_RETRIEVE_PER_MINUTE", "0", "minimal 1"},
		{"RATE_LIMIT_RETRIEVE_BURST", "0", "minimal 1"},
		{"RATE_LIMIT_GLOBAL_CHAT_PER_MINUTE", "0", "minimal 1"},
		{"RATE_LIMIT_GLOBAL_CHAT_BURST", "0", "minimal 1"},
		{"RATE_LIMIT_GLOBAL_RETRIEVE_PER_MINUTE", "0", "minimal 1"},
		{"RATE_LIMIT_GLOBAL_RETRIEVE_BURST", "0", "minimal 1"},
		{"API_RETRIEVE_TIMEOUT", "0", "lebih dari nol"},
		{"API_CHAT_PREPARE_TIMEOUT", "bukan", "durasi"},
		{"DB_TIMEOUT", "0", "lebih dari nol"},
		{"LOG_LEVEL", "verbose", "LOG_LEVEL"},
		{"LLM_API_KEY", "rahasia", "LLM_MODEL_GENERATE wajib diisi"},
		{"LLM_MODEL_GENERATE", "gemini-uji", "LLM_API_KEY wajib diisi"},
	}
	for _, tt := range tests {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			kosongkanEnv(t)
			t.Setenv(tt.key, tt.value)
			_, err := Load()
			if err == nil || !strings.Contains(err.Error(), tt.pesan) {
				t.Fatalf("error = %v, mau mengandung %q", err, tt.pesan)
			}
		})
	}
}

func TestLoadDotEnvTidakMenimpaDanMembacaKutip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	isi := "# komentar\nexport TEST_A='dari_file'\nTEST_B=\"dua\"\n"
	if err := os.WriteFile(path, []byte(isi), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("TEST_A", "dari_env")
	unsetEnv(t, "TEST_B")
	t.Cleanup(func() { _ = os.Unsetenv("TEST_B") })

	if err := LoadDotEnv(filepath.Join(dir, "tidak-ada.env"), path); err != nil {
		t.Fatalf("LoadDotEnv error = %v", err)
	}
	if got := os.Getenv("TEST_A"); got != "dari_env" {
		t.Errorf("TEST_A = %q, mau dari_env", got)
	}
	if got := os.Getenv("TEST_B"); got != "dua" {
		t.Errorf("TEST_B = %q, mau dua", got)
	}
}

func TestLoadDotEnvMenolakNamaTidakSah(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("1BURUK=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := LoadDotEnv(path); err == nil || !strings.Contains(err.Error(), "nama variabel") {
		t.Fatalf("error = %v, mau error nama variabel", err)
	}
}

func unsetEnv(t *testing.T, key string) {
	t.Helper()
	old, ok := os.LookupEnv(key)
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if ok {
			_ = os.Setenv(key, old)
		}
	})
}
