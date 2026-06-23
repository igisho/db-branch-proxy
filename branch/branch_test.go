package branch

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/backend"
)

type mockBackend struct {
	dbs      map[string]bool // tracks which databases exist
	cloneErr error           // injected error for CloneDatabase
	calls    atomic.Int32    // count of CloneDatabase calls
}

func newMockBackend() *mockBackend {
	return &mockBackend{dbs: map[string]bool{
		"myapp": true,     // base database pre-exists
	}}
}

func (m *mockBackend) DatabaseExists(_ context.Context, name string) (bool, error) {
	return m.dbs[name], nil
}

func (m *mockBackend) CreateDatabase(_ context.Context, name string) error {
	if m.dbs == nil {
		m.dbs = map[string]bool{}
	}
	m.dbs[name] = true
	return nil
}

func (m *mockBackend) DropDatabase(_ context.Context, name string) error {
	delete(m.dbs, name)
	return nil
}

func (m *mockBackend) CloneDatabase(_ context.Context, src, tgt string) error {
	m.calls.Add(1)
	if m.cloneErr != nil {
		return m.cloneErr
	}
	if !m.dbs[src] {
		return errors.New("source database does not exist")
	}
	m.dbs[tgt] = true
	return nil
}

func (m *mockBackend) Close() error { return nil }

type testClock struct {
	t time.Time
}

func (c *testClock) now() time.Time { return c.t }
func (c *testClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestManager(b backend.Backend) (*Manager, *testClock) {
	clock := &testClock{t: time.Date(2026, 6, 23, 10, 0, 0, 0, time.UTC)}
	mgr := New(b, Options{Now: clock.now})
	return mgr, clock
}

func TestParse(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	tests := []struct {
		input  string
		base   string
		branch string
	}{
		{"myapp", "myapp", ""},
		{"myapp__feature-x", "myapp", "feature-x"},
		{"myapp__", "myapp", ""},
		{"__branch", "", "branch"},
		{"a__b__c", "a", "b__c"}, // first separator wins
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
	if mgr.IsBranch("myapp") {
		t.Error("plain DB should not be a branch")
	}
	if !mgr.IsBranch("myapp__feature-x") {
		t.Error("suffixed DB should be a branch")
	}
}

func TestFullName(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	if mgr.FullName("myapp", "feat") != "myapp__feat" {
		t.Errorf("FullName = %q", mgr.FullName("myapp", "feat"))
	}
	if mgr.FullName("myapp", "") != "myapp" {
		t.Errorf("empty branch should return base")
	}
}

func TestGetOrCreate(t *testing.T) {
	mgr, clock := newTestManager(newMockBackend())
	ctx := context.Background()

	// First call creates the branch.
	info, err := mgr.GetOrCreate(ctx, "myapp", "feat")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info.State != StateReady {
		t.Errorf("state = %s, want ready", info.State)
	}
	if info.Name != "myapp__feat" {
		t.Errorf("name = %s", info.Name)
	}

	// Second call returns the same branch without cloning again.
	info2, err := mgr.GetOrCreate(ctx, "myapp", "feat")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if info2 != info {
		t.Error("second call returned different Info pointer")
	}

	// Verify clone was called exactly once.
	mock := mgr.backend.(*mockBackend)
	if n := mock.calls.Load(); n != 1 {
		t.Errorf("CloneDatabase called %d times, want 1", n)
	}

	// Touch updates LastAccess.
	clock.advance(10 * time.Minute)
	mgr.Touch("myapp__feat")
	if info.LastAccess.Equal(clock.now()) == false {
		t.Error("Touch did not update LastAccess")
	}
}

func TestGetOrCreateCloneError(t *testing.T) {
	mock := newMockBackend()
	mock.cloneErr = errors.New("disk full")
	mgr, _ := newTestManager(mock)

	_, err := mgr.GetOrCreate(context.Background(), "myapp", "feat")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if mgr.entries["myapp__feat"].State != StateError {
		t.Error("state should be error after failed clone")
	}
}

func TestGetOrCreateConcurrentWait(t *testing.T) {
	mock := newBlockingMock()
	mgr, _ := newTestManager(mock)

	// Start a clone in a goroutine that blocks.
	resultCh := make(chan *Info, 1)
	go func() {
		info, err := mgr.GetOrCreate(context.Background(), "myapp", "feat")
		if err != nil {
			t.Errorf("goroutine error: %v", err)
		}
		resultCh <- info
	}()

	// Give the goroutine time to acquire the lock and set StateCreating.
	time.Sleep(50 * time.Millisecond)

	// Second caller should wait for the clone to finish.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	info2, err2 := mgr.GetOrCreate(ctx, "myapp", "feat")
	if info2 == nil && err2 != nil {
		// Expected: timed out waiting for clone to finish
		// This tests the waitFor path.
	} else if info2 != nil {
		t.Error("second caller should have either waited (timeout) or gotten result")
	}

	// Release the clone.
	mock.unblock()

	info := <-resultCh
	if info.State != StateReady {
		t.Error("branch should be ready")
	}
}

// blockingMock wraps mockBackend with a clone that blocks until released.
type blockingMock struct {
	mockBackend
	blockCh chan struct{}
}

func newBlockingMock() *blockingMock {
	return &blockingMock{
		mockBackend: mockBackend{dbs: map[string]bool{"myapp": true}},
		blockCh:     make(chan struct{}),
	}
}

func (b *blockingMock) CloneDatabase(ctx context.Context, src, tgt string) error {
	<-b.blockCh // block until released
	return b.mockBackend.CloneDatabase(ctx, src, tgt)
}

func (b *blockingMock) unblock() {
	if b.blockCh != nil {
		select {
		case <-b.blockCh:
		default:
			close(b.blockCh)
		}
	}
}

func TestDrop(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	ctx := context.Background()

	_, err := mgr.GetOrCreate(ctx, "myapp", "feat")
	if err != nil {
		t.Fatal(err)
	}

	err = mgr.Drop(ctx, "myapp__feat")
	if err != nil {
		t.Fatal(err)
	}

	_, ok := mgr.entries["myapp__feat"]
	if ok {
		t.Error("entry should be removed after drop")
	}

	// Dropping again should fail.
	err = mgr.Drop(ctx, "myapp__feat")
	if err == nil {
		t.Error("expected error dropping nonexistent branch")
	}
}

func TestList(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	ctx := context.Background()

	mgr.GetOrCreate(ctx, "myapp", "feat-a")
	mgr.GetOrCreate(ctx, "myapp", "feat-b")

	list := mgr.List()
	if len(list) != 2 {
		t.Errorf("list len = %d, want 2", len(list))
	}
}

func TestExpiredAndCleanup(t *testing.T) {
	mgr, clock := newTestManager(newMockBackend())
	ctx := context.Background()

	mgr.GetOrCreate(ctx, "myapp", "feat")

	// Not expired yet.
	if len(mgr.Expired()) != 0 {
		t.Error("branch should not be expired immediately")
	}

	// Advance past TTL (30min default).
	clock.advance(31 * time.Minute)

	expired := mgr.Expired()
	if len(expired) != 1 || expired[0] != "myapp__feat" {
		t.Errorf("expired = %v, want [myapp__feat]", expired)
	}

	// Cleanup should drop it.
	n := mgr.Cleanup(ctx)
	if n != 1 {
		t.Errorf("cleanup count = %d, want 1", n)
	}

	// Entry should be gone.
	list := mgr.List()
	if len(list) != 0 {
		t.Error("branch should be removed after cleanup")
	}

	// Touch resets TTL.
	mgr.GetOrCreate(ctx, "myapp", "feat2")
	clock.advance(20 * time.Minute)
	mgr.Touch("myapp__feat2")
	clock.advance(15 * time.Minute) // total 35min from creation, but only 15min from touch
	if len(mgr.Expired()) != 0 {
		t.Error("touched branch should not be expired yet")
	}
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
		{"příliš", false}, // non-ASCII
		{string(make([]byte, 70)), false}, // too long
	}
	for _, tt := range tests {
		err := ValidateName(tt.name)
		if (err == nil) != tt.ok {
			t.Errorf("ValidateName(%q) = %v, ok=%v", tt.name, err, tt.ok)
		}
	}
}

func TestSeparatorConfig(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	mgr.opts.Separator = "---"

	base, bid := mgr.Parse("myapp---feat")
	if base != "myapp" || bid != "feat" {
		t.Errorf("custom separator: got (%q, %q)", base, bid)
	}

	if mgr.FullName("myapp", "feat") != "myapp---feat" {
		t.Error("FullName with custom separator failed")
	}
}

func TestTTLConfig(t *testing.T) {
	mgr, clock := newTestManager(newMockBackend())
	mgr.opts.TTL = 5 * time.Minute

	mgr.GetOrCreate(context.Background(), "myapp", "feat")
	clock.advance(6 * time.Minute)
	if len(mgr.Expired()) != 1 {
		t.Error("branch should expire with custom TTL")
	}
}

func TestLookupNotReady(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())
	// Manually set state to creating.
	mgr.mu.Lock()
	mgr.entries["x__y"] = &Info{Name: "x__y", State: StateCreating}
	mgr.mu.Unlock()

	info := mgr.lookup("x__y")
	if info != nil {
		t.Error("lookup should return nil for non-ready branches")
	}
}

