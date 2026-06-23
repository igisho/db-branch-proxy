package branch

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/backend"
	"github.com/sirupsen/logrus"
)

// State is a branch lifecycle state.
type State string

const (
	StateCreating State = "creating"
	StateReady    State = "ready"
	StateError    State = "error"
	StateDropped  State = "dropped"
)

// Info mirrors backend.BranchRow for public consumption.
type Info = backend.BranchRow

// Options controls branch Manager behavior.
type Options struct {
	Separator    string
	TTL          time.Duration
	CloneTimeout time.Duration
	DropTimeout  time.Duration
	WaitPoll     time.Duration
	Now          func() time.Time
	SourceGuard  map[string]bool
}

// Manager orchestrates branch lifecycle with DB persistence.
type Manager struct {
	opts    Options
	backend backend.Backend
}

// New creates a branch Manager.
func New(b backend.Backend, opts Options) *Manager {
	if opts.Separator == "" { opts.Separator = "__" }
	if opts.TTL == 0 { opts.TTL = 30 * time.Minute }
	if opts.CloneTimeout == 0 { opts.CloneTimeout = 5 * time.Minute }
	if opts.DropTimeout == 0 { opts.DropTimeout = 30 * time.Second }
	if opts.WaitPoll == 0 { opts.WaitPoll = 200 * time.Millisecond }
	if opts.Now == nil { opts.Now = time.Now }
	return &Manager{opts: opts, backend: b}
}

// Parse splits a database name into (base, branchID).
func (m *Manager) Parse(dbName string) (base, branchID string) {
	idx := strings.Index(dbName, m.opts.Separator)
	if idx < 0 { return dbName, "" }
	return dbName[:idx], dbName[idx+len(m.opts.Separator):]
}

// IsBranch reports whether the name contains a branch suffix.
func (m *Manager) IsBranch(dbName string) bool {
	_, bid := m.Parse(dbName)
	return bid != ""
}

// FullName returns the canonical branch database name.
func (m *Manager) FullName(base, branchID string) string {
	if branchID == "" { return base }
	return base + m.opts.Separator + branchID
}

// GetOrCreate ensures the branch exists, cloning from base on first access.
func (m *Manager) GetOrCreate(ctx context.Context, base, branchID string) (*Info, error) {
	if err := m.validateBase(base); err != nil { return nil, err }

	fullName := m.FullName(base, branchID)

	// Check DB for existing.
	existing, err := m.backend.GetBranch(ctx, fullName)
	if err != nil { return nil, err }

	if existing != nil {
		switch State(existing.State) {
		case StateReady:
			m.backend.TouchBranch(ctx, fullName)
			return existing, nil
		case StateCreating:
			return m.waitForCreation(ctx, fullName)
		case StateError:
			// Fall through to retry.
		case StateDropped:
			return nil, fmt.Errorf("branch %s was already dropped", fullName)
		}
	}

	return m.clone(ctx, base, branchID, fullName)
}

func (m *Manager) validateBase(base string) error {
	if backend.IsSystemDatabase(base) {
		return fmt.Errorf("refusing to clone system database %q", base)
	}
	if len(m.opts.SourceGuard) > 0 && !m.opts.SourceGuard[base] {
		return fmt.Errorf("base database %q is not in the allowed source list", base)
	}
	return nil
}

func (m *Manager) waitForCreation(ctx context.Context, fullName string) (*Info, error) {
	ticker := time.NewTicker(m.opts.WaitPoll)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done(): return nil, ctx.Err()
		case <-ticker.C:
			existing, err := m.backend.GetBranch(ctx, fullName)
			if err != nil { return nil, err }
			if existing == nil { return nil, fmt.Errorf("branch %s disappeared", fullName) }
			switch State(existing.State) {
			case StateReady, StateDropped:
				return existing, nil
			case StateError:
				return nil, fmt.Errorf("clone failed: %s", existing.CloneError)
			}
		}
	}
}

