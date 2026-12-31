package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"restaurant-management-app/internal/platform/migration"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: migrate up | status | down --allow-destructive")
	}
	command := args[0]
	switch command {
	case "up", "status":
		if len(args) != 1 {
			return errors.New("up and status do not accept arguments")
		}
	case "down":
		if len(args) != 2 || args[1] != "--allow-destructive" {
			return errors.New("down requires --allow-destructive; back up the database first")
		}
	default:
		return errors.New("unknown command; use up, status, or down --allow-destructive")
	}
	runner, err := migration.New(getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer runner.Close()
	switch command {
	case "up":
		if err := runner.Up(ctx); err != nil {
			return err
		}
	case "down":
		if err := runner.Down(ctx); err != nil {
			return err
		}
	}
	status, err := runner.Status(ctx)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(status)
}
