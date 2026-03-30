package configs

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Config holds all application configuration loaded from environment variables.
type Config struct {
	ServerPort  string
	DBDSN       string
	LogLevel    string
	RedisAddr   string
	WorkerCount int
	MaxRetries  int
}

// Load reads configuration from environment variables with sensible defaults.
// It also attempts to load a .env file from the current directory.
func Load() (*Config, error) {
	// Attempt to load .env file (ignore errors — env vars may be set directly)
	loadEnvFile(".env")

	cfg := &Config{
		ServerPort:  getEnv("SERVER_PORT", "8080"),
		DBDSN:       getEnv("DB_DSN", "postgres://postgres:postgres@localhost:5432/payment_gateway?sslmode=disable"),
		LogLevel:    getEnv("LOG_LEVEL", "debug"),
		RedisAddr:   getEnv("REDIS_ADDR", "localhost:6379"),
		WorkerCount: getEnvInt("WORKER_COUNT", 4),
		MaxRetries:  getEnvInt("MAX_RETRIES", 3),
	}

	if cfg.DBDSN == "" {
		return nil, fmt.Errorf("DB_DSN is required")
	}

	return cfg, nil
}

// loadEnvFile reads a .env file and sets environment variables.
// Lines starting with # are comments. Format: KEY=VALUE
func loadEnvFile(path string) {
	file, err := os.Open(path)
	if err != nil {
		return
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		// Only set if not already set (env vars take precedence)
		if os.Getenv(key) == "" {
			os.Setenv(key, value)
		}
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	i, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return i
}
