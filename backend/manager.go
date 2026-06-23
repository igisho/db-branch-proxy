// Package backend provides database-agnostic operations: connect, ping, query.
// Currently only MySQL is implemented; PostgreSQL and MariaDB are reserved for future.
package backend

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/go-sql-driver/mysql" // MySQL driver
	"github.com/sirupsen/logrus"
)

// Manager wraps a sql.DB connection pool and exposes CRUD operations
// needed by the branch manager.
type Manager struct {
	db     *sql.DB
	config ConnectionConfig
}

// ConnectionConfig contains the parameters needed to open a database connection.
type ConnectionConfig struct {
	DSN     string
	Timeout time.Duration
}

// NewManager opens a new database connection pool.
func NewManager(cfg ConnectionConfig) (*Manager, error) {
	db, err := sql.Open("mysql", cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("sql.Open: %w", err)
	}

	// Conservative pool settings — this is for admin ops, not app traffic.
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(5 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), cfg.Timeout)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}

	return &Manager{db: db, config: cfg}, nil
}

// Close shuts down the connection pool.
func (m *Manager) Close() error {
	return m.db.Close()
}

// DB returns the underlying *sql.DB for advanced use.
func (m *Manager) DB() *sql.DB {
	return m.db
}

// DatabaseExists returns true if the named database exists on the server.
func (m *Manager) DatabaseExists(ctx context.Context, name string) (bool, error) {
	var count int
	err := m.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM INFORMATION_SCHEMA.SCHEMATA WHERE SCHEMA_NAME = ?",
		name,
	).Scan(&count)
	return count > 0, err
}

// CreateDatabase creates a new database with the given name.
func (m *Manager) CreateDatabase(ctx context.Context, name string) error {
	// Use backtick-quoted identifier to avoid SQL injection via name.
	query := fmt.Sprintf("CREATE DATABASE `%s`", sanitizeIdent(name))
	_, err := m.db.ExecContext(ctx, query)
	if err != nil {
		return fmt.Errorf("CREATE DATABASE %s: %w", name, err)
	}
	logrus.WithField("database", name).Info("Created database")
	return nil
}

// DropDatabase removes a database and all its data. Irreversible.
func (m *Manager) DropDatabase(ctx context.Context, name string) error {
	query := fmt.Sprintf("DROP DATABASE IF EXISTS `%s`", sanitizeIdent(name))
	_, err := m.db.ExecContext(ctx, query)
	if err != nil {
		return fmt.Errorf("DROP DATABASE %s: %w", name, err)
	}
	logrus.WithField("database", name).Info("Dropped database")
	return nil
}

// CloneDatabase copies all tables and data from sourceDB to targetDB.
// It uses mysqldump piped to mysql — the only reliable cross-server method.
func (m *Manager) CloneDatabase(ctx context.Context, sourceDB, targetDB string) error {
	log := logrus.WithFields(logrus.Fields{
		"source": sourceDB,
		"target": targetDB,
	})

	// 1. Create the target database
	if err := m.CreateDatabase(ctx, targetDB); err != nil {
		return fmt.Errorf("clone: create target: %w", err)
	}

	// 2. Dump source → pipe → restore to target via SQL-level operations.
	//    We use the same connection for both because multiStatements=true is set.
	//    Strategy: SELECT from source tables → CREATE/INSERT in target.
	//    This avoids external mysqldump dependency inside the container.

	if err := m.cloneViaSQL(ctx, sourceDB, targetDB); err != nil {
		log.WithError(err).Error("Clone failed, dropping partial target")
		// Best-effort cleanup
		_ = m.DropDatabase(context.Background(), targetDB)
		return fmt.Errorf("clone %s → %s: %w", sourceDB, targetDB, err)
	}

	log.Info("Database cloned successfully")
	return nil
}

// cloneViaSQL copies tables from source to target using pure SQL.
// It lists all tables in source, then runs CREATE TABLE ... LIKE + INSERT ... SELECT for each.
func (m *Manager) cloneViaSQL(ctx context.Context, sourceDB, targetDB string) error {
	srcPrefix := fmt.Sprintf("`%s`.", sanitizeIdent(sourceDB))

	// Get all table names from source
	rows, err := m.db.QueryContext(ctx,
		"SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_TYPE = 'BASE TABLE'",
		sourceDB,
	)
	if err != nil {
		return fmt.Errorf("list tables: %w", err)
	}
	defer rows.Close()

	var tables []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return fmt.Errorf("scan table name: %w", err)
		}
		tables = append(tables, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	if len(tables) == 0 {
		logrus.WithField("source", sourceDB).Warn("Source database has no tables — skipping clone")
		return nil
	}

	logrus.WithFields(logrus.Fields{
		"source":   sourceDB,
		"table_count": len(tables),
	}).Info("Cloning tables")

	for _, table := range tables {
		srcTable := srcPrefix + fmt.Sprintf("`%s`", sanitizeIdent(table))
		tgtName := fmt.Sprintf("`%s`.`%s`", sanitizeIdent(targetDB), sanitizeIdent(table))

		// CREATE TABLE target LIKE source
		createSQL := fmt.Sprintf("CREATE TABLE %s LIKE %s", tgtName, srcTable)
		if _, err := m.db.ExecContext(ctx, createSQL); err != nil {
			return fmt.Errorf("create table %s: %w", table, err)
		}

		// INSERT INTO target SELECT * FROM source
		insertSQL := fmt.Sprintf("INSERT INTO %s SELECT * FROM %s", tgtName, srcTable)
		if _, err := m.db.ExecContext(ctx, insertSQL); err != nil {
			return fmt.Errorf("copy data for %s: %w", table, err)
		}
	}

	return nil
}

// ListDatabases returns all user databases matching a prefix pattern.
func (m *Manager) ListDatabases(ctx context.Context, like string) ([]string, error) {
	rows, err := m.db.QueryContext(ctx,
		"SELECT SCHEMA_NAME FROM INFORMATION_SCHEMA.SCHEMATA WHERE SCHEMA_NAME LIKE ?",
		like,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var dbs []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		dbs = append(dbs, name)
	}
	return dbs, rows.Err()
}

// sanitizeIdent removes backticks from identifiers to prevent injection.
// This is used for database/table names that are quoted with backticks.
func sanitizeIdent(s string) string {
	// Remove any existing backticks and limit length
	result := make([]byte, 0, len(s))
	for i := 0; i < len(s) && i < 64; i++ {
		if s[i] != '`' && s[i] != '\\' && s[i] != '\'' && s[i] != '"' {
			result = append(result, s[i])
		}
	}
	return string(result)
}
