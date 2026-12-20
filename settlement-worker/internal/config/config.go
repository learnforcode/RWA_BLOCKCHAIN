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
	DatabaseURL     string
	HTTPAddr        string
	InternalToken   string
	MigrationsDir   string
	Migrate         bool
	DBMaxConns      int32
	DBTxTimeout     time.Duration
	WorkerID        string
	RPCURLs         []string
	SettleProgramID string
	AuthorityPubkey string
	FeePayerPubkey  string
	NonceAuthority  string
	NonceAccounts   []string
	SignerURL       string
	TLSCertPath     string
	TLSKeyPath      string
	TLSCAPath       string
	OTELEndpoint    string
	OTELService     string
	LogLevel        string
	LoopIdle        time.Duration
}

func Load() (Config, error) {
	cfg := Config{
		DatabaseURL:     strings.TrimSpace(os.Getenv("DATABASE_URL")),
		HTTPAddr:        envDefault("HTTP_ADDR", ":8081"),
		InternalToken:   os.Getenv("INTERNAL_TOKEN"),
		MigrationsDir:   envDefault("MIGRATIONS_DIR", "../migrations"),
		WorkerID:        envDefault("WORKER_ID", hostnameID()),
		RPCURLs:         splitCSV(os.Getenv("SOLANA_RPC_URLS")),
		SettleProgramID: envDefault("SETTLE_PROGRAM_ID", "6CSYwzbDszYjLcz71SpWVwnkozcjZfU2WRjKTb4hKcXX"),
		AuthorityPubkey: strings.TrimSpace(os.Getenv("AUTHORITY_PUBKEY")),
		FeePayerPubkey:  strings.TrimSpace(os.Getenv("FEE_PAYER_PUBKEY")),
		NonceAuthority:  strings.TrimSpace(os.Getenv("NONCE_AUTHORITY")),
		NonceAccounts:   splitCSV(os.Getenv("NONCE_ACCOUNTS")),
		SignerURL:       strings.TrimRight(strings.TrimSpace(os.Getenv("SIGNER_URL")), "/"),
		TLSCertPath:     strings.TrimSpace(os.Getenv("TLS_CERT_PATH")),
		TLSKeyPath:      strings.TrimSpace(os.Getenv("TLS_KEY_PATH")),
		TLSCAPath:       strings.TrimSpace(os.Getenv("TLS_CA_PATH")),
		OTELEndpoint:    strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")),
		OTELService:     envDefault("OTEL_SERVICE_NAME", "settlement-worker"),
		LogLevel:        strings.ToLower(envDefault("LOG_LEVEL", "info")),
	}
	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	if strings.TrimSpace(cfg.InternalToken) == "" {
		return Config{}, fmt.Errorf("INTERNAL_TOKEN is required")
	}
	if len(cfg.RPCURLs) < 2 {
		return Config{}, fmt.Errorf("SOLANA_RPC_URLS must contain at least two endpoints")
	}
	if cfg.AuthorityPubkey == "" {
		return Config{}, fmt.Errorf("AUTHORITY_PUBKEY is required")
	}
	if len(cfg.NonceAccounts) == 0 {
		return Config{}, fmt.Errorf("NONCE_ACCOUNTS is required")
	}
	if cfg.SignerURL == "" || cfg.TLSCertPath == "" || cfg.TLSKeyPath == "" || cfg.TLSCAPath == "" {
		return Config{}, fmt.Errorf("SIGNER_URL, TLS_CERT_PATH, TLS_KEY_PATH and TLS_CA_PATH are required")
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
	cfg.LoopIdle, err = envDuration("LOOP_IDLE", time.Second)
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

func hostnameID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "worker"
	}
	return fmt.Sprintf("%s-%d", host, os.Getpid())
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
