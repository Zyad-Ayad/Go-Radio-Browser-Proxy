package config

import (
	"log"
	"os"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	Port              string
	AllHostsRefresh   time.Duration
	WorkingCheckEvery time.Duration
	RequestTimeout    time.Duration
	UserAgent         string
}

func LoadConfig() *Config {
	_ = godotenv.Load(".env") // load from .env silently

	return &Config{
		Port:              getEnv("PORT", "3000"),
		AllHostsRefresh:   getDuration("ALL_HOSTS_REFRESH", 24*time.Hour),
		WorkingCheckEvery: getDuration("WORKING_CHECK_EVERY", 10*time.Minute),
		RequestTimeout:    getDuration("REQUEST_TIMEOUT", 5*time.Second),
		UserAgent:         getEnv("USER_AGENT", "Videolan/4"),
	}
}

func getEnv(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func getDuration(key string, fallback time.Duration) time.Duration {
	if val := os.Getenv(key); val != "" {
		dur, err := time.ParseDuration(val)
		if err != nil {
			log.Printf("[WARN] Invalid duration for %s: %v. Using default: %s", key, err, fallback)
			return fallback
		}
		return dur
	}
	return fallback
}
