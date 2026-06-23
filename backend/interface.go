// Package backend defines the database-agnostic operations interface
// and provides a MySQL implementation.
package backend

import (
	"context"
	"fmt"
	"strings"
)

// Backend defines the set of database operations needed by the proxy.
// Implementations exist for MySQL (manager.go) and a mock for tests (mock.go).
type Backend interface {
	DatabaseExists(ctx context.Context, name string) (bool, error)
	CreateDatabase(ctx context.Context, name string) error
	DropDatabase(ctx context.Context, name string) error
	CloneDatabase(ctx context.Context, sourceDB, targetDB string) error
	Close() error
}

// ConnectionConfig contains the parameters needed to open a database connection.
type ConnectionConfig struct {
	DSN     string
	Timeout string // duration string, e.g. "10s"
}

// SystemDatabases are databases that must never be cloned or dropped.
var SystemDatabases = map[string]bool{
	"information_schema": true,
	"mysql":              true,
	"performance_schema": true,
	"sys":                true,
}

// IsSystemDatabase reports whether a database name is a reserved system database.
func IsSystemDatabase(name string) bool {
	return SystemDatabases[strings.ToLower(name)]
}

// sanitizeIdent removes dangerous characters from database/table identifiers.
func sanitizeIdent(s string) string {
	result := make([]byte, 0, len(s))
	for i := 0; i < len(s) && i < 64; i++ {
		switch s[i] {
		case '`', '\\', '\'', '"', '\x00':
			continue
		default:
			result = append(result, s[i])
		}
	}
	return string(result)
}

// quoteDB quotes a database name for safe use in SQL statements.
func quoteDB(name string) string {
	return fmt.Sprintf("`%s`", sanitizeIdent(name))
}

// quoteTable quotes a fully-qualified table name: `db`.`table`.
func quoteTable(db, table string) string {
	return fmt.Sprintf("`%s`.`%s`", sanitizeIdent(db), sanitizeIdent(table))
}
