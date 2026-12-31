package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"restaurant-management-app/internal/auth/adapters/password"
	authpostgres "restaurant-management-app/internal/auth/adapters/postgres"
	"restaurant-management-app/internal/auth/adapters/token"
	"restaurant-management-app/internal/auth/application"
	diningpostgres "restaurant-management-app/internal/dining/adapters/postgres"
	diningapp "restaurant-management-app/internal/dining/application"
	menupostgres "restaurant-management-app/internal/menu/adapters/postgres"
	menuapp "restaurant-management-app/internal/menu/application"
	paymentpostgres "restaurant-management-app/internal/payments/adapters/postgres"
	paymentapp "restaurant-management-app/internal/payments/application"
	"restaurant-management-app/internal/platform/config"
	"restaurant-management-app/internal/platform/httpserver"
	"restaurant-management-app/internal/platform/postgres"
	reportpostgres "restaurant-management-app/internal/reports/adapters/postgres"
	reportapp "restaurant-management-app/internal/reports/application"
	transport "restaurant-management-app/internal/transport/http"
	userpostgres "restaurant-management-app/internal/users/adapters/postgres"
	users "restaurant-management-app/internal/users/application"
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
	params, err := password.ParametersFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	hasher, err := password.New(params)
	if err != nil {
		return err
	}
	auth, err := application.NewService(authpostgres.NewStore(pool), hasher, token.Opaque{}, time.Now)
	if err != nil {
		return err
	}
	staff := users.NewStaffService(auth, token.Opaque{}, hasher, userpostgres.NewStaffStore(pool), time.Now)
	menu := menuapp.NewService(auth, token.Opaque{}, menupostgres.NewStore(pool), time.Now)
	dining := diningapp.NewService(auth, token.Opaque{}, diningpostgres.NewStore(pool), time.Now)
	payments, err := paymentapp.NewService(auth, token.Opaque{}, paymentpostgres.NewStore(pool), time.Now, cfg.IdempotencyRetention)
	if err != nil {
		return errors.New("invalid payment configuration")
	}
	reports := reportapp.NewService(auth, token.Opaque{}, reportpostgres.NewStore(pool), time.Now)
	security := transport.NewSecurityLimits()
	listener, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return errors.New("could not listen on HTTP_ADDR")
	}
	server := httpserver.New(cfg.HTTPAddr, transport.TrustProxies(cfg.TrustedProxies, transport.NewRouter(func(ctx context.Context) error {
		return postgres.CheckReady(ctx, pool)
	}, logger, transport.WithAuth(auth, security), transport.WithStaff(staff, security), transport.WithMenu(menu), transport.WithDining(dining), transport.WithPayments(payments), transport.WithReports(reports))))
	server.ErrorLog = slog.NewLogLogger(logger.Handler(), slog.LevelError)
	logger.Info("server starting", "address", listener.Addr().String())
	if err := httpserver.Serve(ctx, server, listener); err != nil {
		return errors.New("HTTP server or graceful shutdown failed")
	}
	logger.Info("server stopped")
	return nil
}
