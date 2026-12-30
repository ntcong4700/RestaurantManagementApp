package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"restaurant-management-app/internal/platform/config"
	"restaurant-management-app/internal/platform/httpserver"
	"restaurant-management-app/internal/platform/postgres"
	transport "restaurant-management-app/internal/transport/http"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		// Runtime errors are deliberately sanitized before reaching this point.
		slog.New(slog.NewJSONHandler(os.Stderr, nil)).Error("server stopped", "error", err.Error())
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	pool, err := postgres.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return errors.New("could not listen on HTTP_ADDR")
	}
	server := httpserver.New(cfg.HTTPAddr, transport.NewRouter(func(ctx context.Context) error {
		return postgres.CheckReady(ctx, pool)
	}, logger))
	server.ErrorLog = slog.NewLogLogger(logger.Handler(), slog.LevelError)
	logger.Info("server starting", "address", listener.Addr().String())
	if err := httpserver.Serve(ctx, server, listener); err != nil {
		return errors.New("HTTP server or graceful shutdown failed")
	}
	logger.Info("server stopped")
	return nil
}
