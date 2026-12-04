// Package config assembles the realtime-hub runtime configuration: etc yaml
// struct fields + environment variable secret overrides (compose injection
// consistent with the other services).
package config

import (
	"errors"
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// Config is the service configuration. JwtSecret is required (yaml or JWT_SECRET
// env); /internal/publish always returns 403 when InternalToken is unconfigured
// (deny by default).
type Config struct {
	Listen         string `yaml:"Listen"`
	WriteTimeoutMs int    `yaml:"WriteTimeoutMs"`
	PingIntervalMs int    `yaml:"PingIntervalMs"`
	SendQueueSize  int    `yaml:"SendQueueSize"`
	JwtSecret      string `yaml:"JwtSecret"`
	InternalToken  string `yaml:"InternalToken"`
	// RedisAddr empty = single-instance in-memory mode; when set, enables Redis
	// pub/sub cross-instance delivery (best effort: Redis failures only lose
	// cross-instance frames, local delivery is unaffected).
	RedisAddr     string `yaml:"RedisAddr"`
	RedisPassword string `yaml:"RedisPassword"`
	// PushWebhook empty = no push; when set, users with zero deliveries in
	// single-instance mode are reported to this address (the vendor push bridge
	// seam; the bridge service converts to APNs/FCM etc.).
	PushWebhook string `yaml:"PushWebhook"`
	PushToken   string `yaml:"PushToken"`
}

// Load reads the yaml and applies defaults and environment variable overrides.
func Load(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	if err := yaml.Unmarshal(b, &c); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}

	if v := os.Getenv("JWT_SECRET"); v != "" {
		c.JwtSecret = v
	}
	if v := os.Getenv("REALTIME_INTERNAL_TOKEN"); v != "" {
		c.InternalToken = v
	}
	if v := os.Getenv("REALTIME_REDIS_ADDR"); v != "" {
		c.RedisAddr = v
	}
	if v := os.Getenv("REALTIME_REDIS_PASSWORD"); v != "" {
		c.RedisPassword = v
	}
	if v := os.Getenv("REALTIME_PUSH_WEBHOOK"); v != "" {
		c.PushWebhook = v
	}
	if v := os.Getenv("REALTIME_PUSH_TOKEN"); v != "" {
		c.PushToken = v
	}

	if c.Listen == "" {
		c.Listen = ":8893"
	}
	if c.WriteTimeoutMs <= 0 {
		c.WriteTimeoutMs = int((10 * time.Second).Milliseconds())
	}
	if c.PingIntervalMs <= 0 {
		c.PingIntervalMs = int((30 * time.Second).Milliseconds())
	}
	if c.SendQueueSize <= 0 {
		c.SendQueueSize = 16
	}
	if c.JwtSecret == "" {
		return Config{}, errors.New("JwtSecret required (yaml JwtSecret or JWT_SECRET env)")
	}
	return c, nil
}

// WriteTimeout / PingInterval are duration accessors (the semantic outlet of the millisecond config fields).
func (c Config) WriteTimeout() time.Duration {
	return time.Duration(c.WriteTimeoutMs) * time.Millisecond
}
func (c Config) PingInterval() time.Duration {
	return time.Duration(c.PingIntervalMs) * time.Millisecond
}
