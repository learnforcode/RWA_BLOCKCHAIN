package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"settlement-worker/internal/chain/solana"
	"settlement-worker/internal/config"
	"settlement-worker/internal/httpapi"
	"settlement-worker/internal/obs"
	"settlement-worker/internal/settlement"
	"settlement-worker/internal/signer"
	"settlement-worker/internal/store"
	"settlement-worker/internal/worker"
)

func main() {
	if err := run(); err != nil {
		slog.Error("settlement-worker stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel(cfg.LogLevel)})))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	shutdownTrace, err := obs.Setup(ctx, cfg.OTELEndpoint, cfg.OTELService)
	if err != nil {
		return err
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = shutdownTrace(shutCtx)
	}()

	db, err := store.Open(ctx, cfg.DatabaseURL, cfg.DBMaxConns, cfg.DBTxTimeout)
	if err != nil {
		return err
	}
	defer db.Close()
	if cfg.Migrate {
		if err := db.Migrate(ctx, cfg.MigrationsDir); err != nil {
			return err
		}
		slog.Info("migrations applied", "dir", cfg.MigrationsDir)
	}
	nonceAuth := cfg.NonceAuthority
	if nonceAuth == "" {
		nonceAuth = cfg.AuthorityPubkey
	}
	if err := db.SeedNonces(ctx, nonceAuth, cfg.NonceAccounts); err != nil {
		return err
	}

	rpc, err := solana.NewRPC(cfg.RPCURLs)
	if err != nil {
		return err
	}
	gw := solana.NewGateway(rpc, cfg.SettleProgramID, cfg.AuthorityPubkey, cfg.FeePayerPubkey, nonceAuth, db)
	signerClient, err := signer.New(cfg.SignerURL, cfg.TLSCertPath, cfg.TLSKeyPath, cfg.TLSCAPath, 5*time.Second)
	if err != nil {
		return err
	}
	svc := settlement.New(db, gw, signerClient, cfg.WorkerID, slog.Default())

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httpapi.New(svc, db, slog.Default(), cfg.InternalToken),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", cfg.HTTPAddr, "worker_id", cfg.WorkerID)
		errCh <- srv.ListenAndServe()
	}()
	go worker.Run(ctx, svc, db, cfg.LoopIdle, slog.Default())

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutCtx)
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func logLevel(name string) slog.Level {
	switch name {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
