package config

import (
	"crypto/tls"
	"os"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

type RedisConfig struct {
	// Addr, Username, Password, DB, TLSConfig are populated when a Redis URL is configured.
	// All zero values mean Redis is not configured and should be skipped.
	Addr      string
	Username  string
	Password  string
	DB        int
	TLSConfig *tls.Config

	// DialTimeout limits how long we wait for the first connection.
	// MaxRetries limits reconnect attempts so startup is not blocked.
	DialTimeout time.Duration
	MaxRetries  int
}

func loadRedisConfig() RedisConfig {
	// Precedence: REDIS_URL, then music_REDIS_URL (Vercel integration prefix),
	// then KV_URL. Parse with redis.ParseURL which supports rediss://.
	var redisURL string
	for _, env := range []string{"REDIS_URL", "music_REDIS_URL", "KV_URL"} {
		if v := os.Getenv(env); v != "" {
			redisURL = v
			break
		}
	}

	if redisURL != "" {
		opts, err := redis.ParseURL(redisURL)
		if err != nil {
			// Malformed URL — treat as not configured rather than dialing localhost.
			return RedisConfig{}
		}
		return RedisConfig{
			Addr:        opts.Addr,
			Username:    opts.Username,
			Password:    opts.Password,
			DB:          opts.DB,
			TLSConfig:   opts.TLSConfig,
			DialTimeout: 3 * time.Second,
			MaxRetries:  1,
		}
	}

	// Fallback: REDIS_ADDR / REDIS_PASSWORD / REDIS_DB (documented in .env.example).
	// Useful when a full URL is not available (e.g. docker-compose services).
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		// No Redis configured — skip entirely. Never dial localhost in production.
		return RedisConfig{}
	}

	return RedisConfig{
		Addr:        addr,
		Password:    os.Getenv("REDIS_PASSWORD"),
		DB:          envInt("REDIS_DB", 0),
		DialTimeout: 1 * time.Second,
		MaxRetries:  1,
	}
}

func envInt(name string, def int) int {
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}
