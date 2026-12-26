// Package config loads and validates settings from the environment.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

// EmbeddingDims is fixed by the vector(768) columns in the schema.
const EmbeddingDims = 768

// Price is USD per one million tokens.
type Price struct {
	Input  float64 `json:"input"`
	Output float64 `json:"output"`
}

// Provider holds the settings of one LLM provider.
type Provider struct {
	Name, APIKey, FastModel, StrongModel string
}

type Config struct {
	HTTPAddr, WorkerMetricsAddr string
	DatabaseURL, RedisURL       string
	JWTSecret                   string
	CookieSecure                bool
	AllowedOrigins              []string
	TrustedProxies              []string
	RateLimitPerMinute          int

	Providers         []Provider
	EmbeddingProvider Provider
	EmbeddingModel    string
	UseTemperature    bool
	Prices            map[string]Price

	ClusterThreshold, TrendThreshold, MinSimilarity float64
	FetchWorkers, IndexWorkers                      int
}

// LoadDotEnv reads .env from the working directory or its parent. Real environment variables win.
func LoadDotEnv() {
	for _, p := range []string{".env", "../.env"} {
		if _, err := os.Stat(p); err == nil {
			if err := godotenv.Load(p); err != nil {
				fmt.Fprintf(os.Stderr, "warning: could not parse %s: %v\n", p, err)
			}
			return
		}
	}
}

// Load reads the full configuration and reports every problem at once.
func Load() (Config, error) {
	LoadDotEnv()
	var errs []error
	num := func(key string, def, lo, hi float64) float64 {
		s := os.Getenv(key)
		if s == "" {
			return def
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || !(v >= lo && v <= hi) {
			errs = append(errs, fmt.Errorf("%s must be a number between %g and %g", key, lo, hi))
		}
		return v
	}
	boolean := func(key string, def bool) bool {
		s := os.Getenv(key)
		if s == "" {
			return def
		}
		v, err := strconv.ParseBool(s)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s must be true or false", key))
		}
		return v
	}
	c := Config{
		HTTPAddr:           str("HTTP_ADDR", ":8080"),
		WorkerMetricsAddr:  str("WORKER_METRICS_ADDR", "127.0.0.1:8081"),
		DatabaseURL:        os.Getenv("DATABASE_URL"),
		RedisURL:           os.Getenv("REDIS_URL"),
		JWTSecret:          os.Getenv("JWT_SECRET"),
		CookieSecure:       boolean("COOKIE_SECURE", true),
		AllowedOrigins:     list(str("ALLOWED_ORIGINS", "http://localhost:5173")),
		TrustedProxies:     list(os.Getenv("TRUSTED_PROXIES")),
		RateLimitPerMinute: int(num("RATE_LIMIT_PER_MINUTE", 120, 1, 1e6)),
		EmbeddingModel:     os.Getenv("EMBEDDING_MODEL"),
		UseTemperature:     boolean("LLM_USE_TEMPERATURE", true),
		ClusterThreshold:   num("CLUSTER_THRESHOLD", 0.82, 0, 1),
		TrendThreshold:     num("TREND_THRESHOLD", 4, 0, 1e6),
		MinSimilarity:      num("RAG_MIN_SIMILARITY", 0.55, 0, 1),
		FetchWorkers:       int(num("FETCH_WORKERS", 10, 1, 200)),
		IndexWorkers:       int(num("INDEX_WORKERS", 4, 1, 100)),
		Prices:             map[string]Price{},
	}
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	}
	if c.RedisURL == "" {
		errs = append(errs, errors.New("REDIS_URL is required"))
	}
	if len(c.JWTSecret) < 32 || strings.HasPrefix(c.JWTSecret, "replace-with") {
		errs = append(errs, errors.New("JWT_SECRET must be a random value of at least 32 characters"))
	}
	if d := num("EMBEDDING_DIMENSIONS", EmbeddingDims, 1, 1e5); d != EmbeddingDims {
		errs = append(errs, fmt.Errorf("EMBEDDING_DIMENSIONS must be %d to match the schema", EmbeddingDims))
	}
	if s := os.Getenv("LLM_PRICES"); s != "" {
		if err := json.Unmarshal([]byte(s), &c.Prices); err != nil {
			errs = append(errs, fmt.Errorf("LLM_PRICES must be JSON: %w", err))
		}
	}

	names := list(str("LLM_PROVIDER_ORDER", "gemini,openai"))
	for i, name := range names {
		p, err := provider(name)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if i == 0 {
			p.FastModel = first(p.FastModel, os.Getenv("CHAT_MODEL_FAST"))
			p.StrongModel = first(p.StrongModel, os.Getenv("CHAT_MODEL_STRONG"))
		}
		if name != "fake" && (p.APIKey == "" || p.FastModel == "" || p.StrongModel == "") {
			if i > 0 && p.APIKey == "" {
				continue // An unconfigured fallback is simply not used.
			}
			errs = append(errs, fmt.Errorf("provider %s needs an API key plus fast and strong chat models", name))
			continue
		}
		c.Providers = append(c.Providers, p)
	}
	embed := os.Getenv("EMBEDDING_PROVIDER")
	if embed == "" { // Anthropic has no embedding API, so pick the first provider that does.
		if i := slices.IndexFunc(names, func(n string) bool { return n != "anthropic" }); i >= 0 {
			embed = names[i]
		}
	}
	p, err := provider(embed)
	switch {
	case err != nil || embed == "anthropic":
		errs = append(errs, errors.New("EMBEDDING_PROVIDER must be gemini, openai or fake"))
	case embed == "fake":
		c.EmbeddingModel = "fake-embed"
	case p.APIKey == "" || c.EmbeddingModel == "":
		errs = append(errs, fmt.Errorf("embeddings need EMBEDDING_MODEL and an API key for %s", embed))
	}
	c.EmbeddingProvider = p
	return c, errors.Join(errs...)
}

func provider(name string) (Provider, error) {
	switch name {
	case "gemini", "openai", "anthropic":
		up := strings.ToUpper(name)
		return Provider{Name: name, APIKey: os.Getenv(up + "_API_KEY"),
			FastModel: os.Getenv(up + "_CHAT_MODEL_FAST"), StrongModel: os.Getenv(up + "_CHAT_MODEL_STRONG")}, nil
	case "fake":
		return Provider{Name: name, FastModel: "fake-fast", StrongModel: "fake-strong"}, nil
	}
	return Provider{}, fmt.Errorf("unknown LLM provider %q (use gemini, openai, anthropic or fake)", name)
}

func str(key, def string) string { return first(os.Getenv(key), def) }

func first(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func list(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
