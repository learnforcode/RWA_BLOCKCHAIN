package config

import "testing"

func TestLoadRequiresTradeAPIAndToken(t *testing.T) {
	t.Setenv("TRADE_API_URL", "")
	t.Setenv("INTERNAL_TOKEN", "dev-token")
	if _, err := Load(); err == nil {
		t.Fatal("expected TRADE_API_URL")
	}
	t.Setenv("TRADE_API_URL", "http://127.0.0.1:8080")
	t.Setenv("INTERNAL_TOKEN", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected INTERNAL_TOKEN")
	}
	t.Setenv("INTERNAL_TOKEN", "dev-token")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPAddr != ":8084" {
		t.Fatalf("addr = %s", cfg.HTTPAddr)
	}
}
