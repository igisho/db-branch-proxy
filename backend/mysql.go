package backend

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/sirupsen/logrus"
)

// MySQLManager implements Backend using a real MySQL connection.
type MySQLManager struct {
	db *sql.DB
}

// NewMySQL opens a MySQL connection pool and verifies connectivity.
func NewMySQL(cfg ConnectionConfig) (*MySQLManager, error) {
	timeout, err := time.ParseDuration(cfg.Timeout)
	if err != nil {
		timeout = 10 * time.Second
	}

	db, err := sql.Open("mysql", cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("sql.Open: %w", err)
	}

	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(5 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}

	return &MySQLManager{db: db}, nil
}

func (m *MySQLManager) Close() error { return m.db.Close() }

func (m *MySQLManager) DatabaseExists(ctx context.Context, name string) (bool, error) {
	var count int
	err := m.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM INFORMATION_SCHEMA.SCHEMATA WHERE SCHEMA_NAME = ?", name,
	).Scan(&count)
	return count > 0, err
}

func (m *MySQLManager) CreateDatabase(ctx context.Context, name string) error {
	_, err := m.db.ExecContext(ctx, fmt.Sprintf("CREATE DATABASE %s", quoteDB(name)))
	if err != nil {
		return fmt.Errorf("create %s: %w", name, err)
	}
	logrus.WithField("database", name).Info("Created database")
	return nil
}

// DropDatabase removes a database and all its data. Irreversible.
// Hard-rejects system databases as a safety belt.
func (m *MySQLManager) DropDatabase(ctx context.Context, name string) error {
	if IsSystemDatabase(name) {
		return fmt.Errorf("SAFETY: refusing to drop system database %q", name)
	}
	_, err := m.db.ExecContext(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS %s", quoteDB(name)))
	if err != nil {
		return fmt.Errorf("drop %s: %w", name, err)
	}
	logrus.WithField("database", name).Info("Dropped database")
	return nil
}

// CloneDatabase copies all tables and data from sourceDB to targetDB.
// Hard-rejects system databases as clone sources.
func (m *MySQLManager) CloneDatabase(ctx context.Context, sourceDB, targetDB string) error {
	if IsSystemDatabase(sourceDB) {
		return fmt.Errorf("SAFETY: refusing to clone from system database %q", sourceDB)
	}
	if IsSystemDatabase(targetDB) {
		return fmt.Errorf("SAFETY: refusing to clone into system database %q", targetDB)
	}
	if strings.EqualFold(sourceDB, targetDB) {
		return fmt.Errorf("SAFETY: source and target are the same database %q", sourceDB)
	}
	log := logrus.WithFields(logrus.Fields{"source": sourceDB, "target": targetDB})

	if err := m.CreateDatabase(ctx, targetDB); err != nil {
		return fmt.Errorf("clone: %w", err)
	}

	if err := m.cloneTables(ctx, sourceDB, targetDB); err != nil {
		log.WithError(err).Error("Clone failed, dropping partial target")
		m.DropDatabase(context.Background(), targetDB)
		return fmt.Errorf("clone %s → %s: %w", sourceDB, targetDB, err)
	}

	log.Info("Database cloned successfully")
	return nil
}

func (m *MySQLManager) cloneTables(ctx context.Context, src, tgt string) error {
	rows, err := m.db.QueryContext(ctx,
		"SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_TYPE = 'BASE TABLE'", src,
	)
	if err != nil {
		return fmt.Errorf("list tables: %w", err)
	}
	defer rows.Close()

	var tables []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return err
		}
		tables = append(tables, t)
	}
	if err := rows.Err(); err != nil {
		return err
	}

	if len(tables) == 0 {
		logrus.WithField("source", src).Warn("Source database has no tables")
		return nil
	}

	logrus.WithFields(logrus.Fields{"source": src, "tables": len(tables)}).Info("Cloning tables")

	for _, table := range tables {
		srcName := quoteTable(src, table)
		tgtName := quoteTable(tgt, table)

		if _, err := m.db.ExecContext(ctx, fmt.Sprintf("CREATE TABLE %s LIKE %s", tgtName, srcName)); err != nil {
			return fmt.Errorf("table %s: %w", table, err)
		}
		if _, err := m.db.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s SELECT * FROM %s", tgtName, srcName)); err != nil {
			return fmt.Errorf("copy %s: %w", table, err)
		}
	}
	return nil
}
