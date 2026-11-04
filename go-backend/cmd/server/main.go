package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/lib/pq"

	"go-backend/internal/broker"
	"go-backend/internal/collector"
	"go-backend/internal/config"
	"go-backend/internal/handler"
	"go-backend/internal/repository"
	"go-backend/internal/service"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	cfg := config.Load()
	logger.Info("starting reviews-platform backend", "port", cfg.Port, "version", "Go 1.26.5")

	// 1. Initialize PostgreSQL connection
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		logger.Error("failed to open database connection", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	// Wait and ping database with retry
	var pingErr error
	for i := 1; i <= 15; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		pingErr = db.PingContext(ctx)
		cancel()
		if pingErr == nil {
			logger.Info("connected to PostgreSQL successfully")
			break
		}
		logger.Warn("waiting for database connection...", "attempt", i, "error", pingErr)
		time.Sleep(2 * time.Second)
	}
	if pingErr != nil {
		logger.Error("unable to reach database after retries", "error", pingErr)
		os.Exit(1)
	}

	repo := repository.NewPostgresRepository(db, logger)
	if err := repo.InitSchema(context.Background()); err != nil {
		logger.Error("failed to initialize schema", "error", err)
		os.Exit(1)
	}

	// 2. Initialize Message Broker (RabbitMQ with Fallback)
	var brokerClient broker.BrokerClient
	if cfg.RabbitMQURL != "" {
		rmqBroker, err := broker.NewRabbitMQBroker(cfg.RabbitMQURL, logger)
		if err != nil {
			logger.Warn("RabbitMQ unavailable, falling back to local worker broker", "error", err)
			brokerClient = broker.NewFallbackBroker(logger)
		} else {
			brokerClient = rmqBroker
			defer brokerClient.Close()
		}
	} else {
		logger.Info("RABBITMQ_URL not provided, using fallback broker")
		brokerClient = broker.NewFallbackBroker(logger)
	}

	// 3. Initialize Collectors & Services
	httpClient := &http.Client{
		Timeout: cfg.HTTPTimeout,
	}
	wbCollector := collector.NewWildberriesCollector(httpClient, logger)
	pipeline := service.NewPipelineService(repo, brokerClient, wbCollector, logger)

	// 4. Initialize HTTP Handler & Router
	h := handler.NewHandler(repo, pipeline, logger)
	srv := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      h.InitRoutes(),
		ReadTimeout:  cfg.HTTPTimeout,
		WriteTimeout: cfg.HTTPTimeout,
	}

	// 5. Graceful shutdown
	go func() {
		logger.Info("HTTP server listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("HTTP server stopped unexpectedly", "error", err)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("shutting down HTTP server...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("server forced to shutdown", "error", err)
	}
	logger.Info("backend exited cleanly")
}
