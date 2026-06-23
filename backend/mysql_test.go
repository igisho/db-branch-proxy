package backend

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

// newTestBackend creates a MySQLBackend wired to a sqlmock connection.
func newTestBackend(t *testing.T) (*MySQLBackend, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherRegexp))
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return &MySQLBackend{db: db}, mock
}

// ---- Bootstrap ----

func TestBootstrap(t *testing.T) {
	mb, mock := newTestBackend(t)
	// 5 DDL statements.
	mock.ExpectExec("CREATE DATABASE IF NOT EXISTS").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("CREATE TABLE IF NOT EXISTS.*branches").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("CREATE TABLE IF NOT EXISTS.*clone_journal").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("CREATE TABLE IF NOT EXISTS.*migrations").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT IGNORE INTO.*migrations").WillReturnResult(sqlmock.NewResult(1, 1))

	if err := mb.Bootstrap(context.Background()); err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestBootstrapError(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectExec("CREATE DATABASE IF NOT EXISTS").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("CREATE TABLE IF NOT EXISTS.*branches").WillReturnError(errors.New("disk full"))

	err := mb.Bootstrap(context.Background())
	if err == nil {
		t.Fatal("expected error")
	}
}

// ---- Database DDL ----

func TestDatabaseExists(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM INFORMATION_SCHEMA.SCHEMATA WHERE SCHEMA_NAME=\\?").
		WithArgs("mydb").WillReturnRows(sqlmock.NewRows([]string{"c"}).AddRow(1))

	ok, err := mb.DatabaseExists(context.Background(), "mydb")
	if err != nil { t.Fatal(err) }
	if !ok { t.Error("expected true") }
}

func TestDatabaseExistsNotFound(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM INFORMATION_SCHEMA.SCHEMATA WHERE SCHEMA_NAME=\\?").
		WithArgs("nope").WillReturnRows(sqlmock.NewRows([]string{"c"}).AddRow(0))

	ok, err := mb.DatabaseExists(context.Background(), "nope")
	if err != nil { t.Fatal(err) }
	if ok { t.Error("expected false") }
}

func TestCreateDatabase(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectExec("CREATE DATABASE `mydb__feat`").WillReturnResult(sqlmock.NewResult(0, 0))

	if err := mb.CreateDatabase(context.Background(), "mydb__feat"); err != nil {
		t.Fatal(err)
	}
}

func TestCreateDatabaseRejectsSystem(t *testing.T) {
	mb, _ := newTestBackend(t)
	err := mb.CreateDatabase(context.Background(), "mysql")
	if err == nil { t.Fatal("expected error") }
}

func TestDropDatabase(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectExec("DROP DATABASE IF EXISTS `mydb__feat`").WillReturnResult(sqlmock.NewResult(0, 0))

	if err := mb.DropDatabase(context.Background(), "mydb__feat"); err != nil {
		t.Fatal(err)
	}
}

func TestDropDatabaseRejectsSystem(t *testing.T) {
	mb, _ := newTestBackend(t)
	err := mb.DropDatabase(context.Background(), "sys")
	if err == nil { t.Fatal("expected error") }
}

// ---- CloneDatabase ----

func TestCloneDatabase(t *testing.T) {
	mb, mock := newTestBackend(t)
	ctx := context.Background()

	// 1. CREATE DATABASE target
	mock.ExpectExec("CREATE DATABASE `mydb__feat`").WillReturnResult(sqlmock.NewResult(0, 0))

	// 2. List source tables
	mock.ExpectQuery("SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES").
		WithArgs("mydb").WillReturnRows(sqlmock.NewRows([]string{"TABLE_NAME"}).AddRow("users").AddRow("posts"))

	// 3. CREATE TABLE LIKE + INSERT for each table
	mock.ExpectExec("CREATE TABLE `mydb__feat`.`users` LIKE `mydb`.`users`").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT INTO `mydb__feat`.`users` SELECT \\* FROM `mydb`.`users`").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("CREATE TABLE `mydb__feat`.`posts` LIKE `mydb`.`posts`").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec("INSERT INTO `mydb__feat`.`posts` SELECT \\* FROM `mydb`.`posts`").WillReturnResult(sqlmock.NewResult(0, 0))

	// 4. Stats queries after clone — regexp match for the SUM and the UPDATE.
	mock.ExpectQuery("SELECT SUM\\(data_length\\+index_length\\)").WithArgs("mydb__feat").
		WillReturnRows(sqlmock.NewRows([]string{"size"}).AddRow(14000000))
	mock.ExpectExec("UPDATE `__db_branch_proxy`.`branches` SET table_count.*size_bytes").
		WithArgs(2, int64(14000000), "mydb__feat").WillReturnResult(sqlmock.NewResult(0, 0))

	if err := mb.CloneDatabase(ctx, "mydb", "mydb__feat"); err != nil {
		t.Fatalf("CloneDatabase: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCloneDatabaseRejectsSystemSource(t *testing.T) {
	mb, _ := newTestBackend(t)
	err := mb.CloneDatabase(context.Background(), "mysql", "mydb__feat")
	if err == nil { t.Fatal("expected error") }
}

func TestCloneDatabaseRejectsSystemTarget(t *testing.T) {
	mb, _ := newTestBackend(t)
	err := mb.CloneDatabase(context.Background(), "mydb", "information_schema")
	if err == nil { t.Fatal("expected error") }
}

func TestCloneDatabaseRejectsSameSourceTarget(t *testing.T) {
	mb, _ := newTestBackend(t)
	err := mb.CloneDatabase(context.Background(), "mydb", "mydb")
	if err == nil { t.Fatal("expected error") }
}

func TestCloneDatabaseCreateFails(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectExec("CREATE DATABASE `mydb__feat`").WillReturnError(errors.New("permission denied"))

	err := mb.CloneDatabase(context.Background(), "mydb", "mydb__feat")
	if err == nil { t.Fatal("expected error") }
}

func TestCloneDatabaseListTablesFails(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectExec("CREATE DATABASE `mydb__feat`").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery("SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES").
		WithArgs("mydb").WillReturnError(errors.New("query error"))

	err := mb.CloneDatabase(context.Background(), "mydb", "mydb__feat")
	if err == nil { t.Fatal("expected error") }
}

// ---- Branch Persistence ----

func TestInsertBranch(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectExec("INSERT INTO `__db_branch_proxy`.`branches`").
		WithArgs("mydb__feat", "mydb", "feat", "creating").WillReturnResult(sqlmock.NewResult(1, 1))

	if err := mb.InsertBranch(context.Background(), BranchRow{
		Name: "mydb__feat", BaseDB: "mydb", BranchID: "feat", State: "creating",
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAtomicInsertBranch(t *testing.T) {
	t.Run("inserts new branch", func(t *testing.T) {
		mb, mock := newTestBackend(t)
		mock.ExpectExec("INSERT IGNORE INTO `__db_branch_proxy`.`branches`").
			WithArgs("a__b", "a", "b", "creating").WillReturnResult(sqlmock.NewResult(1, 1))
		inserted, err := mb.AtomicInsertBranch(context.Background(), BranchRow{
			Name: "a__b", BaseDB: "a", BranchID: "b", State: "creating",
		})
		if err != nil { t.Fatal(err) }
		if !inserted { t.Fatal("expected inserted=true") }
	})
	t.Run("ignores duplicate", func(t *testing.T) {
		mb, mock := newTestBackend(t)
		mock.ExpectExec("INSERT IGNORE INTO `__db_branch_proxy`.`branches`").
			WithArgs("a__b", "a", "b", "creating").WillReturnResult(sqlmock.NewResult(0, 0))
		inserted, err := mb.AtomicInsertBranch(context.Background(), BranchRow{
			Name: "a__b", BaseDB: "a", BranchID: "b", State: "creating",
		})
		if err != nil { t.Fatal(err) }
		if inserted { t.Fatal("expected inserted=false for duplicate") }
	})
}

func TestUpdateBranchState(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectExec("UPDATE `__db_branch_proxy`.`branches` SET state=\\?, clone_error=NULL WHERE name=\\?").
		WithArgs("ready", "mydb__feat").WillReturnResult(sqlmock.NewResult(0, 1))

	if err := mb.UpdateBranchState(context.Background(), "mydb__feat", "ready", ""); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateBranchStateWithError(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectExec("UPDATE `__db_branch_proxy`.`branches` SET state=\\?, clone_error=\\? WHERE name=\\?").
		WithArgs("error", "clone failed", "mydb__feat").WillReturnResult(sqlmock.NewResult(0, 1))

	if err := mb.UpdateBranchState(context.Background(), "mydb__feat", "error", "clone failed"); err != nil {
		t.Fatal(err)
	}
}

func TestTouchBranch(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectExec("UPDATE `__db_branch_proxy`.`branches` SET last_access=NOW\\(\\) WHERE name=\\?").
		WithArgs("mydb__feat").WillReturnResult(sqlmock.NewResult(0, 1))

	if err := mb.TouchBranch(context.Background(), "mydb__feat"); err != nil {
		t.Fatal(err)
	}
}

func TestMarkDropped(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectExec("UPDATE `__db_branch_proxy`.`branches` SET state='dropped', dropped_at=NOW\\(\\) WHERE name=\\?").
		WithArgs("mydb__feat").WillReturnResult(sqlmock.NewResult(0, 1))

	if err := mb.MarkDropped(context.Background(), "mydb__feat"); err != nil {
		t.Fatal(err)
	}
}

// ---- Branch Queries ----

func TestGetBranch(t *testing.T) {
	mb, mock := newTestBackend(t)
	now := time.Now()
	mock.ExpectQuery("SELECT .+ FROM `__db_branch_proxy`.`branches` WHERE name=\\?").
		WithArgs("mydb__feat").
		WillReturnRows(sqlmock.NewRows([]string{
			"name", "base_db", "branch_id", "state", "table_count", "size_bytes",
			"created_at", "last_access", "dropped_at", "clone_error",
		}).AddRow("mydb__feat", "mydb", "feat", "ready", 5, int64(14000000),
			now, now, sql.NullTime{}, sql.NullString{}))

	br, err := mb.GetBranch(context.Background(), "mydb__feat")
	if err != nil { t.Fatal(err) }
	if br == nil { t.Fatal("expected branch") }
	if br.Name != "mydb__feat" { t.Errorf("name = %s", br.Name) }
	if br.State != "ready" { t.Errorf("state = %s", br.State) }
	if br.DroppedAt != nil { t.Error("DroppedAt should be nil") }
}

func TestGetBranchNotFound(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectQuery("SELECT .+ FROM `__db_branch_proxy`.`branches` WHERE name=\\?").
		WithArgs("nope").WillReturnError(sql.ErrNoRows)

	br, err := mb.GetBranch(context.Background(), "nope")
	if err != nil { t.Fatal(err) }
	if br != nil { t.Error("expected nil for missing branch") }
}

func TestGetBranchWithDropAndError(t *testing.T) {
	mb, mock := newTestBackend(t)
	now := time.Now()
	dropped := now.Add(-1 * time.Hour)
	mock.ExpectQuery("SELECT .+ FROM `__db_branch_proxy`.`branches` WHERE name=\\?").
		WithArgs("mydb__feat").
		WillReturnRows(sqlmock.NewRows([]string{
			"name", "base_db", "branch_id", "state", "table_count", "size_bytes",
			"created_at", "last_access", "dropped_at", "clone_error",
		}).AddRow("mydb__feat", "mydb", "feat", "dropped", 3, int64(5000000),
			now, now, dropped, "disk full"))

	br, err := mb.GetBranch(context.Background(), "mydb__feat")
	if err != nil { t.Fatal(err) }
	if br.DroppedAt == nil || !br.DroppedAt.Equal(dropped) { t.Error("DroppedAt mismatch") }
	if br.CloneError != "disk full" { t.Errorf("CloneError = %q", br.CloneError) }
}

func TestListBranches(t *testing.T) {
	mb, mock := newTestBackend(t)
	now := time.Now()
	mock.ExpectQuery("SELECT .+ FROM `__db_branch_proxy`.`branches` ORDER BY created_at DESC").
		WillReturnRows(sqlmock.NewRows([]string{
			"name", "base_db", "branch_id", "state", "table_count", "size_bytes",
			"created_at", "last_access", "dropped_at", "clone_error",
		}).AddRow("mydb__feat-a", "mydb", "feat-a", "ready", 5, int64(10000000), now, now, sql.NullTime{}, "").
			AddRow("mydb__feat-b", "mydb", "feat-b", "dropped", 3, int64(5000000), now, now, now, "failed"))

	list, err := mb.ListBranches(context.Background(), "")
	if err != nil { t.Fatal(err) }
	if len(list) != 2 { t.Errorf("len = %d", len(list)) }
}

func TestListBranchesFiltered(t *testing.T) {
	mb, mock := newTestBackend(t)
	now := time.Now()
	mock.ExpectQuery("SELECT .+ FROM `__db_branch_proxy`.`branches` WHERE state=\\? ORDER BY created_at DESC").
		WithArgs("ready").
		WillReturnRows(sqlmock.NewRows([]string{
			"name", "base_db", "branch_id", "state", "table_count", "size_bytes",
			"created_at", "last_access", "dropped_at", "clone_error",
		}).AddRow("mydb__feat-a", "mydb", "feat-a", "ready", 5, int64(10000000), now, now, sql.NullTime{}, ""))

	list, err := mb.ListBranches(context.Background(), "ready")
	if err != nil { t.Fatal(err) }
	if len(list) != 1 { t.Errorf("len = %d", len(list)) }
}

func TestListExpired(t *testing.T) {
	mb, mock := newTestBackend(t)
	now := time.Now()
	mock.ExpectQuery("SELECT .+ FROM `__db_branch_proxy`.`branches` WHERE state='ready' AND last_access < DATE_SUB\\(NOW\\(\\), INTERVAL \\? SECOND\\)").
		WithArgs(1800). // 30 min in seconds
		WillReturnRows(sqlmock.NewRows([]string{
			"name", "base_db", "branch_id", "state", "table_count", "size_bytes",
			"created_at", "last_access", "dropped_at", "clone_error",
		}).AddRow("mydb__old", "mydb", "old", "ready", 4, int64(8000000), now, now, sql.NullTime{}, ""))

	list, err := mb.ListExpired(context.Background(), 30*time.Minute)
	if err != nil { t.Fatal(err) }
	if len(list) != 1 { t.Errorf("len = %d", len(list)) }
}

// ---- Journal ----

func TestLogEvent(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectExec("INSERT INTO `__db_branch_proxy`.`clone_journal`").
		WithArgs("mydb__feat", "clone_start", "").WillReturnResult(sqlmock.NewResult(1, 1))

	if err := mb.LogEvent(context.Background(), "mydb__feat", "clone_start", ""); err != nil {
		t.Fatal(err)
	}
}

func TestJournal(t *testing.T) {
	mb, mock := newTestBackend(t)
	now := time.Now()
	mock.ExpectQuery("SELECT branch_name,event,COALESCE\\(details,''\\),created_at FROM `__db_branch_proxy`.`clone_journal` ORDER BY id DESC LIMIT \\?").
		WithArgs(50).
		WillReturnRows(sqlmock.NewRows([]string{"branch_name", "event", "details", "created_at"}).
			AddRow("mydb__feat", "clone_start", "", now))

	events, err := mb.Journal(context.Background(), 0) // 0 → defaults to 50
	if err != nil { t.Fatal(err) }
	if len(events) != 1 { t.Errorf("len = %d", len(events)) }
	if events[0].BranchName != "mydb__feat" { t.Errorf("branch = %s", events[0].BranchName) }
}

func TestJournalCustomLimit(t *testing.T) {
	mb, mock := newTestBackend(t)
	now := time.Now()
	mock.ExpectQuery("SELECT branch_name,event,COALESCE\\(details,''\\),created_at FROM `__db_branch_proxy`.`clone_journal` ORDER BY id DESC LIMIT \\?").
		WithArgs(5).
		WillReturnRows(sqlmock.NewRows([]string{"branch_name", "event", "details", "created_at"}).
			AddRow("a", "clone_done", "", now).AddRow("b", "drop", "", now))

	events, err := mb.Journal(context.Background(), 5)
	if err != nil { t.Fatal(err) }
	if len(events) != 2 { t.Errorf("len = %d", len(events)) }
}

func TestPurgeDropped(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectBegin()
	mock.ExpectExec(`DELETE FROM ` + "`__db_branch_proxy`.`clone_journal`" + ` WHERE branch_name IN \(SELECT name FROM \(SELECT name FROM ` + "`__db_branch_proxy`.`branches`" + ` WHERE state='dropped'\) dropped\)`).
		WillReturnResult(sqlmock.NewResult(0, 4))
	mock.ExpectExec("DELETE FROM `__db_branch_proxy`.`branches` WHERE state='dropped'").
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	branchesDeleted, journalDeleted, err := mb.PurgeDropped(context.Background())
	if err != nil { t.Fatal(err) }
	if branchesDeleted != 2 || journalDeleted != 4 {
		t.Fatalf("got branches=%d journal=%d", branchesDeleted, journalDeleted)
	}
	if err := mock.ExpectationsWereMet(); err != nil { t.Fatal(err) }
}

// ---- Statistics ----

func TestTableCount(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM INFORMATION_SCHEMA.TABLES").
		WithArgs("mydb__feat").WillReturnRows(sqlmock.NewRows([]string{"c"}).AddRow(12))

	c, err := mb.TableCount(context.Background(), "mydb__feat")
	if err != nil { t.Fatal(err) }
	if c != 12 { t.Errorf("count = %d", c) }
}

func TestSizeBytes(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectQuery("SELECT SUM\\(data_length\\+index_length\\) FROM INFORMATION_SCHEMA.TABLES").
		WithArgs("mydb__feat").WillReturnRows(sqlmock.NewRows([]string{"size"}).AddRow(int64(25000000)))

	size, err := mb.SizeBytes(context.Background(), "mydb__feat")
	if err != nil { t.Fatal(err) }
	if size != 25000000 { t.Errorf("size = %d", size) }
}

func TestSizeBytesNull(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectQuery("SELECT SUM\\(data_length\\+index_length\\) FROM INFORMATION_SCHEMA.TABLES").
		WithArgs("empty").WillReturnRows(sqlmock.NewRows([]string{"size"}).AddRow(nil))

	size, err := mb.SizeBytes(context.Background(), "empty")
	if err != nil { t.Fatal(err) }
	if size != 0 { t.Errorf("size = %d", size) }
}

// ---- Divergence ----

func TestDivergence(t *testing.T) {
	mb, mock := newTestBackend(t)

	// Source tables.
	mock.ExpectQuery("SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES").
		WithArgs("src").WillReturnRows(sqlmock.NewRows([]string{"TABLE_NAME"}).
		AddRow("users").AddRow("posts"))

	// Branch tables (has extra "drafts", missing "posts").
	mock.ExpectQuery("SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES").
		WithArgs("br").WillReturnRows(sqlmock.NewRows([]string{"TABLE_NAME"}).
		AddRow("users").AddRow("drafts"))

	// Row counts for common tables.
	mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM `br`.`users`").
		WillReturnRows(sqlmock.NewRows([]string{"c"}).AddRow(150))
	mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM `src`.`users`").
		WillReturnRows(sqlmock.NewRows([]string{"c"}).AddRow(100))

	// Sizes.
	mock.ExpectQuery("SELECT SUM\\(data_length\\+index_length\\) FROM INFORMATION_SCHEMA.TABLES").
		WithArgs("br").WillReturnRows(sqlmock.NewRows([]string{"size"}).AddRow(int64(8000000)))
	mock.ExpectQuery("SELECT SUM\\(data_length\\+index_length\\) FROM INFORMATION_SCHEMA.TABLES").
		WithArgs("src").WillReturnRows(sqlmock.NewRows([]string{"size"}).AddRow(int64(12000000)))

	rep, err := mb.Divergence(context.Background(), "src", "br")
	if err != nil { t.Fatal(err) }
	if rep.SchemaMatch { t.Error("SchemaMatch should be false") }
	if len(rep.TablesAdded) != 1 || rep.TablesAdded[0] != "drafts" { t.Errorf("TablesAdded = %v", rep.TablesAdded) }
	if len(rep.TablesDropped) != 1 || rep.TablesDropped[0] != "posts" { t.Errorf("TablesDropped = %v", rep.TablesDropped) }
	if len(rep.RowDiffs) != 1 || rep.RowDiffs[0].Delta != 50 { t.Errorf("RowDiffs = %+v", rep.RowDiffs) }
	if rep.BranchSize != 8000000 { t.Errorf("BranchSize = %d", rep.BranchSize) }
	if rep.SourceSize != 12000000 { t.Errorf("SourceSize = %d", rep.SourceSize) }
}

func TestDivergenceSchemaMatch(t *testing.T) {
	mb, mock := newTestBackend(t)

	mock.ExpectQuery("SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES").
		WithArgs("src").WillReturnRows(sqlmock.NewRows([]string{"TABLE_NAME"}).AddRow("users"))
	mock.ExpectQuery("SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES").
		WithArgs("br").WillReturnRows(sqlmock.NewRows([]string{"TABLE_NAME"}).AddRow("users"))

	mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM `br`.`users`").
		WillReturnRows(sqlmock.NewRows([]string{"c"}).AddRow(42))
	mock.ExpectQuery("SELECT COUNT\\(\\*\\) FROM `src`.`users`").
		WillReturnRows(sqlmock.NewRows([]string{"c"}).AddRow(42))

	mock.ExpectQuery("SELECT SUM").WithArgs("br").WillReturnRows(sqlmock.NewRows([]string{"size"}).AddRow(int64(999)))
	mock.ExpectQuery("SELECT SUM").WithArgs("src").WillReturnRows(sqlmock.NewRows([]string{"size"}).AddRow(int64(999)))

	rep, err := mb.Divergence(context.Background(), "src", "br")
	if err != nil { t.Fatal(err) }
	if !rep.SchemaMatch { t.Error("SchemaMatch should be true") }
}

func TestDivergenceSourceQueryError(t *testing.T) {
	mb, mock := newTestBackend(t)
	mock.ExpectQuery("SELECT TABLE_NAME FROM INFORMATION_SCHEMA.TABLES").
		WithArgs("src").WillReturnError(errors.New("connection lost"))

	_, err := mb.Divergence(context.Background(), "src", "br")
	if err == nil { t.Fatal("expected error") }
}

// ---- System Database Helpers ----

func TestIsSystemDatabase(t *testing.T) {
	for _, db := range []string{"mysql", "information_schema", "performance_schema", "sys", "__db_branch_proxy"} {
		if !IsSystemDatabase(db) { t.Errorf("IsSystemDatabase(%q) = false", db) }
		if !IsSystemDatabase(db) { t.Errorf("IsSystemDatabase(upper %q) = false", db) }
	}
	if IsSystemDatabase("myapp") { t.Error("myapp is not a system database") }
	if IsSystemDatabase("") { t.Error("empty is not system") }
}

func TestSanitizeIdent(t *testing.T) {
	tests := []struct{ input, expected string }{
		{"mydb", "mydb"},
		{"my`db", "mydb"},
		{"my\\db", "mydb"},
		{"my'db", "mydb"},
		{`my"db`, "mydb"},
		{"my\x00db", "mydb"},
	}
	for _, tt := range tests {
		got := sanitizeIdent(tt.input)
		if got != tt.expected { t.Errorf("sanitizeIdent(%q) = %q, want %q", tt.input, got, tt.expected) }
	}
}

func TestQuoteDB(t *testing.T) {
	if got := quoteDB("mydb"); got != "`mydb`" { t.Errorf("quoteDB = %s", got) }
}

func TestQuoteTable(t *testing.T) {
	if got := quoteTable("mydb", "users"); got != "`mydb`.`users`" { t.Errorf("quoteTable = %s", got) }
}

func TestClose(t *testing.T) {
	db, mock, _ := sqlmock.New()
	mock.ExpectClose()
	mb := &MySQLBackend{db: db}
	if err := mb.Close(); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