func TestRejectSystemDatabase(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())

	for _, sys := range []string{"mysql", "information_schema", "sys", "performance_schema"} {
		_, err := mgr.GetOrCreate(context.Background(), sys, "feat")
		if err == nil {
			t.Errorf("should have rejected system database %q", sys)
		}
		_, err = mgr.GetOrCreate(context.Background(), strings.ToUpper(sys), "feat")
		if err == nil {
			t.Errorf("should have rejected uppercase system database %q", strings.ToUpper(sys))
		}
	}
}

func TestRejectDropNonBranch(t *testing.T) {
	mgr, _ := newTestManager(newMockBackend())

	err := mgr.Drop(context.Background(), "myapp")
	if err == nil {
		t.Fatal("should refuse to drop non-branch database")
	}
}

func TestSourceGuard(t *testing.T) {
	mock := newMockBackend()
	mock.dbs["allowed"] = true
	mock.dbs["forbidden"] = true

	mgr, _ := newTestManager(mock)
	mgr.opts.SourceGuard = map[string]bool{"allowed": true}

	_, err := mgr.GetOrCreate(context.Background(), "allowed", "feat")
	if err != nil {
		t.Fatalf("allowed source should work: %v", err)
	}

	_, err = mgr.GetOrCreate(context.Background(), "forbidden", "feat")
	if err == nil {
		t.Fatal("should reject database not in source guard")
	}
}
