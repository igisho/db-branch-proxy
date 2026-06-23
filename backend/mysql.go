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

// MySQLBackend implements Backend against a real MySQL server.
type MySQLBackend struct {
	db *sql.DB
}

// NewMySQL opens a connection pool, pings, and returns a ready backend.
func NewMySQL(cfg ConnectionConfig) (*MySQLBackend, error) {
	timeout, err := time.ParseDuration(cfg.Timeout)
	if err != nil {
		timeout = 10 * time.Second
	}

	db, err := sql.Open("mysql", cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("sql.Open: %w", err)
	}
	db.SetMaxOpenConns(6)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(5 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping: %w", err)
	}
	return &MySQLBackend{db: db}, nil
}

func (m *MySQLBackend) Close() error { return m.db.Close() }

// ---- Schema bootstrap ----

func (m *MySQLBackend) Bootstrap(ctx context.Context) error {
	ddl := []string{
		`CREATE DATABASE IF NOT EXISTS ` + "`__db_branch_proxy`",
		`CREATE TABLE IF NOT EXISTS ` + "`__db_branch_proxy`.`branches`" + ` (
			id INT AUTO_INCREMENT PRIMARY KEY,
			name VARCHAR(128) NOT NULL UNIQUE,
			base_db VARCHAR(64) NOT NULL,
			branch_id VARCHAR(64) NOT NULL,
			state ENUM('creating','ready','error','dropped') NOT NULL DEFAULT 'creating',
			table_count INT NOT NULL DEFAULT 0,
			size_bytes BIGINT NOT NULL DEFAULT 0,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			last_access TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
			dropped_at TIMESTAMP NULL,
			clone_error TEXT NULL,
			INDEX idx_state (state),
			INDEX idx_expired (state, last_access)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS ` + "`__db_branch_proxy`.`clone_journal`" + ` (
			id INT AUTO_INCREMENT PRIMARY KEY,
			branch_name VARCHAR(128) NOT NULL,
			event VARCHAR(32) NOT NULL,
			details TEXT NULL,
			created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
			INDEX idx_branch (branch_name),
			INDEX idx_created (created_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`CREATE TABLE IF NOT EXISTS ` + "`__db_branch_proxy`.`migrations`" + ` (
			version INT PRIMARY KEY,
			applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
		`INSERT IGNORE INTO ` + "`__db_branch_proxy`.`migrations`" + ` (version) VALUES (1)`,
	}
	for _, q := range ddl {
		if _, err := m.db.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("bootstrap: %w", err)
		}
	}
	logrus.Info("Schema bootstrap complete (version 1)")
	return nil
}

// ---- Database DDL ----

func (m *MySQLBackend) DatabaseExists(ctx context.Context, name string) (bool, error) {
	var c int
	err := m.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM INFORMATION_SCHEMA.SCHEMATA WHERE SCHEMA_NAME=?", name).Scan(&c)
	return c > 0, err
}

func (m *MySQLBackend) CreateDatabase(ctx context.Context, name string) error {
	if IsSystemDatabase(name) { return fmt.Errorf("SAFETY: %q is a system database", name) }
	_, err := m.db.ExecContext(ctx, fmt.Sprintf("CREATE DATABASE %s", quoteDB(name)))
	return err
}

func (m *MySQLBackend) DropDatabase(ctx context.Context, name string) error {
	if IsSystemDatabase(name) { return fmt.Errorf("SAFETY: %q is a system database", name) }
	_, err := m.db.ExecContext(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS %s", quoteDB(name)))
	return err
}

func (m *MySQLBackend) CloneDatabase(ctx context.Context, src, tgt string) error {
	if IsSystemDatabase(src) { return fmt.Errorf("SAFETY: source %q is system", src) }
	if IsSystemDatabase(tgt) { return fmt.Errorf("SAFETY: target %q is system", tgt) }
	if strings.EqualFold(src, tgt) { return fmt.Errorf("SAFETY: src==tgt %q", src) }

	if err := m.CreateDatabase(ctx, tgt); err != nil {
		return fmt.Errorf("clone create target: %w", err)
	}

	rows, err := m.db.QueryContext(ctx,
		"SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA=? AND TABLE_TYPE='BASE TABLE'", src)
	if err != nil {
		return fmt.Errorf("clone list tables: %w", err)
	}
	defer rows.Close()

	var tables []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil { return err }
		tables = append(tables, t)
	}
	if err := rows.Err(); err != nil { return err }

	for _, table := range tables {
		srcName := quoteTable(src, table)
		tgtName := quoteTable(tgt, table)
		if _, err := m.db.ExecContext(ctx, fmt.Sprintf("CREATE TABLE %s LIKE %s", tgtName, srcName)); err != nil {
			m.DropDatabase(context.Background(), tgt)
			return fmt.Errorf("clone table %s: %w", table, err)
		}
		if _, err := m.db.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s SELECT * FROM %s", tgtName, srcName)); err != nil {
			m.DropDatabase(context.Background(), tgt)
			return fmt.Errorf("clone copy %s: %w", table, err)
		}
	}

	// Update stats after clone.
	tableCount := len(tables)
	size, _ := m.SizeBytes(ctx, tgt)
	m.db.ExecContext(ctx, "UPDATE `__db_branch_proxy`.`branches` SET table_count=?, size_bytes=? WHERE name=?",
		tableCount, size, tgt)

	return nil
}

