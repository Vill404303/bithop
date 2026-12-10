package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr             string
	BaseURL          string
	NodeID           int64
	DataFile         string
	RedisAddr        string
	RedisPassword    string
	CacheCapacity    int
	CacheTTL         time.Duration
	AnalyticsWorkers int
	AnalyticsBuffer  int
	DefaultRateCap     int
	DefaultRateRPS     float64
	MaxLinksPerSession int
	BlockPrivateIPs    bool
	TrustProxy       bool
	DevStaticDir     string
}

func Load() Config {
	return Config{
		Addr:             envString("PORT_ADDR", addrFromPort(envString("PORT", "8080"))),
		BaseURL:          strings.TrimRight(envString("BASE_URL", ""), "/"),
		NodeID:           int64(envInt("NODE_ID", 1)),
		DataFile:         envString("DATA_FILE", "data/bithop.json"),
		RedisAddr:        strings.TrimSpace(os.Getenv("REDIS_ADDR")),
		RedisPassword:    os.Getenv("REDIS_PASSWORD"),
		CacheCapacity:    envInt("CACHE_CAPACITY", 4096),
		CacheTTL:         time.Duration(envInt("CACHE_TTL_SECONDS", 300)) * time.Second,
		AnalyticsWorkers: envInt("ANALYTICS_WORKERS", 4),
		AnalyticsBuffer:  envInt("ANALYTICS_BUFFER", 4096),
		DefaultRateCap:     envInt("RATE_LIMIT_CAPACITY", 20),
		DefaultRateRPS:     envFloat("RATE_LIMIT_RPS", 5.0),
		MaxLinksPerSession: envInt("MAX_LINKS_PER_SESSION", 30),
		BlockPrivateIPs:    envBool("BLOCK_PRIVATE_IPS", false),
		TrustProxy:       envBool("TRUST_PROXY", false),
		DevStaticDir:     strings.TrimSpace(os.Getenv("DEV_STATIC_DIR")),
	}
}

func addrFromPort(port string) string {
	if strings.HasPrefix(port, ":") || strings.Contains(port, ":") {
		return port
	}
	return ":" + port
}

func envString(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

func envFloat(key string, fallback float64) float64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f <= 0 {
		return fallback
	}
	return f
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	return v == "1" || v == "true" || v == "yes"
}
