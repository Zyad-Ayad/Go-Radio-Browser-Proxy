package config

import (
	"log"
	"os"
	"strconv"
	"time"

	"github.com/joho/godotenv"
)

type Config struct {
	Port              string
	AllHostsRefresh   time.Duration
	WorkingCheckEvery time.Duration
	RequestTimeout    time.Duration
	UserAgent         string

	CacheTTL          time.Duration
	CacheMaxItems     int
	CacheHitThreshold int
}

func LoadConfig() *Config {
	_ = godotenv.Load(".env") // load from .env silently

	return &Config{
		Port:              getEnv("PORT", "3000"),
		AllHostsRefresh:   getDuration("ALL_HOSTS_REFRESH", 24*time.Hour),
		WorkingCheckEvery: getDuration("WORKING_CHECK_EVERY", 10*time.Minute),
		RequestTimeout:    getDuration("REQUEST_TIMEOUT", 5*time.Second),
		UserAgent:         getEnv("USER_AGENT", "Videolan/4"),

		CacheTTL:          getDuration("CACHE_TTL", 1*time.Hour),
		CacheMaxItems:     getInt("CACHE_MAX_ITEMS", 5),
		CacheHitThreshold: getInt("CACHE_HIT_THRESHOLD", 5),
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

func getInt(key string, fallback int) int {
	if val := os.Getenv(key); val != "" {
		i, err := strconv.Atoi(val)
		if err != nil {
			log.Printf("[WARN] Invalid int for %s: %v. Using default: %d", key, err, fallback)
			return fallback
		}
		return i
	}
	return fallback
}