// ---- Branch persistence ----

func (m *MySQLBackend) InsertBranch(ctx context.Context, row BranchRow) error {
	_, err := m.db.ExecContext(ctx,
		"INSERT INTO `__db_branch_proxy`.`branches` (name,base_db,branch_id,state) VALUES (?,?,?,?)",
		row.Name, row.BaseDB, row.BranchID, row.State)
	return err
}

// AtomicInsertBranch uses INSERT IGNORE to handle concurrent branch creation.
// Returns true if a new row was inserted, false if a row with this name already existed.
func (m *MySQLBackend) AtomicInsertBranch(ctx context.Context, row BranchRow) (bool, error) {
	res, err := m.db.ExecContext(ctx,
		"INSERT IGNORE INTO `__db_branch_proxy`.`branches` (name,base_db,branch_id,state) VALUES (?,?,?,?)",
		row.Name, row.BaseDB, row.BranchID, row.State)
	if err != nil { return false, err }
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (m *MySQLBackend) UpdateBranchState(ctx context.Context, name, state, errMsg string) error {
	if errMsg != "" {
		_, err := m.db.ExecContext(ctx,
			"UPDATE `__db_branch_proxy`.`branches` SET state=?, clone_error=? WHERE name=?", state, errMsg, name)
		return err
	}
	_, err := m.db.ExecContext(ctx,
		"UPDATE `__db_branch_proxy`.`branches` SET state=?, clone_error=NULL WHERE name=?", state, name)
	return err
}

func (m *MySQLBackend) TouchBranch(ctx context.Context, name string) error {
	_, err := m.db.ExecContext(ctx,
		"UPDATE `__db_branch_proxy`.`branches` SET last_access=NOW() WHERE name=?", name)
	return err
}

func (m *MySQLBackend) MarkDropped(ctx context.Context, name string) error {
	_, err := m.db.ExecContext(ctx,
		"UPDATE `__db_branch_proxy`.`branches` SET state='dropped', dropped_at=NOW() WHERE name=?", name)
	return err
}

func (m *MySQLBackend) GetBranch(ctx context.Context, name string) (*BranchRow, error) {
	r := &BranchRow{}
	var droppedAt sql.NullTime
	var cloneErr sql.NullString
	err := m.db.QueryRowContext(ctx,
		`SELECT name,base_db,branch_id,state,table_count,size_bytes,created_at,last_access,dropped_at,clone_error
		 FROM `+"`__db_branch_proxy`.`branches`"+` WHERE name=?`, name,
	).Scan(&r.Name, &r.BaseDB, &r.BranchID, &r.State, &r.TableCount, &r.SizeBytes,
		&r.CreatedAt, &r.LastAccess, &droppedAt, &cloneErr)
	if err == sql.ErrNoRows { return nil, nil }
	if err != nil { return nil, err }
	if droppedAt.Valid { r.DroppedAt = &droppedAt.Time }
	if cloneErr.Valid { r.CloneError = cloneErr.String }
	return r, nil
}

func (m *MySQLBackend) ListBranches(ctx context.Context, state string) ([]BranchRow, error) {
	query := "SELECT name,base_db,branch_id,state,table_count,size_bytes,created_at,last_access,dropped_at,COALESCE(clone_error,'') FROM `__db_branch_proxy`.`branches`"
	args := []interface{}{}
	if state != "" {
		query += " WHERE state=?"
		args = append(args, state)
	}
	query += " ORDER BY created_at DESC"

	rows, err := m.db.QueryContext(ctx, query, args...)
	if err != nil { return nil, err }
	defer rows.Close()

	var result []BranchRow
	for rows.Next() {
		var r BranchRow
		var droppedAt sql.NullTime
		if err := rows.Scan(&r.Name, &r.BaseDB, &r.BranchID, &r.State, &r.TableCount, &r.SizeBytes,
			&r.CreatedAt, &r.LastAccess, &droppedAt, &r.CloneError); err != nil {
			return nil, err
		}
		if droppedAt.Valid { r.DroppedAt = &droppedAt.Time }
		result = append(result, r)
	}
	return result, rows.Err()
}

func (m *MySQLBackend) ListExpired(ctx context.Context, ttl time.Duration) ([]BranchRow, error) {
	rows, err := m.db.QueryContext(ctx,
		"SELECT name,base_db,branch_id,state,table_count,size_bytes,created_at,last_access,dropped_at,COALESCE(clone_error,'') FROM `__db_branch_proxy`.`branches` WHERE state='ready' AND last_access < DATE_SUB(NOW(), INTERVAL ? SECOND)",
		int(ttl.Seconds()))
	if err != nil { return nil, err }
	defer rows.Close()

	var result []BranchRow
	for rows.Next() {
		var r BranchRow
		var droppedAt sql.NullTime
		if err := rows.Scan(&r.Name, &r.BaseDB, &r.BranchID, &r.State, &r.TableCount, &r.SizeBytes,
			&r.CreatedAt, &r.LastAccess, &droppedAt, &r.CloneError); err != nil {
			return nil, err
		}
		if droppedAt.Valid { r.DroppedAt = &droppedAt.Time }
		result = append(result, r)
	}
	return result, rows.Err()
}

// ---- Journal ----

func (m *MySQLBackend) LogEvent(ctx context.Context, branchName, event, details string) error {
	_, err := m.db.ExecContext(ctx,
		"INSERT INTO `__db_branch_proxy`.`clone_journal` (branch_name,event,details) VALUES (?,?,?)",
		branchName, event, details)
	return err
}

func (m *MySQLBackend) Journal(ctx context.Context, limit int) ([]JournalEvent, error) {
	if limit <= 0 { limit = 50 }
	rows, err := m.db.QueryContext(ctx,
		"SELECT branch_name,event,COALESCE(details,''),created_at FROM `__db_branch_proxy`.`clone_journal` ORDER BY id DESC LIMIT ?", limit)
	if err != nil { return nil, err }
	defer rows.Close()
	var result []JournalEvent
	for rows.Next() {
		var e JournalEvent
		if err := rows.Scan(&e.BranchName, &e.Event, &e.Details, &e.CreatedAt); err != nil { return nil, err }
		result = append(result, e)
	}
	return result, rows.Err()
}

func (m *MySQLBackend) PurgeDropped(ctx context.Context) (branchesDeleted, journalDeleted int64, err error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		"DELETE FROM `__db_branch_proxy`.`clone_journal` WHERE branch_name IN (SELECT name FROM (SELECT name FROM `__db_branch_proxy`.`branches` WHERE state='dropped') dropped)")
	if err != nil {
		return 0, 0, err
	}
	journalDeleted, _ = res.RowsAffected()

	res, err = tx.ExecContext(ctx, "DELETE FROM `__db_branch_proxy`.`branches` WHERE state='dropped'")
	if err != nil {
		return 0, journalDeleted, err
	}
	branchesDeleted, _ = res.RowsAffected()

	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return branchesDeleted, journalDeleted, nil
}

