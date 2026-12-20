package config

import "testing"

func TestLoadRequiresRPCAndToken(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/rwa")
	t.Setenv("INTERNAL_TOKEN", "dev-token")
	t.Setenv("SOLANA_RPC_URLS", "http://127.0.0.1:8899")
	if _, err := Load(); err == nil {
		t.Fatal("expected two RPC endpoints")
	}
	t.Setenv("SOLANA_RPC_URLS", "http://127.0.0.1:8899,http://127.0.0.1:8899")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SampleRatio != 1 {
		t.Fatalf("sample ratio = %v", cfg.SampleRatio)
	}
	if cfg.Interval.Seconds() != 60 {
		t.Fatalf("interval = %s", cfg.Interval)
	}
}
