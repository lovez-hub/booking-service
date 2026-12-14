// Package config reads the process configuration and the JWT signing key.
package config

import (
	"crypto/rsa"
	"crypto/tls"
	"errors"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"room-booking/internal/servertls"
)

type Config struct {
	DemoAuth               bool
	ServerTLS              *tls.Config
	ConferenceURL          string
	ConferenceSignal       bool
	ConferencePollInterval time.Duration
	DatabaseURL            string
	HTTPAddr               string
	RedisAddr              string
	KeyPath                string
	LegacyKey              []byte
}

func Load() (Config, error) {
	serverTLS, err := servertls.Load()
	if err != nil {
		return Config{}, err
	}
	c := Config{
		ServerTLS:     serverTLS,
		ConferenceURL: os.Getenv("CONFERENCE_URL"),
		DatabaseURL:   os.Getenv("DATABASE_URL"),
		HTTPAddr:      os.Getenv("HTTP_ADDR"),
		RedisAddr:     os.Getenv("REDIS_ADDR"),
		KeyPath:       os.Getenv("JWT_PRIVATE_KEY_PATH"),
		LegacyKey:     []byte(os.Getenv("JWT_SECRET")),
	}
	if c.DatabaseURL == "" {
		return Config{}, errors.New("DATABASE_URL is required")
	}
	switch os.Getenv("BOOKING_AUTH_MODE") {
	case "", "restricted":
	case "demo":
		c.DemoAuth = true
	default:
		return Config{}, errors.New("BOOKING_AUTH_MODE must be restricted or demo")
	}
	if len(c.LegacyKey) > 0 && len(c.LegacyKey) < 32 {
		return Config{}, errors.New("legacy JWT_SECRET must contain at least 32 bytes")
	}
	if c.HTTPAddr == "" {
		c.HTTPAddr = ":8080"
	}
	if c.ConferenceURL == "" {
		c.ConferenceURL = "http://127.0.0.1:8082"
	}
	switch os.Getenv("CONFERENCE_WAIT_MODE") {
	case "", "signal":
		c.ConferenceSignal = true
	case "poll":
	default:
		return Config{}, errors.New("CONFERENCE_WAIT_MODE must be signal or poll")
	}
	c.ConferencePollInterval = 500 * time.Millisecond
	if raw := os.Getenv("CONFERENCE_POLL_INTERVAL"); raw != "" {
		interval, err := time.ParseDuration(raw)
		if err != nil || interval <= 0 {
			return Config{}, errors.New("CONFERENCE_POLL_INTERVAL must be a positive duration")
		}
		c.ConferencePollInterval = interval
	}
	if c.KeyPath == "" {
		c.KeyPath = "secrets/private.pem"
	}
	return c, nil
}

func (c Config) SigningKey() (*rsa.PrivateKey, error) {
	data, err := os.ReadFile(c.KeyPath)
	if err != nil {
		return nil, err
	}
	key, err := jwt.ParseRSAPrivateKeyFromPEM(data)
	if err != nil || key.N.BitLen() < 2048 {
		return nil, errors.New("invalid JWT signing key: expected an RSA private key of at least 2048 bits")
	}
	return key, nil
}
