// Package config provides environment-based configuration for DB Branch Proxy.
// All settings follow the 12-factor app model — no config files, only env vars.
package config

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
)

// BackendType identifies the database backend engine.
type BackendType string

const (
	BackendMySQL      BackendType = "mysql"
	BackendPostgreSQL BackendType = "postgresql" // reserved for future
	BackendMariaDB    BackendType = "mariadb"    // reserved for future
)

// Config holds the complete proxy configuration, loaded from environment variables.
type Config struct {
	// Proxy settings
	ProxyPort  int `json:"proxy_port"`  // TCP port the proxy listens on (default 3308)
	MCPPort    int `json:"mcp_port"`    // HTTP port for MCP server (default 9080)
	Backend    BackendType `json:"backend"` // database backend type
	LogLevel   string `json:"log_level"`    // logrus log level

	// Real database connection
	DBHost     string `json:"db_host"`     // real MySQL/PostgreSQL host
	DBPort     int    `json:"db_port"`     // real database port (default 3306)
	DBUser     string `json:"db_user"`     // database user for connections and admin ops
	DBPassword string `json:"db_password"` // database password

	// Branching behavior
	BranchSeparator string        `json:"branch_separator"` // string that separates base from branch name (default __)
	BranchTTL       time.Duration `json:"branch_ttl"`       // idle time before branch is auto-dropped (default 30m)
	CleanupInterval time.Duration `json:"cleanup_interval"` // how often the cleanup goroutine runs (default 5m)

	// Timeouts
	ConnectionTimeout time.Duration `json:"connection_timeout"` // timeout for establishing backend connection
	ReadTimeout       time.Duration `json:"read_timeout"`       // timeout for reading from connections
	WriteTimeout      time.Duration `json:"write_timeout"`      // timeout for writing to connections
	CloneTimeout      time.Duration `json:"clone_timeout"`      // max time for database cloning (dump+restore)
	KeepAlivePeriod   time.Duration `json:"keepalive_period"`   // TCP keepalive interval
}

// DefaultConfig returns the configuration with sensible defaults.
func DefaultConfig() Config {
	return Config{
		ProxyPort:         3308,
		MCPPort:           9080,
		Backend:           BackendMySQL,
		LogLevel:          "info",
		DBHost:            "localhost",
		DBPort:            3306,
		DBUser:            "root",
		DBPassword:        "",
		BranchSeparator:   "__",
		BranchTTL:         30 * time.Minute,
		CleanupInterval:   5 * time.Minute,
		ConnectionTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		CloneTimeout:      5 * time.Minute,
		KeepAlivePeriod:   30 * time.Second,
	}
}

// LoadConfig reads all configuration from environment variables, falling back to defaults.
// Environment variable names follow a DB_BRANCH_ prefix convention.
func LoadConfig() Config {
	cfg := DefaultConfig()

	cfg.ProxyPort = envInt("DB_BRANCH_PROXY_PORT", cfg.ProxyPort)
	cfg.MCPPort = envInt("DB_BRANCH_MCP_PORT", cfg.MCPPort)
	cfg.Backend = BackendType(envStr("DB_BRANCH_BACKEND", string(cfg.Backend)))
	cfg.LogLevel = envStr("DB_BRANCH_LOG_LEVEL", cfg.LogLevel)
	cfg.DBHost = envStr("DB_BRANCH_DB_HOST", cfg.DBHost)
	cfg.DBPort = envInt("DB_BRANCH_DB_PORT", cfg.DBPort)
	cfg.DBUser = envStr("DB_BRANCH_DB_USER", cfg.DBUser)
	cfg.DBPassword = envStr("DB_BRANCH_DB_PASSWORD", cfg.DBPassword)
	cfg.BranchSeparator = envStr("DB_BRANCH_SEPARATOR", cfg.BranchSeparator)
	cfg.BranchTTL = envDuration("DB_BRANCH_TTL", cfg.BranchTTL)
	cfg.CleanupInterval = envDuration("DB_BRANCH_CLEANUP_INTERVAL", cfg.CleanupInterval)
	cfg.ConnectionTimeout = envDuration("DB_BRANCH_CONNECTION_TIMEOUT", cfg.ConnectionTimeout)
	cfg.ReadTimeout = envDuration("DB_BRANCH_READ_TIMEOUT", cfg.ReadTimeout)
	cfg.WriteTimeout = envDuration("DB_BRANCH_WRITE_TIMEOUT", cfg.WriteTimeout)
	cfg.CloneTimeout = envDuration("DB_BRANCH_CLONE_TIMEOUT", cfg.CloneTimeout)
	cfg.KeepAlivePeriod = envDuration("DB_BRANCH_KEEPALIVE", cfg.KeepAlivePeriod)

	return cfg
}

// DSN returns the Data Source Name for connecting to the real database without specifying a default database.
func (c Config) DSN() string {
	// Use multiStatements=true for clone operations
	return fmt.Sprintf("%s:%s@tcp(%s:%d)/?timeout=%s&readTimeout=%s&writeTimeout=%s&multiStatements=true&parseTime=true&loc=UTC",
		c.DBUser, c.DBPassword, c.DBHost, c.DBPort,
		c.ConnectionTimeout, c.ReadTimeout, c.WriteTimeout)
}

// DBAddr returns the address string for the real database host:port.
func (c Config) DBAddr() string {
	return fmt.Sprintf("%s:%d", c.DBHost, c.DBPort)
}

// SetupLogging configures logrus with the configured log level and structured JSON output.
func (c Config) SetupLogging() {
	switch strings.ToLower(c.LogLevel) {
	case "debug":
		logrus.SetLevel(logrus.DebugLevel)
	case "info":
		logrus.SetLevel(logrus.InfoLevel)
	case "warn", "warning":
		logrus.SetLevel(logrus.WarnLevel)
	case "error":
		logrus.SetLevel(logrus.ErrorLevel)
	case "fatal":
		logrus.SetLevel(logrus.FatalLevel)
	default:
		logrus.SetLevel(logrus.InfoLevel)
	}

	logrus.SetFormatter(&logrus.JSONFormatter{
		TimestampFormat: time.RFC3339,
	})
}

// --- helpers ---

func envStr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil {
			return n
		}
		logrus.Warnf("Invalid integer for %s=%q, using default: %d", key, v, fallback)
	}
	return fallback
}

func envDuration(key string, fallback time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
		logrus.Warnf("Invalid duration for %s=%q, using default: %v", key, v, fallback)
	}
	return fallback
}