func (m *Manager) clone(ctx context.Context, base, branchID, fullName string) (*Info, error) {
	// Atomic insert: only one goroutine wins the race to create this branch.
	inserted, err := m.backend.AtomicInsertBranch(ctx, backend.BranchRow{
		Name: fullName, BaseDB: base, BranchID: branchID, State: string(StateCreating),
	})
	if err != nil {
		return nil, err
	}
	if !inserted {
		// Race lost — another goroutine created this branch first.
		return m.waitForCreation(ctx, fullName)
	}

	m.backend.LogEvent(ctx, fullName, "clone_start", "")

	cloneCtx, cancel := context.WithTimeout(context.Background(), m.opts.CloneTimeout)
	defer cancel()

	if err := m.backend.CloneDatabase(cloneCtx, base, fullName); err != nil {
		m.backend.UpdateBranchState(ctx, fullName, string(StateError), err.Error())
		m.backend.LogEvent(ctx, fullName, "clone_error", err.Error())
		return nil, fmt.Errorf("clone %s: %w", fullName, err)
	}

	m.backend.UpdateBranchState(ctx, fullName, string(StateReady), "")
	m.backend.LogEvent(ctx, fullName, "clone_done", "")

	logrus.WithField("branch", fullName).Info("Branch ready")
	return m.backend.GetBranch(ctx, fullName)
}

// Touch updates last_access for a branch.
func (m *Manager) Touch(ctx context.Context, name string) {
	m.backend.TouchBranch(ctx, name)
}

// GrantUserToDB copies the original base database grants to the clone database.
func (m *Manager) GrantUserToDB(ctx context.Context, userName, branchDB string) error {
	if err := m.backend.GrantCopyToDB(ctx, userName, branchDB); err != nil {
		return fmt.Errorf("grant %s to %s: %w", userName, branchDB, err)
	}
	return nil
}

// List returns all branches matching an optional state filter.
func (m *Manager) List(ctx context.Context, state string) ([]Info, error) {
	return m.backend.ListBranches(ctx, state)
}

// Drop removes a branch database and records it as dropped.
func (m *Manager) Drop(ctx context.Context, name string) error {
	if !m.IsBranch(name) {
		return fmt.Errorf("refusing to drop non-branch database %q (missing separator)", name)
	}
	if backend.IsSystemDatabase(name) {
		return fmt.Errorf("refusing to drop system database %q", name)
	}

	dropCtx, cancel := context.WithTimeout(context.Background(), m.opts.DropTimeout)
	defer cancel()

	if err := m.backend.DropDatabase(dropCtx, name); err != nil {
		return err
	}

	m.backend.MarkDropped(ctx, name)
	m.backend.LogEvent(ctx, name, "drop", "")
	return nil
}

// Cleanup drops all expired ready branches.
func (m *Manager) Cleanup(ctx context.Context) int {
	expired, err := m.backend.ListExpired(ctx, m.opts.TTL)
	if err != nil {
		logrus.WithError(err).Error("ListExpired failed")
		return 0
	}
	for _, br := range expired {
		if err := m.Drop(ctx, br.Name); err != nil {
			logrus.WithError(err).WithField("branch", br.Name).Error("Cleanup drop failed")
			continue
		}
		m.backend.LogEvent(ctx, br.Name, "cleanup",
			fmt.Sprintf("Expired after %s TTL, last access %s", m.opts.TTL, br.LastAccess.Format(time.RFC3339)))
	}
	return len(expired)
}

// Divergence compares a branch against its source.
func (m *Manager) Divergence(ctx context.Context, name string) (*backend.DivergenceReport, error) {
	br, err := m.backend.GetBranch(ctx, name)
	if err != nil { return nil, err }
	if br == nil { return nil, fmt.Errorf("branch not found: %s", name) }
	return m.backend.Divergence(ctx, br.BaseDB, name)
}

// Journal returns recent lifecycle events.
func (m *Manager) Journal(ctx context.Context, limit int) ([]backend.JournalEvent, error) {
	return m.backend.Journal(ctx, limit)
}

func (m *Manager) PurgeDropped(ctx context.Context) (int64, int64, error) {
	return m.backend.PurgeDropped(ctx)
}

func (m *Manager) CleanupLoop(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	logrus.WithField("interval", interval).Info("Cleanup loop started")
	for {
		select {
		case <-ctx.Done():
			logrus.Info("Cleanup loop stopped")
			return
		case <-ticker.C:
			m.Cleanup(ctx)
		}
	}
}

// ValidateName checks a branch ID for safety.
func ValidateName(s string) error {
	if s == "" {
		return fmt.Errorf("name must not be empty")
	}
	if len(s) > 63 {
		return fmt.Errorf("name too long: %d > 63", len(s))
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return fmt.Errorf("invalid character %q in name %q", r, s)
	}
	return nil
}
