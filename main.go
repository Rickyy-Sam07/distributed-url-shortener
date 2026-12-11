package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("Shortener stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	key := os.Getenv("API_KEY")
	if len(key) < 16 || strings.TrimSpace(key) != key {
		return errors.New("API_KEY must be at least 16 characters with no leading or trailing whitespace")
	}
	redisOptions, err := redis.ParseURL(os.Getenv("REDIS_URL"))
	if err != nil {
		return errors.New("REDIS_URL must be a valid Redis connection URL")
	}
	redisOptions.DialTimeout = time.Second
	redisOptions.ReadTimeout = time.Second
	redisOptions.WriteTimeout = time.Second
	redisOptions.ContextTimeoutEnabled = true
	cache := redis.NewClient(redisOptions)
	defer cache.Close()

	startup, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	shards := linkStore{}
	for i := range shards {
		env := fmt.Sprintf("DATABASE_URL_%d", i)
		dsn := os.Getenv(env)
		if dsn == "" {
			return fmt.Errorf("%s is required", env)
		}
		db, err := sql.Open("pgx", dsn)
		if err != nil {
			return fmt.Errorf("could not open shard %d", i)
		}
		defer db.Close()
		db.SetMaxOpenConns(12)
		db.SetMaxIdleConns(3)
		db.SetConnMaxIdleTime(5 * time.Minute)
		if err := prepareShard(startup, db); err != nil {
			return fmt.Errorf("could not prepare PostgreSQL shard %d: %w", i, err)
		}
		shards[i] = db
	}
	if err := cache.Ping(startup).Err(); err != nil {
		return errors.New("could not connect to Redis")
	}
	cancel()

	instance := os.Getenv("INSTANCE_ID")
	if instance == "" {
		instance = "backend"
	}
	app := shortener{store: shards, cache: cache, apiKey: key, instance: instance}
	server := &http.Server{
		Addr:              ":8080",
		Handler:           app.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       time.Minute,
	}
	serverErrors := make(chan error, 1)
	go func() {
		slog.Info("Shortener backend listening", "backend", instance, "port", 8080)
		serverErrors <- server.ListenAndServe()
	}()
	select {
	case err := <-serverErrors:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}