// ---- Statistics ----

func (m *MySQLBackend) TableCount(ctx context.Context, dbName string) (int, error) {
	var c int
	err := m.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA=? AND TABLE_TYPE='BASE TABLE'", dbName).Scan(&c)
	return c, err
}

func (m *MySQLBackend) SizeBytes(ctx context.Context, dbName string) (int64, error) {
	var size sql.NullInt64
	err := m.db.QueryRowContext(ctx,
		"SELECT SUM(data_length+index_length) FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA=?", dbName).Scan(&size)
	if err != nil { return 0, err }
	return size.Int64, nil
}

func (m *MySQLBackend) Divergence(ctx context.Context, source, branch string) (*DivergenceReport, error) {
	rep := &DivergenceReport{BranchName: branch, SourceDB: source, SchemaMatch: true}

	// Get table lists.
	srcTables := make(map[string]bool)
	brTables := make(map[string]bool)

	rows, err := m.db.QueryContext(ctx,
		"SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA=? AND TABLE_TYPE='BASE TABLE'", source)
	if err != nil { return nil, err }
	defer rows.Close()
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil { return nil, err }
		srcTables[t] = true
	}
	if err := rows.Err(); err != nil { return nil, err }

	rows, err = m.db.QueryContext(ctx,
		"SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA=? AND TABLE_TYPE='BASE TABLE'", branch)
	if err != nil { return nil, err }
	defer rows.Close()
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil { return nil, err }
		brTables[t] = true
	}
	if err := rows.Err(); err != nil { return nil, err }

	// Tables added/dropped in branch.
	for t := range brTables {
		if !srcTables[t] { rep.TablesAdded = append(rep.TablesAdded, t) }
	}
	for t := range srcTables {
		if !brTables[t] { rep.TablesDropped = append(rep.TablesDropped, t) }
	}
	if len(rep.TablesAdded) > 0 || len(rep.TablesDropped) > 0 {
		rep.SchemaMatch = false
	}

	// Row count diffs for common tables (best-effort; errors logged, not fatal).
	var totalBr, totalSrc int64
	for t := range srcTables {
		if !brTables[t] { continue }
		var brCount, srcCount int64
		if err := m.db.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s", quoteTable(branch, t))).Scan(&brCount); err != nil {
			logrus.WithError(err).WithField("table", t).Warn("Divergence: branch row count failed")
			continue
		}
		if err := m.db.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s", quoteTable(source, t))).Scan(&srcCount); err != nil {
			logrus.WithError(err).WithField("table", t).Warn("Divergence: source row count failed")
			continue
		}
		totalBr += brCount
		totalSrc += srcCount
		if brCount != srcCount {
			rep.RowDiffs = append(rep.RowDiffs, RowDiff{Table: t, BranchRows: brCount, SourceRows: srcCount, Delta: brCount - srcCount})
		}
	}
	rep.BranchRows = totalBr
	rep.SourceRows = totalSrc
	rep.BranchSize, _ = m.SizeBytes(ctx, branch)
	rep.SourceSize, _ = m.SizeBytes(ctx, source)

	return rep, nil
}

