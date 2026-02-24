package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Config holds runtime configuration loaded from env/.env.
type Config struct {
	Port                   string
	BaseURL                string
	PostgresDSN            string
	RedisAddr              string
	RedisPassword          string
	RedisDB                int
	JWTSecret              string
	JWTTTL                 time.Duration
	ReadTimeout            time.Duration
	WriteTimeout           time.Duration
	IdleTimeout            time.Duration
	ShutdownTimeout        time.Duration
	DBTimeout              time.Duration
	CacheDefaultTTL        time.Duration
	PostgresConnectRetries int
	PostgresMinBackoff     time.Duration
	PostgresMaxBackoff     time.Duration
}

// Load reads .env first and allows process env variables to override it.
func Load() (Config, error) {
	fileEnv, err := godotenv.Read(".env")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Config{}, fmt.Errorf("read .env: %w", err)
	}

	var cfg Config
	if cfg.Port, err = mustGet("PORT", fileEnv); err != nil {
		return Config{}, err
	}

	if cfg.BaseURL, err = mustGet("BASE_URL", fileEnv); err != nil {
		return Config{}, err
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	parsedBaseURL, parseErr := url.Parse(cfg.BaseURL)
	if parseErr != nil || parsedBaseURL.Scheme == "" || parsedBaseURL.Host == "" {
		return Config{}, fmt.Errorf("invalid BASE_URL: %q", cfg.BaseURL)
	}

	if cfg.PostgresDSN, err = mustGet("POSTGRES_DSN", fileEnv); err != nil {
		return Config{}, err
	}
	if cfg.RedisAddr, err = mustGet("REDIS_ADDR", fileEnv); err != nil {
		return Config{}, err
	}
	cfg.RedisPassword = get("REDIS_PASSWORD", fileEnv, "")
	cfg.RedisDB = getInt("REDIS_DB", fileEnv, 0)
	if cfg.JWTSecret, err = mustGet("JWT_SECRET", fileEnv); err != nil {
		return Config{}, err
	}
	jwtTTLDays := getInt("JWT_TTL_DAYS", fileEnv, 7)
	if jwtTTLDays <= 0 {
		jwtTTLDays = 7
	}
	cfg.JWTTTL = time.Duration(jwtTTLDays) * time.Hour * 24

	cfg.ReadTimeout = 10 * time.Second
	cfg.WriteTimeout = 15 * time.Second
	cfg.IdleTimeout = 60 * time.Second
	cfg.ShutdownTimeout = 10 * time.Second
	cfg.DBTimeout = 10 * time.Second
	cfg.CacheDefaultTTL = 24 * time.Hour
	cfg.PostgresConnectRetries = 8
	cfg.PostgresMinBackoff = 500 * time.Millisecond
	cfg.PostgresMaxBackoff = 8 * time.Second

	return cfg, nil
}

func mustGet(key string, fileEnv map[string]string) (string, error) {
	v := strings.TrimSpace(get(key, fileEnv, ""))
	if v == "" {
		return "", fmt.Errorf("missing required env %s", key)
	}
	return v, nil
}

func get(key string, fileEnv map[string]string, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	if v, ok := fileEnv[key]; ok {
		return v
	}
	return fallback
}

func getInt(key string, fileEnv map[string]string, fallback int) int {
	v := strings.TrimSpace(get(key, fileEnv, ""))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}
