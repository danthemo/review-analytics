package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	Port         string
	DatabaseURL  string
	RabbitMQURL  string
	HTTPTimeout  time.Duration
}

func Load() *Config {
	port := getEnv("PORT", "8000")
	if appPort := os.Getenv("APP_PORT"); appPort != "" {
		port = appPort
	}

	dbURL := getDatabaseURL()
	amqpURL := os.Getenv("RABBITMQ_URL")

	timeoutSecStr := getEnv("HTTP_TIMEOUT_SECONDS", "300")
	timeoutSec, err := strconv.Atoi(timeoutSecStr)
	if err != nil {
		timeoutSec = 300
	}

	return &Config{
		Port:        port,
		DatabaseURL: dbURL,
		RabbitMQURL: amqpURL,
		HTTPTimeout: time.Duration(timeoutSec) * time.Second,
	}
}

func getEnv(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func getDatabaseURL() string {
	if explicit := os.Getenv("DATABASE_URL"); explicit != "" {
		return explicit
	}
	user := getEnv("POSTGRES_USER", "postgres")
	password := getEnv("POSTGRES_PASSWORD", "postgres")
	host := getEnv("POSTGRES_HOST", "postgres")
	port := getEnv("POSTGRES_PORT", "5432")
	dbName := getEnv("POSTGRES_DB", "reviews_platform")
	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable", user, password, host, port, dbName)
}
