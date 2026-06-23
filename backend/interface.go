// Package backend defines the database-agnostic operations interface.
package backend

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// ConnectionConfig contains parameters to open a database connection.
type ConnectionConfig struct {
	DSN     string
	Timeout string
}

// JournalEvent represents a recorded lifecycle event.
type JournalEvent struct {
	BranchName string    `json:"branch_name"`
	Event      string    `json:"event"` // clone_start, clone_done, clone_error, drop, cleanup
	Details    string    `json:"details,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// BranchRow mirrors the branches table for persistence.
type BranchRow struct {
	Name       string    `json:"name"`
	BaseDB     string    `json:"base_db"`
	BranchID   string    `json:"branch_id"`
	State      string    `json:"state"`
	TableCount int       `json:"table_count"`
	SizeBytes  int64     `json:"size_bytes"`
	CreatedAt  time.Time `json:"created_at"`
	LastAccess time.Time `json:"last_access"`
	ExpiresAt  *time.Time `json:"expires_at"`
	DroppedAt  *time.Time `json:"dropped_at,omitempty"`
	CloneError string    `json:"clone_error,omitempty"`
}

// DivergenceReport describes how a branch differs from its source.
type DivergenceReport struct {
	BranchName   string           `json:"branch_name"`
	SourceDB     string           `json:"source_db"`
	SchemaMatch  bool             `json:"schema_match"`
	TablesAdded  []string         `json:"tables_added"`
	TablesDropped []string        `json:"tables_dropped"`
	RowDiffs     []RowDiff        `json:"row_diffs"`
	BranchRows   int64            `json:"branch_rows"`
	SourceRows   int64            `json:"source_rows"`
	BranchSize   int64            `json:"branch_size_bytes"`
	SourceSize   int64            `json:"source_size_bytes"`
}

// RowDiff describes row count differences for a single table.
type RowDiff struct {
	Table      string `json:"table"`
	BranchRows int64  `json:"branch_rows"`
	SourceRows int64  `json:"source_rows"`
	Delta      int64  `json:"delta"`
}

// Backend defines operations the proxy needs from the database.
type Backend interface {
	// Admin
	Bootstrap(ctx context.Context) error        // create __db_branch_proxy schema
	Close() error

	// Branch DDL
	DatabaseExists(ctx context.Context, name string) (bool, error)
	CreateDatabase(ctx context.Context, name string) error
	DropDatabase(ctx context.Context, name string) error
	CloneDatabase(ctx context.Context, sourceDB, targetDB string) error

	// Branch persistence (__db_branch_proxy.branches)
	InsertBranch(ctx context.Context, row BranchRow) error
	AtomicInsertBranch(ctx context.Context, row BranchRow) (inserted bool, err error)
	UpdateBranchState(ctx context.Context, name, state, errMsg string) error
	TouchBranch(ctx context.Context, name string) error
	MarkDropped(ctx context.Context, name string) error
	GetBranch(ctx context.Context, name string) (*BranchRow, error)
	ListBranches(ctx context.Context, state string) ([]BranchRow, error)
	ListExpired(ctx context.Context, ttl time.Duration) ([]BranchRow, error)

	// Journal
	LogEvent(ctx context.Context, branchName, event, details string) error
	Journal(ctx context.Context, limit int) ([]JournalEvent, error)
	PurgeDropped(ctx context.Context) (branchesDeleted, journalDeleted int64, err error)

	// Statistics
	TableCount(ctx context.Context, dbName string) (int, error)
	SizeBytes(ctx context.Context, dbName string) (int64, error)
	Divergence(ctx context.Context, source, branch string) (*DivergenceReport, error)

	// GRANT management
	GrantCopyToDB(ctx context.Context, userName, dbName string) error
}

// SystemDatabases that must never be cloned or dropped.
var SystemDatabases = map[string]bool{
	"information_schema":       true,
	"mysql":                    true,
	"performance_schema":       true,
	"sys":                      true,
	"__db_branch_proxy":        true,
}

// IsSystemDatabase reports whether a name is a reserved system database.
func IsSystemDatabase(name string) bool {
	return SystemDatabases[strings.ToLower(name)]
}

// sanitizeIdent removes dangerous characters from identifiers.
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

func quoteDB(name string) string              { return fmt.Sprintf("`%s`", sanitizeIdent(name)) }
func quoteTable(db, table string) string       { return fmt.Sprintf("`%s`.`%s`", sanitizeIdent(db), sanitizeIdent(table)) }
