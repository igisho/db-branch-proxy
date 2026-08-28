package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
)

// Config holds all proxy configuration, loaded from environment variables.
type Config struct {
	ProxyPort    int
	MCPPort      int
	Backend      string
	LogLevel     string
	DBHost       string
	DBPort       int
	DBUser       string
	DBPassword   string
	Separator    string
	TTL          time.Duration
	CleanupEvery time.Duration
	CloneTimeout time.Duration
	ConnTimeout  time.Duration
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	KeepAlive    time.Duration
	SourceGuard  []string
}

func DefaultConfig() Config {
	return Config{
		ProxyPort:    5009,
		MCPPort:      9081,
		Backend:      "mysql",
		LogLevel:     "info",
		DBHost:       "localhost",
		DBPort:       3306,
		DBUser:       "root",
		DBPassword:   "",
		Separator:    "__",
		TTL:          30 * time.Minute,
		CleanupEvery: 5 * time.Minute,
		CloneTimeout: 5 * time.Minute,
		ConnTimeout:  10 * time.Second,
		ReadTimeout:  10 * time.Minute,
		WriteTimeout: 10 * time.Minute,
		KeepAlive:    30 * time.Second,
	}
}

// Load reads configuration from environment variables.
func Load() Config {
	cfg := DefaultConfig()
	cfg.ProxyPort = envInt("PROXY_PORT", cfg.ProxyPort)
	cfg.MCPPort = envInt("MCP_PORT", cfg.MCPPort)
	cfg.LogLevel = envStr("LOG_LEVEL", cfg.LogLevel)
	cfg.DBHost = envStr("DB_HOST", cfg.DBHost)
	cfg.DBPort = envInt("DB_PORT", cfg.DBPort)
	cfg.DBUser = envStr("DB_USER", cfg.DBUser)
	cfg.DBPassword = envStr("DB_PASSWORD", cfg.DBPassword)
	cfg.Separator = envStr("DB_BRANCH_SEPARATOR", cfg.Separator)
	cfg.TTL = envDur("DB_BRANCH_TTL", cfg.TTL)
	cfg.CleanupEvery = envDur("DB_BRANCH_CLEANUP_INTERVAL", cfg.CleanupEvery)
	cfg.CloneTimeout = envDur("DB_BRANCH_CLONE_TIMEOUT", cfg.CloneTimeout)
	cfg.ConnTimeout = envDur("DB_CONN_TIMEOUT", cfg.ConnTimeout)
	cfg.ReadTimeout = envDur("DB_READ_TIMEOUT", cfg.ReadTimeout)
	cfg.WriteTimeout = envDur("DB_WRITE_TIMEOUT", cfg.WriteTimeout)
	if raw := os.Getenv("DB_BRANCH_SOURCE_GUARD"); raw != "" {
		for _, db := range strings.Split(raw, ",") {
			db = strings.TrimSpace(db)
			if db != "" { cfg.SourceGuard = append(cfg.SourceGuard, db) }
		}
	}
	return cfg
}

// DSN builds a MySQL DSN without a default database, with multiStatements enabled.
func (c Config) DSN() string {
	return fmt.Sprintf(
		"%s:%s@tcp(%s:%d)/?timeout=%s&readTimeout=%s&writeTimeout=%s&multiStatements=true&parseTime=true&loc=UTC",
		c.DBUser, c.DBPassword, c.DBHost, c.DBPort,
		c.ConnTimeout, c.ReadTimeout, c.WriteTimeout,
	)
}

func (c Config) DBAddr() string { return fmt.Sprintf("%s:%d", c.DBHost, c.DBPort) }

func (c Config) SetupLogging() {
	switch strings.ToLower(c.LogLevel) {
	case "debug": logrus.SetLevel(logrus.DebugLevel)
	case "warn", "warning": logrus.SetLevel(logrus.WarnLevel)
	case "error": logrus.SetLevel(logrus.ErrorLevel)
	default: logrus.SetLevel(logrus.InfoLevel)
	}
	logrus.SetFormatter(&logrus.JSONFormatter{TimestampFormat: time.RFC3339})
}

func envStr(key, fallback string) string {
	if v := os.Getenv(key); v != "" { return v }
	return fallback
}
func envInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" { return fallback }
	n, err := strconv.Atoi(v)
	if err != nil { logrus.Warnf("Invalid int %s=%q: %v", key, v, err); return fallback }
	return n
}
func envDur(key string, fallback time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" { return fallback }
	d, err := time.ParseDuration(v)
	if err != nil { logrus.Warnf("Invalid duration %s=%q: %v", key, v, err); return fallback }
	return d
}
