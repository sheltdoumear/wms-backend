package config

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Port        int
	DatabaseURL string
	LogLevel    slog.Level
	Origins     []string
	SeedDemo    bool
}

func Load() (Config, error) {
	var cfg Config
	cfg.DatabaseURL = os.Getenv("DATABASE_URL")
	if strings.TrimSpace(cfg.DatabaseURL) == "" {
		return cfg, fmt.Errorf("DATABASE_URL is required")
	}

	var err error
	cfg.Port, err = strconv.Atoi(env("APP_PORT", "8080"))
	if err != nil || cfg.Port < 1 || cfg.Port > 65535 {
		return cfg, fmt.Errorf("APP_PORT must be an integer from 1 to 65535")
	}
	if err := cfg.LogLevel.UnmarshalText([]byte(env("LOG_LEVEL", "info"))); err != nil {
		return cfg, fmt.Errorf("invalid LOG_LEVEL: %w", err)
	}

	for _, origin := range strings.Split(env("CORS_ALLOWED_ORIGINS", "*"), ",") {
		if origin = strings.TrimSpace(origin); origin != "" {
			cfg.Origins = append(cfg.Origins, origin)
		}
	}
	cfg.SeedDemo, err = strconv.ParseBool(env("SEED_DEMO", "false"))
	if err != nil {
		return cfg, fmt.Errorf("SEED_DEMO must be a boolean")
	}
	return cfg, nil
}

func env(name, fallback string) string {
	if value, ok := os.LookupEnv(name); ok {
		return value
	}
	return fallback
}
