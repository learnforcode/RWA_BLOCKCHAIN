package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const defaultProgramID = "6CSYwzbDszYjLcz71SpWVwnkozcjZfU2WRjKTb4hKcXX"

// Config is the process configuration. Required values are checked at startup.
type Config struct {
	DatabaseURL   string
	HTTPAddr      string
	MigrationsDir string
	Migrate       bool
	DBMaxConns    int32
	DBTxTimeout   time.Duration
	RPCURLs       []string
	WSURL         string
	ProgramID     string
	StartSlot     int64
	StartSlotSet  bool
	LogLevel      string
	PollInterval  time.Duration
}

func Load() (Config, error) {
	cfg := Config{
		DatabaseURL:   strings.TrimSpace(os.Getenv("DATABASE_URL")),
		HTTPAddr:      envDefault("HTTP_ADDR", ":8082"),
		MigrationsDir: envDefault("MIGRATIONS_DIR", "../migrations"),
		RPCURLs:       splitCSV(os.Getenv("SOLANA_RPC_URLS")),
		WSURL:         strings.TrimSpace(os.Getenv("SOLANA_WS_URL")),
		ProgramID:     firstNonEmpty(os.Getenv("SETTLEMENT_PROGRAM_ID"), os.Getenv("SETTLE_PROGRAM_ID"), defaultProgramID),
		LogLevel:      strings.ToLower(envDefault("LOG_LEVEL", "info")),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	if len(cfg.RPCURLs) < 2 {
		return Config{}, fmt.Errorf("SOLANA_RPC_URLS must contain at least two endpoints")
	}
	if cfg.WSURL == "" {
		return Config{}, fmt.Errorf("SOLANA_WS_URL is required")
	}
	if cfg.ProgramID == "" {
		return Config{}, fmt.Errorf("SETTLEMENT_PROGRAM_ID is required")
	}

	var err error
	cfg.Migrate, err = envBool("MIGRATE", true)
	if err != nil {
		return Config{}, err
	}
	maxConns, err := envInt("DB_MAX_CONNS", 8)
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
	cfg.PollInterval, err = envDuration("POLL_INTERVAL", time.Second)
	if err != nil {
		return Config{}, err
	}

	if raw := strings.TrimSpace(os.Getenv("START_SLOT")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return Config{}, fmt.Errorf("START_SLOT: %w", err)
		}
		if n < 0 {
			return Config{}, fmt.Errorf("START_SLOT must be >= 0")
		}
		cfg.StartSlot = n
		cfg.StartSlotSet = true
	}

	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, fmt.Errorf("LOG_LEVEL must be debug, info, warn, or error")
	}
	return cfg, nil
}

func splitCSV(v string) []string {
	var out []string
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func envDefault(key, fallback string) string {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	return v
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v != "" {
			return v
		}
	}
	return ""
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
