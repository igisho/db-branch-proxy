package branch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/backend"
)

// ---- Mock backend ----

type mockBackend struct {
	dbs       map[string]bool
	cloneErr  error
	calls     atomic.Int32
	branches  map[string]backend.BranchRow
	journal   []backend.JournalEvent
}

func newMockBackend() *mockBackend {
	return &mockBackend{
		dbs:      map[string]bool{"myapp": true},
		branches: make(map[string]backend.BranchRow),
	}
}

func (m *mockBackend) Bootstrap(_ context.Context) error { return nil }
func (m *mockBackend) Close() error                      { return nil }

func (m *mockBackend) DatabaseExists(_ context.Context, name string) (bool, error) {
	return m.dbs[name], nil
}
func (m *mockBackend) CreateDatabase(_ context.Context, name string) error {
	m.dbs[name] = true
	return nil
}
func (m *mockBackend) DropDatabase(_ context.Context, name string) error {
	delete(m.dbs, name)
	return nil
}
func (m *mockBackend) CloneDatabase(_ context.Context, src, tgt string) error {
	m.calls.Add(1)
	if m.cloneErr != nil { return m.cloneErr }
	if !m.dbs[src] { return errors.New("source does not exist") }
	m.dbs[tgt] = true
	return nil
}

func (m *mockBackend) InsertBranch(_ context.Context, row backend.BranchRow) error {
	if _, ok := m.branches[row.Name]; ok { return fmt.Errorf("Duplicate entry") }
	row.LastAccess = time.Now()
	row.CreatedAt = time.Now()
	m.branches[row.Name] = row
	return nil
}
func (m *mockBackend) AtomicInsertBranch(_ context.Context, row backend.BranchRow) (bool, error) {
	if _, ok := m.branches[row.Name]; ok { return false, nil }
	row.LastAccess = time.Now()
	row.CreatedAt = time.Now()
	m.branches[row.Name] = row
	return true, nil
}
func (m *mockBackend) GrantCopyToDB(_ context.Context, user, db string) error { return nil }
func (m *mockBackend) UpdateBranchState(_ context.Context, name, state, errMsg string) error {
	if br, ok := m.branches[name]; ok {
		br.State = state
		br.CloneError = errMsg
		m.branches[name] = br
	}
	return nil
}
func (m *mockBackend) TouchBranch(_ context.Context, name string) error {
	if br, ok := m.branches[name]; ok {
		br.LastAccess = time.Now()
		m.branches[name] = br
	}
	return nil
}
func (m *mockBackend) MarkDropped(_ context.Context, name string) error {
	if br, ok := m.branches[name]; ok {
		br.State = "dropped"
		now := time.Now()
		br.DroppedAt = &now
		m.branches[name] = br
	}
	return nil
}
func (m *mockBackend) GetBranch(_ context.Context, name string) (*backend.BranchRow, error) {
	if br, ok := m.branches[name]; ok { return &br, nil }
	return nil, nil
}
func (m *mockBackend) ListBranches(_ context.Context, state string) ([]backend.BranchRow, error) {
	var result []backend.BranchRow
	for _, br := range m.branches {
		if state == "" || br.State == state {
			result = append(result, br)
		}
	}
	return result, nil
}
func (m *mockBackend) ListExpired(_ context.Context, ttl time.Duration) ([]backend.BranchRow, error) {
	var result []backend.BranchRow
	cutoff := time.Now().Add(-ttl)
	for _, br := range m.branches {
		if br.State == "ready" && br.LastAccess.Before(cutoff) {
			result = append(result, br)
		}
	}
	return result, nil
}

func (m *mockBackend) LogEvent(_ context.Context, branchName, event, details string) error {
	m.journal = append(m.journal, backend.JournalEvent{
		BranchName: branchName, Event: event, Details: details, CreatedAt: time.Now(),
	})
	return nil
}
func (m *mockBackend) Journal(_ context.Context, limit int) ([]backend.JournalEvent, error) {
	return m.journal, nil
}
func (m *mockBackend) PurgeDropped(_ context.Context) (int64, int64, error) {
	var deleted int64
	for name, br := range m.branches {
		if br.State == "dropped" {
			delete(m.branches, name)
			deleted++
		}
	}
	return deleted, 0, nil
}

func (m *mockBackend) TableCount(_ context.Context, dbName string) (int, error) { return 5, nil }
func (m *mockBackend) SizeBytes(_ context.Context, dbName string) (int64, error) { return 14000000, nil }
func (m *mockBackend) Divergence(_ context.Context, source, branch string) (*backend.DivergenceReport, error) {
	return &backend.DivergenceReport{
		BranchName: branch, SourceDB: source, SchemaMatch: true,
		BranchRows: 100, SourceRows: 100, BranchSize: 14000000, SourceSize: 14000000,
	}, nil
}

// ---- test helpers ----

type testClock struct {
	t time.Time
}

