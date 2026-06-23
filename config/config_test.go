package config

import (
	"os"
	"testing"
	"time"
)

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.ProxyPort != 5009 {
		t.Errorf("default proxy port should be 5009, got %d", cfg.ProxyPort)
	}
	if cfg.MCPPort != 9081 {
		t.Errorf("default MCP port should be 9081, got %d", cfg.MCPPort)
	}
	if cfg.Separator != "__" {
		t.Error("default separator should be __")
	}
	if cfg.TTL != 30*time.Minute {
		t.Error("default TTL should be 30m")
	}
}

func TestLoadDefaults(t *testing.T) {
	os.Unsetenv("PROXY_PORT")
	os.Unsetenv("DB_BRANCH_SEPARATOR")
	cfg := Load()
	if cfg.ProxyPort != 5009 {
		t.Errorf("unset should use default, got %d", cfg.ProxyPort)
	}
	if cfg.Separator != "__" {
		t.Errorf("unset should use default, got %s", cfg.Separator)
	}
}

func TestLoadEnvOverride(t *testing.T) {
	os.Setenv("PROXY_PORT", "5009")
	os.Setenv("MCP_PORT", "9081")
	os.Setenv("DB_BRANCH_SEPARATOR", "---")
	os.Setenv("DB_BRANCH_TTL", "10m")
	os.Setenv("LOG_LEVEL", "debug")
	defer func() {
		os.Unsetenv("PROXY_PORT")
		os.Unsetenv("MCP_PORT")
		os.Unsetenv("DB_BRANCH_SEPARATOR")
		os.Unsetenv("DB_BRANCH_TTL")
		os.Unsetenv("LOG_LEVEL")
	}()
	cfg := Load()
	if cfg.ProxyPort != 5009 {
		t.Errorf("env override: got port %d", cfg.ProxyPort)
	}
	if cfg.MCPPort != 9081 {
		t.Errorf("env override: got MCP port %d", cfg.MCPPort)
	}
	if cfg.Separator != "---" {
		t.Errorf("env override: got separator %s", cfg.Separator)
	}
	if cfg.TTL != 10*time.Minute {
		t.Errorf("env override: got TTL %v", cfg.TTL)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("env override: got log level %s", cfg.LogLevel)
	}
}

func TestLoadInvalidInt(t *testing.T) {
	os.Setenv("PROXY_PORT", "notanumber")
	defer os.Unsetenv("PROXY_PORT")
	cfg := Load()
	if cfg.ProxyPort != 5009 {
		t.Error("invalid int should fall back to default")
	}
}

func TestLoadInvalidDur(t *testing.T) {
	os.Setenv("DB_BRANCH_TTL", "forever")
	defer os.Unsetenv("DB_BRANCH_TTL")
	cfg := Load()
	if cfg.TTL != 30*time.Minute {
		t.Error("invalid duration should fall back to default")
	}
}

func TestSourceGuard(t *testing.T) {
	os.Setenv("DB_BRANCH_SOURCE_GUARD", "align-test,staging")
	defer os.Unsetenv("DB_BRANCH_SOURCE_GUARD")
	cfg := Load()
	if len(cfg.SourceGuard) != 2 || cfg.SourceGuard[0] != "align-test" || cfg.SourceGuard[1] != "staging" {
		t.Errorf("SourceGuard = %v", cfg.SourceGuard)
	}
}

func TestDSN(t *testing.T) {
	cfg := DefaultConfig()
	cfg.DBUser = "user"
	cfg.DBPassword = "pass"
	cfg.DBHost = "db.example.com"
	cfg.DBPort = 3306
	dsn := cfg.DSN()
	if dsn == "" { t.Fatal("DSN should not be empty") }
	for _, want := range []string{"user:pass", "db.example.com:3306", "multiStatements=true"} {
		if !contains(dsn, want) {
			t.Errorf("DSN missing %q in %q", want, dsn)
		}
	}
}

func TestDBAddr(t *testing.T) {
	cfg := DefaultConfig()
	cfg.DBHost = "192.168.1.1"
	cfg.DBPort = 3307
	if cfg.DBAddr() != "192.168.1.1:3307" {
		t.Errorf("DBAddr = %s", cfg.DBAddr())
	}
}

func TestSetupLogging(t *testing.T) {
	cfg := DefaultConfig()
	for _, level := range []string{"debug", "info", "warn", "error"} {
		cfg.LogLevel = level
		cfg.SetupLogging() // should not panic
	}
}

func contains(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub { return true }
	}
	return false
}
