package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"warehouse-backend/internal/config"
	"warehouse-backend/internal/handler"
	"warehouse-backend/internal/repository"
	"warehouse-backend/migrations"
	"warehouse-backend/seeds"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error("warehouse", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	command := "serve"
	if len(args) > 0 {
		command = args[0]
	}
	switch {
	case command == "serve" && len(args) <= 1:
	case (command == "seed" || command == "reset-demo") && len(args) <= 2:
	default:
		return fmt.Errorf("usage: warehouse [serve | seed [file.json | -] | reset-demo [file.json | -]]")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(log)
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	dbConfig, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("invalid DATABASE_URL")
	}
	db, err := pgxpool.NewWithConfig(startup, dbConfig)
	if err != nil {
		return fmt.Errorf("create database pool: %w", err)
	}
	defer db.Close()
	if err := migrations.Apply(startup, db); err != nil {
		return fmt.Errorf("initialize PostgreSQL: %w", err)
	}

	if command != "serve" || cfg.SeedDemo {
		var input io.Reader
		if len(args) == 2 {
			input = os.Stdin
			if args[1] != "-" {
				file, err := os.Open(args[1])
				if err != nil {
					return err
				}
				defer file.Close()
				input = file
			}
		}
		loaded, err := seeds.Load(startup, db, input, command == "reset-demo")
		if err != nil {
			return fmt.Errorf("load warehouse data: %w", err)
		}
		log.Info("warehouse dataset checked", "loaded", loaded)
	}
	if command != "serve" {
		return nil
	}
	cancel()
	return serve(ctx, cfg, db, log)
}

func serve(ctx context.Context, cfg config.Config, db *pgxpool.Pool, log *slog.Logger) error {
	server := &http.Server{
		Addr:              fmt.Sprintf("0.0.0.0:%d", cfg.Port),
		Handler:           handler.New(repository.New(db), log, cfg.Origins),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	result := make(chan error, 1)
	go func() {
		log.Info("warehouse API listening", "address", server.Addr)
		result <- server.ListenAndServe()
	}()
	select {
	case err := <-result:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
			return err
		}
		return nil
	}
}