func (c *testClock) now() time.Time     { return c.t }
func (c *testClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestManager(b backend.Backend) (*Manager, *testClock) {
	clock := &testClock{t: time.Date(2026, 6, 23, 10, 0, 0, 0, time.UTC)}
	mgr := New(b, Options{Now: clock.now})
	return mgr, clock
}

// ---- tests ----

func TestParse(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	tests := []struct{ input, base, branch string }{
		{"myapp", "myapp", ""},
		{"myapp__feature-x", "myapp", "feature-x"},
		{"myapp__", "myapp", ""},
		{"__branch", "", "branch"},
		{"a__b__c", "a", "b__c"},
	}
	for _, tt := range tests {
		base, bid := mgr.Parse(tt.input)
		if base != tt.base || bid != tt.branch {
			t.Errorf("Parse(%q) = (%q, %q), want (%q, %q)", tt.input, base, bid, tt.base, tt.branch)
		}
	}
}

func TestIsBranch(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	if mgr.IsBranch("myapp") { t.Error("plain DB should not be a branch") }
	if !mgr.IsBranch("myapp__feature-x") { t.Error("suffixed DB should be a branch") }
}

func TestFullName(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	if mgr.FullName("myapp", "feat") != "myapp__feat" { t.Error("FullName mismatch") }
	if mgr.FullName("myapp", "") != "myapp" { t.Error("empty branch should return base") }
}

func TestGetOrCreate(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	ctx := context.Background()

	info, err := mgr.GetOrCreate(ctx, "myapp", "feat")
	if err != nil { t.Fatalf("unexpected error: %v", err) }
	if info.State != "ready" { t.Errorf("state = %s", info.State) }
	if info.Name != "myapp__feat" { t.Errorf("name = %s", info.Name) }

	// Second call returns same branch without cloning again.
	info2, err := mgr.GetOrCreate(ctx, "myapp", "feat")
	if err != nil { t.Fatalf("second call: %v", err) }
	if info2.Name != info.Name { t.Error("second call returned different branch") }

	// Verify clone was called exactly once.
	mock := mgr.backend.(*mockBackend)
	if n := mock.calls.Load(); n != 1 { t.Errorf("CloneDatabase called %d times, want 1", n) }

	// Touch updates LastAccess.
	mgr.Touch(ctx, "myapp__feat")
}

func TestGetOrCreateCloneError(t *testing.T) {
	mock := newMockBackend()
	mock.cloneErr = errors.New("disk full")
	mgr, _ := newTestManager(mock)

	_, err := mgr.GetOrCreate(context.Background(), "myapp", "feat")
	if err == nil { t.Fatal("expected error, got nil") }
}

func TestDrop(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	ctx := context.Background()

	_, err := mgr.GetOrCreate(ctx, "myapp", "feat")
	if err != nil { t.Fatal(err) }

	err = mgr.Drop(ctx, "myapp__feat")
	if err != nil { t.Fatal(err) }

	err = mgr.Drop(ctx, "plaindb")
	if err == nil { t.Error("expected error dropping plain name") }
}

func TestList(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	ctx := context.Background()
	mgr.GetOrCreate(ctx, "myapp", "feat-a")
	mgr.GetOrCreate(ctx, "myapp", "feat-b")

	list, err := mgr.List(ctx, "")
	if err != nil { t.Fatal(err) }
	if len(list) != 2 { t.Errorf("list len = %d, want 2", len(list)) }
}

func TestExpiredAndCleanup(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	ctx := context.Background()

	_, err := mgr.GetOrCreate(ctx, "myapp", "feat")
	if err != nil { t.Fatal(err) }

	// Manually set last_access to old time so ListExpired picks it up.
	mock := mgr.backend.(*mockBackend)
	br := mock.branches["myapp__feat"]
	br.State = "ready"
	br.LastAccess = time.Now().Add(-31 * time.Minute)
	mock.branches["myapp__feat"] = br

	n := mgr.Cleanup(ctx)
	if n != 1 { t.Errorf("cleanup count = %d, want 1", n) }
}

func TestValidateName(t *testing.T) {
	tests := []struct {
		name string
		ok   bool
	}{
		{"feature-x", true},
		{"feature_x", true},
		{"Feature123", true},
		{"a", true},
		{"", false},
		{"name with spaces", false},
		{"příliš", false},
	}
	for _, tt := range tests {
		err := ValidateName(tt.name)
		if (err == nil) != tt.ok { t.Errorf("ValidateName(%q) = %v, ok=%v", tt.name, err, tt.ok) }
	}
}

func TestSeparatorConfig(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	mgr.opts.Separator = "---"

	base, bid := mgr.Parse("myapp---feat")
	if base != "myapp" || bid != "feat" { t.Errorf("got (%q, %q)", base, bid) }
	if mgr.FullName("myapp", "feat") != "myapp---feat" { t.Error("FullName with custom separator") }
}

func TestRejectSystemDatabase(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	for _, sys := range []string{"mysql", "information_schema", "sys", "performance_schema"} {
		_, err := mgr.GetOrCreate(context.Background(), sys, "feat")
		if err == nil { t.Errorf("should reject system DB %q", sys) }
		_, err = mgr.GetOrCreate(context.Background(), strings.ToUpper(sys), "feat")
		if err == nil { t.Errorf("should reject uppercase system DB %q", strings.ToUpper(sys)) }
	}
}

func TestRejectDropNonBranch(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	err := mgr.Drop(context.Background(), "myapp")
	if err == nil { t.Fatal("should refuse to drop non-branch database") }
}

func TestSourceGuard(t *testing.T) {
	mock := newMockBackend()
	mock.dbs["allowed"] = true
	mock.dbs["forbidden"] = true
	mgr, _ := newTestManager(mock)
	mgr.opts.SourceGuard = map[string]bool{"allowed": true}

	_, err := mgr.GetOrCreate(context.Background(), "allowed", "feat")
	if err != nil { t.Fatalf("allowed source should work: %v", err) }
	_, err = mgr.GetOrCreate(context.Background(), "forbidden", "feat")
	if err == nil { t.Fatal("should reject DB not in source guard") }
}

func TestJournal(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	mgr.GetOrCreate(context.Background(), "myapp", "feat")

	events, err := mgr.Journal(context.Background(), 10)
	if err != nil { t.Fatal(err) }
	if len(events) < 2 { t.Errorf("expected at least 2 journal events, got %d", len(events)) }
}
