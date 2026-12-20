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

	"chain-indexer/internal/chain/solana"
	"chain-indexer/internal/config"
	"chain-indexer/internal/httpapi"
	"chain-indexer/internal/index"
	"chain-indexer/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("chain-indexer stopped", "err", err)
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
	svc := index.New(rpc, db, cfg.ProgramID, cfg.StartSlot, cfg.StartSlotSet, slog.Default())

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httpapi.New(),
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
	go holdLockAndRun(ctx, db, svc, cfg, slog.Default())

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

func holdLockAndRun(ctx context.Context, db *store.Store, svc *index.Service, cfg config.Config, log *slog.Logger) {
	for {
		if ctx.Err() != nil {
			return
		}
		lock, held, err := db.TryLock(ctx)
		if err != nil {
			log.Error("advisory lock failed", "err", err)
			if !sleep(ctx, cfg.PollInterval) {
				return
			}
			continue
		}
		if !held {
			log.Info("another replica holds solana-settlement; standing by")
			if !sleep(ctx, cfg.PollInterval) {
				return
			}
			continue
		}
		log.Info("acquired indexer lock", "stream", "solana-settlement")
		svc.WithLock(lock)
		index.Run(ctx, svc, cfg.WSURL, cfg.PollInterval, log)
		lock.Release(context.Background())
		return
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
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
