package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	t.Setenv("BOOKING_AUTH_MODE", "")
	t.Setenv("HTTP_ADDR", "")
	t.Setenv("REDIS_ADDR", "")
	t.Setenv("JWT_PRIVATE_KEY_PATH", "")
	t.Setenv("JWT_SECRET", "")
	t.Setenv("DATABASE_URL", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error for missing database URL")
	}
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	cfg, err := Load()
	if err != nil || cfg.HTTPAddr != ":8080" || cfg.KeyPath != "secrets/private.pem" || len(cfg.LegacyKey) != 0 {
		t.Fatalf("unexpected defaults, error = %v", err)
	}
	t.Setenv("JWT_SECRET", "too-short")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error for a short legacy key")
	}
}

func TestAuthMode(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("JWT_SECRET", "")
	for _, tt := range []struct {
		name, mode  string
		demo, valid bool
	}{
		{"default", "", false, true},
		{"restricted", "restricted", false, true},
		{"explicit demo", "demo", true, true},
		{"typo", "demos", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("BOOKING_AUTH_MODE", tt.mode)
			cfg, err := Load()
			if (err == nil) != tt.valid || cfg.DemoAuth != tt.demo {
				t.Fatalf("demo=%t error=%v", cfg.DemoAuth, err)
			}
		})
	}
}

func TestConferenceWaitConfig(t *testing.T) {
	t.Setenv("BOOKING_AUTH_MODE", "")
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("JWT_SECRET", "")
	for _, tt := range []struct {
		mode, interval string
		signal         bool
		delay          time.Duration
		valid          bool
	}{
		{"", "", true, 500 * time.Millisecond, true},
		{"signal", "500ms", true, 500 * time.Millisecond, true},
		{"poll", "100ms", false, 100 * time.Millisecond, true},
		{"unknown", "100ms", false, 0, false},
		{"poll", "0s", false, 0, false},
		{"signal", "nonsense", false, 0, false},
	} {
		t.Run(tt.mode+"-"+tt.interval, func(t *testing.T) {
			t.Setenv("CONFERENCE_WAIT_MODE", tt.mode)
			t.Setenv("CONFERENCE_POLL_INTERVAL", tt.interval)
			cfg, err := Load()
			if (err == nil) != tt.valid || (tt.valid && (cfg.ConferenceSignal != tt.signal || cfg.ConferencePollInterval != tt.delay)) {
				t.Fatalf("signal=%t interval=%s error=%v", cfg.ConferenceSignal, cfg.ConferencePollInterval, err)
			}
		})
	}
}

func TestInvalidKeyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key.pem")
	c := Config{KeyPath: path}
	if _, err := c.SigningKey(); err == nil {
		t.Fatal("missing key accepted")
	}
	if err := os.WriteFile(path, []byte("invalid PEM"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SigningKey(); err == nil {
		t.Fatal("invalid key accepted")
	}
}
