// Package config loads runtime settings without reading files or logging secrets.
package config

import (
	"errors"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr             string
	DatabaseURL          string
	LogLevel             slog.Level
	IdempotencyRetention time.Duration
}

func Load(getenv func(string) string) (Config, error) {
	cfg := Config{HTTPAddr: ":8080", DatabaseURL: getenv("DATABASE_URL"), IdempotencyRetention: 168 * time.Hour}
	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	if addr := getenv("HTTP_ADDR"); addr != "" {
		cfg.HTTPAddr = addr
	}
	_, port, err := net.SplitHostPort(cfg.HTTPAddr)
	if err != nil {
		return Config{}, errors.New("HTTP_ADDR must be a host:port address")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return Config{}, errors.New("HTTP_ADDR must contain a port between 1 and 65535")
	}
	if level := getenv("LOG_LEVEL"); level != "" {
		if err := cfg.LogLevel.UnmarshalText([]byte(level)); err != nil {
			return Config{}, errors.New("LOG_LEVEL must be a valid slog level")
		}
	}
	if value := getenv("IDEMPOTENCY_RETENTION_HOURS"); value != "" {
		hours, err := strconv.Atoi(value)
		if err != nil || hours < 24 || hours > 8760 {
			return Config{}, errors.New("IDEMPOTENCY_RETENTION_HOURS must be between 24 and 8760")
		}
		cfg.IdempotencyRetention = time.Duration(hours) * time.Hour
	}
	return cfg, nil
}
