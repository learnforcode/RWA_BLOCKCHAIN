package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the process configuration. Required values are checked at startup.
type Config struct {
	DatabaseURL   string
	HTTPAddr      string
	InternalToken string
	MigrationsDir string
	Migrate       bool
	DBMaxConns    int32
	DBTxTimeout   time.Duration
	OTELEndpoint  string
	OTELService   string
	LogLevel      string
}

func Load() (Config, error) {
	cfg := Config{
		DatabaseURL:   strings.TrimSpace(os.Getenv("DATABASE_URL")),
		HTTPAddr:      envDefault("HTTP_ADDR", ":8080"),
		InternalToken: os.Getenv("INTERNAL_TOKEN"),
		MigrationsDir: envDefault("MIGRATIONS_DIR", "../migrations"),
		OTELEndpoint:  strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")),
		OTELService:   envDefault("OTEL_SERVICE_NAME", "trade-api"),
		LogLevel:      strings.ToLower(envDefault("LOG_LEVEL", "info")),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	if strings.TrimSpace(cfg.InternalToken) == "" {
		return Config{}, fmt.Errorf("INTERNAL_TOKEN is required")
	}
	var err error
	cfg.Migrate, err = envBool("MIGRATE", true)
	if err != nil {
		return Config{}, err
	}
	maxConns, err := envInt("DB_MAX_CONNS", 16)
	if err != nil {
		return Config{}, err
	}
	if maxConns < 1 {
		return Config{}, fmt.Errorf("DB_MAX_CONNS must be positive")
	}
	cfg.DBMaxConns = int32(maxConns)
	cfg.DBTxTimeout, err = envDuration("DB_TX_TIMEOUT", 5*time.Second)
	if err != nil {
		return Config{}, err
	}
	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, fmt.Errorf("LOG_LEVEL must be debug, info, warn, or error")
	}
	return cfg, nil
}

func envDefault(key, fallback string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	return v
}

func envBool(key string, fallback bool) (bool, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%s: %w", key, err)
	}
	return b, nil
}

func envInt(key string, fallback int) (int, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return n, nil
}

func envDuration(key string, fallback time.Duration) (time.Duration, error) {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("%s must be positive", key)
	}
	return d, nil
}
