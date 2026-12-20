package config

import (
	"os"
	"testing"
)

func TestLoadRequiresRPCAndWS(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/rwa")
	t.Setenv("SOLANA_RPC_URLS", "http://127.0.0.1:8899")
	t.Setenv("SOLANA_WS_URL", "ws://127.0.0.1:8900")
	if _, err := Load(); err == nil {
		t.Fatal("expected two RPC endpoints")
	}
	t.Setenv("SOLANA_RPC_URLS", "http://127.0.0.1:8899,http://127.0.0.1:8899")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProgramID == "" || cfg.WSURL == "" {
		t.Fatalf("%+v", cfg)
	}
}

func TestStartSlotOptionalUntilCheckpointMissing(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/rwa")
	t.Setenv("SOLANA_RPC_URLS", "http://a,http://b")
	t.Setenv("SOLANA_WS_URL", "ws://a")
	_ = os.Unsetenv("START_SLOT")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.StartSlotSet {
		t.Fatal("START_SLOT should be optional at process start")
	}
}
