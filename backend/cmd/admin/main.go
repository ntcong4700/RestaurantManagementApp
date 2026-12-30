package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/term"

	"restaurant-management-app/internal/auth/adapters/password"
	"restaurant-management-app/internal/platform/postgres"
	userpostgres "restaurant-management-app/internal/users/adapters/postgres"
	"restaurant-management-app/internal/users/application"
	"restaurant-management-app/internal/users/domain"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Getenv, readPassword, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func readPassword(prompt string) ([]byte, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return nil, errors.New("password input requires an interactive terminal")
	}
	fmt.Fprint(os.Stderr, prompt)
	secret, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	return secret, err
}

func run(ctx context.Context, args []string, getenv func(string) string, readSecret func(string) ([]byte, error), out io.Writer) error {
	if len(args) != 3 || args[0] != "bootstrap-root" || args[1] != "--username" {
		return errors.New("usage: admin bootstrap-root --username <username>; password is entered privately at the terminal")
	}
	username := args[2]
	if err := domain.ValidateUsername(username); err != nil {
		return err
	}
	dsn := getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	params, err := password.ParametersFromEnv(getenv)
	if err != nil {
		return err
	}
	hasher, err := password.New(params)
	if err != nil {
		return err
	}
	pool, err := postgres.NewPool(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = postgres.CheckReady(checkCtx, pool)
	cancel()
	if err != nil {
		return errors.New("database is not ready; run migrations and check connectivity first")
	}
	secret, err := readSecret("Root password (12-128 bytes): ")
	defer clear(secret)
	if err != nil {
		return errors.New("could not read password privately from terminal")
	}
	if err := domain.ValidatePassword(secret); err != nil {
		return err
	}
	confirmation, err := readSecret("Confirm root password: ")
	defer clear(confirmation)
	if err != nil {
		return errors.New("could not read password confirmation privately from terminal")
	}
	if subtle.ConstantTimeCompare(secret, confirmation) != 1 {
		return errors.New("password confirmation does not match")
	}
	usecase := application.NewBootstrapRoot(userpostgres.NewRootStore(pool), hasher)
	id, err := usecase.Execute(ctx, username, secret)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]string{"id": id, "username": username, "role": "root"})
}
