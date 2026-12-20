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

	"reconciler/internal/chain/solana"
	"reconciler/internal/config"
	"reconciler/internal/httpapi"
	"reconciler/internal/reconcile"
	"reconciler/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("reconciler stopped", "err", err)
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

	rpc, err := solana.NewRPC(cfg.RPCURLs)
	if err != nil {
		return err
	}
	gw := solana.NewGateway(rpc, cfg.ProgramID)
	svc := reconcile.New(db, gw, reconcile.Options{
		StaleAfter:        cfg.StaleAfter,
		FinalizedLookback: cfg.FinalizedLookback,
		SampleRatio:       cfg.SampleRatio,
		SampleByAsset:     cfg.SampleByAsset,
	}, slog.Default())

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httpapi.New(svc, slog.Default(), cfg.InternalToken),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", cfg.HTTPAddr)
		errCh <- srv.ListenAndServe()
	}()
	go reconcile.Run(ctx, svc, cfg.Interval, slog.Default())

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
