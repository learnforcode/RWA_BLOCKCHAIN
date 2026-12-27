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
	HTTPAddr      string
	TradeAPIURL   string
	InternalToken string
	PollInterval  time.Duration
	BookDepth     int
	TradeLimit    int
	LogLevel      string
}

func Load() (Config, error) {
	cfg := Config{
		HTTPAddr:      envDefault("HTTP_ADDR", ":8084"),
		TradeAPIURL:   strings.TrimRight(strings.TrimSpace(os.Getenv("TRADE_API_URL")), "/"),
		InternalToken: os.Getenv("INTERNAL_TOKEN"),
		LogLevel:      strings.ToLower(envDefault("LOG_LEVEL", "info")),
	}
	if cfg.TradeAPIURL == "" {
		return Config{}, fmt.Errorf("TRADE_API_URL is required")
	}
	if strings.TrimSpace(cfg.InternalToken) == "" {
		return Config{}, fmt.Errorf("INTERNAL_TOKEN is required")
	}
	var err error
	cfg.PollInterval, err = envDuration("POLL_INTERVAL", 500*time.Millisecond)
	if err != nil {
		return Config{}, err
	}
	cfg.BookDepth, err = envInt("BOOK_DEPTH", 10)
	if err != nil {
		return Config{}, err
	}
	if cfg.BookDepth < 1 {
		return Config{}, fmt.Errorf("BOOK_DEPTH must be positive")
	}
	cfg.TradeLimit, err = envInt("TRADE_LIMIT", 50)
	if err != nil {
		return Config{}, err
	}
	if cfg.TradeLimit < 1 {
		return Config{}, fmt.Errorf("TRADE_LIMIT must be positive")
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