// GrantCopyToDB copies the user's authentication to '%' wildcard host
// (if not already present) and grants ALL on the clone database.
// MySQL identifies users as user@host; proxy connections appear from
// the proxy container IP (172.17.x.x), not the client's IP.
// We copy the password hash from an existing host entry so auth succeeds.
func (m *MySQLBackend) GrantCopyToDB(ctx context.Context, userName, dbName string) error {
	user, _ := splitUserHost(userName)

	// Find user's auth details from any existing host.
	rows, err := m.db.QueryContext(ctx,
		"SELECT authentication_string, plugin FROM mysql.user WHERE user=? AND host<>'%' LIMIT 1", user)
	if err != nil {
		return fmt.Errorf("query user %s: %w", user, err)
	}
	defer rows.Close()

	var auth, plugin string
	if rows.Next() {
		if err := rows.Scan(&auth, &plugin); err != nil {
			return fmt.Errorf("scan auth for %s: %w", user, err)
		}
	}

	// Create or update wildcard user with same password hash.
	if auth != "" {
		// MySQL 8.0: CREATE USER IF NOT EXISTS + IDENTIFIED WITH plugin BY auth
		// MySQL 5.7: SET PASSWORD FOR user@host = PASSWORD('hash')
		// Try MySQL 8.0 syntax first, fall back to 5.7.
		createSQL := fmt.Sprintf(
			"CREATE USER IF NOT EXISTS %s@'%%' IDENTIFIED WITH %s AS %s",
			q(user), q(plugin), q(auth))
		m.db.ExecContext(ctx, createSQL) // best-effort — 5.7 doesn't support IF NOT EXISTS
	} else {
		// No existing user entry — try bare GRANT (works on MySQL 8.0.16+)
	}

	// Grant all privileges on the clone database.
	grantSQL := fmt.Sprintf("GRANT ALL PRIVILEGES ON %s.* TO %s@'%%'", quoteDB(dbName), q(user))
	if _, err := m.db.ExecContext(ctx, grantSQL); err != nil {
		return fmt.Errorf("grant %s on %s: %w", user, dbName, err)
	}

	if _, err := m.db.ExecContext(ctx, "FLUSH PRIVILEGES"); err != nil {
		return fmt.Errorf("flush after grant %s on %s: %w", user, dbName, err)
	}
	return nil
}

func splitUserHost(identifier string) (user, host string) {
	// Identifier can be "user" or "user@host"
	if idx := strings.LastIndex(identifier, "@"); idx >= 0 {
		return identifier[:idx], identifier[idx+1:]
	}
	return identifier, "%"
}

func q(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
