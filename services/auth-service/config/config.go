package config

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"time"
)

type Config struct {
	Env         string
	Port        string
	DatabaseURL string
	RedisURL    string

	JWTSecret              string
	TOTPEncryptionKey      []byte
	TOTPEncryptionPrevKeys [][]byte
	AccessTokenDuration    time.Duration
	RefreshTokenDuration time.Duration
	VerificationTTL      time.Duration

	FrontendURL string
	AdminEmails []string

	// Kafka
	KafkaBrokers []string

	// SMTP
	SMTPHost string
	SMTPPort string
	SMTPUser string
	SMTPPass string
}

func Load() (*Config, error) {
	cfg := &Config{
		Env:         getEnv("ENV", "development"),
		Port:        getEnv("PORT", "8001"),
		DatabaseURL: getEnv("DATABASE_URL", ""),
		RedisURL:    getEnv("REDIS_URL", ""),
		JWTSecret:   getEnv("JWT_SECRET", ""),

		AccessTokenDuration:  parseDuration("ACCESS_TOKEN_DURATION", 10*time.Minute),
		RefreshTokenDuration: parseDuration("REFRESH_TOKEN_DURATION", 7*24*time.Hour),
		VerificationTTL:      parseDuration("VERIFICATION_TTL", 15*time.Minute),

		FrontendURL: getEnv("FRONTEND_URL", ""),
		AdminEmails: parseLowerSlice("ADMIN_EMAILS"),

		KafkaBrokers: parseStringSlice("KAFKA_BROKERS", []string{"kafka:29092"}),

		SMTPHost: getEnv("SMTP_HOST", ""),
		SMTPPort: getEnv("SMTP_PORT", ""),
		SMTPUser: getEnv("SMTP_USER", ""),
		SMTPPass: getEnv("SMTP_PASS", ""),
	}

	if cfg.JWTSecret == "" {
		return nil, errors.New("JWT_SECRET is required")
	}
	if cfg.DatabaseURL == "" {
		return nil, errors.New("DATABASE_URL is required")
	}
	if cfg.RedisURL == "" {
		return nil, errors.New("REDIS_URL is required")
	}

	// ключ шифрования TOTP-секретов: вне development обязателен явный TOTP_ENCRYPTION_KEY (base64, 32 байта),
	// чтобы ротация JWT_SECRET не ломала существующие секреты; в development допускается производный от JWT_SECRET
	if raw := strings.TrimSpace(os.Getenv("TOTP_ENCRYPTION_KEY")); raw != "" {
		key, err := parseTOTPKey(raw, "TOTP_ENCRYPTION_KEY")
		if err != nil {
			return nil, err
		}
		cfg.TOTPEncryptionKey = key
	} else if cfg.Env != "development" {
		return nil, errors.New("TOTP_ENCRYPTION_KEY is required outside development")
	} else {
		sum := sha256.Sum256([]byte("chavo-totp-v1:" + cfg.JWTSecret))
		cfg.TOTPEncryptionKey = sum[:]
	}

	// предыдущие ключи шифрования TOTP для бесшовной ротации и переезда с fallback от JWT_SECRET
	if rawPrev := strings.TrimSpace(os.Getenv("TOTP_ENCRYPTION_KEY_PREV")); rawPrev != "" {
		for _, part := range strings.Split(rawPrev, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			key, err := parseTOTPKey(part, "TOTP_ENCRYPTION_KEY_PREV")
			if err != nil {
				return nil, err
			}
			cfg.TOTPEncryptionPrevKeys = append(cfg.TOTPEncryptionPrevKeys, key)
		}
	}

	return cfg, nil
}

func parseTOTPKey(raw, name string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(key) != 32 {
		return nil, errors.New(name + " must be base64-encoded 32 bytes")
	}
	return key, nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func parseDuration(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return fallback
	}
	return d
}

func parseStringSlice(key string, fallback []string) []string {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	parts := strings.Split(v, ",")
	res := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			res = append(res, trimmed)
		}
	}
	if len(res) == 0 {
		return fallback
	}
	return res
}

func parseLowerSlice(key string) []string {
	v := os.Getenv(key)
	if v == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	res := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.ToLower(strings.TrimSpace(p)); trimmed != "" {
			res = append(res, trimmed)
		}
	}
	return res
}
