// Package branch manages database branch lifecycle — creation, tracking, TTL cleanup.
// A branch is a database named {base}{separator}{branch} cloned from the base database.
package branch

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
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
)

// Info holds metadata about a branch.
type Info struct {
	Name       string    `json:"name"`
	BaseDB     string    `json:"base_db"`
	BranchID   string    `json:"branch_id"`
	State      State     `json:"state"`
	CreatedAt  time.Time `json:"created_at"`
	LastAccess time.Time `json:"last_access"`
	CloneError string    `json:"clone_error,omitempty"`
}

// Options controls branch Manager behavior.
type Options struct {
	Separator       string
	TTL             time.Duration
	CloneTimeout    time.Duration
	DropTimeout     time.Duration
	WaitPoll        time.Duration
	Now             func() time.Time // injectable clock for tests

	// SourceGuard is a set of database names that are allowed as clone sources.
	// If empty, all non-system databases are allowed.
	// If set, only databases in this set can be cloned.
	SourceGuard map[string]bool
}

// Manager orchestrates branch lifecycle.
type Manager struct {
	opts    Options
	backend backend.Backend
	mu      sync.Mutex
	entries map[string]*Info
}

// New creates a branch Manager.
func New(b backend.Backend, opts Options) *Manager {
	if opts.Separator == "" {
		opts.Separator = "__"
	}
	if opts.TTL == 0 {
		opts.TTL = 30 * time.Minute
	}
	if opts.CloneTimeout == 0 {
		opts.CloneTimeout = 5 * time.Minute
	}
	if opts.DropTimeout == 0 {
		opts.DropTimeout = 30 * time.Second
	}
	if opts.WaitPoll == 0 {
		opts.WaitPoll = 200 * time.Millisecond
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Manager{
		opts:    opts,
		backend: b,
		entries: make(map[string]*Info),
	}
}

// Parse splits a database name into (base, branchID).
func (m *Manager) Parse(dbName string) (base, branchID string) {
	idx := strings.Index(dbName, m.opts.Separator)
	if idx < 0 {
		return dbName, ""
	}
	return dbName[:idx], dbName[idx+len(m.opts.Separator):]
}

// IsBranch reports whether the database name contains a branch suffix.
func (m *Manager) IsBranch(dbName string) bool {
	_, bid := m.Parse(dbName)
	return bid != ""
}

// FullName returns the canonical branch database name.
func (m *Manager) FullName(base, branchID string) string {
	if branchID == "" {
		return base
	}
	return base + m.opts.Separator + branchID
}

// GetOrCreate ensures the branch exists, cloning from base on first access.
// Rejects system databases (mysql, sys, etc.) and base databases not in
// the configured SourceGuard (if set).
func (m *Manager) GetOrCreate(ctx context.Context, base, branchID string) (*Info, error) {
	if backend.IsSystemDatabase(base) {
		return nil, fmt.Errorf("refusing to clone system database %q", base)
	}
	if len(m.opts.SourceGuard) > 0 && !m.opts.SourceGuard[base] {
		return nil, fmt.Errorf("base database %q is not in the allowed source list", base)
	}
	name := m.FullName(base, branchID)

	// Fast path.
	if info := m.lookup(name); info != nil {
		return info, nil
	}

	return m.createLocked(ctx, base, branchID, name)
}

// lookup returns the branch if ready, or nil otherwise.
func (m *Manager) lookup(fullName string) *Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	info, ok := m.entries[fullName]
	if !ok || info.State != StateReady {
		return nil
	}
	info.LastAccess = m.opts.Now()
	return info
}

// createLocked serializes clone operations and handles concurrent waits.
func (m *Manager) createLocked(ctx context.Context, base, branchID, fullName string) (*Info, error) {
	m.mu.Lock()

	// Recheck under lock.
	if info, ok := m.entries[fullName]; ok {
		switch info.State {
		case StateReady:
			info.LastAccess = m.opts.Now()
			m.mu.Unlock()
			return info, nil
		case StateCreating:
			m.mu.Unlock()
			return m.waitFor(ctx, fullName)
		case StateError:
			// Retry once. Unlock before clone to allow concurrent access.
			// We update the existing entry atomically.
		}
	}

	// Register creation intent.
	now := m.opts.Now()
	info := &Info{
		Name:       fullName,
		BaseDB:     base,
		BranchID:   branchID,
		State:      StateCreating,
		CreatedAt:  now,
		LastAccess: now,
	}
	m.entries[fullName] = info
	m.mu.Unlock()

	logrus.WithFields(logrus.Fields{"base": base, "branch": fullName}).Info("Cloning branch database")

	cloneCtx, cancel := context.WithTimeout(context.Background(), m.opts.CloneTimeout)
	defer cancel()

	if err := m.backend.CloneDatabase(cloneCtx, base, fullName); err != nil {
		m.setError(fullName, err)
		return nil, fmt.Errorf("clone %s: %w", fullName, err)
	}

	m.setState(fullName, StateReady)
	logrus.WithField("branch", fullName).Info("Branch ready")
	return info, nil
}

func (m *Manager) setError(fullName string, err error) {
	m.mu.Lock()
	if info, ok := m.entries[fullName]; ok {
		info.State = StateError
		info.CloneError = err.Error()
	}
	m.mu.Unlock()
}

func (m *Manager) setState(fullName string, s State) {
	m.mu.Lock()
	if info, ok := m.entries[fullName]; ok {
		info.State = s
	}
	m.mu.Unlock()
}

func (m *Manager) waitFor(ctx context.Context, fullName string) (*Info, error) {
	ticker := time.NewTicker(m.opts.WaitPoll)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			m.mu.Lock()
			info, ok := m.entries[fullName]
			m.mu.Unlock()
			if !ok {
				return nil, fmt.Errorf("branch %s disappeared", fullName)
			}
			switch info.State {
			case StateReady:
				info.LastAccess = m.opts.Now()
				return info, nil
			case StateError:
				return nil, fmt.Errorf("clone failed: %s", info.CloneError)
			}
		}
	}
}

// Touch resets the TTL clock for a branch.
func (m *Manager) Touch(dbName string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if info, ok := m.entries[dbName]; ok {
		info.LastAccess = m.opts.Now()
	}
}

// List returns a copy of all tracked branches.
func (m *Manager) List() []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]Info, 0, len(m.entries))
	for _, info := range m.entries {
		result = append(result, *info)
	}
	return result
}

// Drop removes a branch database and its tracking entry.
// Refuses to drop databases that are not branches (no separator suffix).
func (m *Manager) Drop(ctx context.Context, name string) error {
	if !m.IsBranch(name) {
		return fmt.Errorf("refusing to drop non-branch database %q (missing separator)", name)
	}
	if backend.IsSystemDatabase(name) {
		return fmt.Errorf("refusing to drop system database %q", name)
	}
	m.mu.Lock()
	_, ok := m.entries[name]
	if ok {
		delete(m.entries, name)
	}
	m.mu.Unlock()

	if !ok {
		return fmt.Errorf("branch %s not found", name)
	}

	dropCtx, cancel := context.WithTimeout(context.Background(), m.opts.DropTimeout)
	defer cancel()

	return m.backend.DropDatabase(dropCtx, name)
}

// Expired returns names of ready branches that have exceeded their TTL.
func (m *Manager) Expired() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var names []string
	now := m.opts.Now()
	for name, info := range m.entries {
		if info.State == StateReady && now.Sub(info.LastAccess) > m.opts.TTL {
			names = append(names, name)
		}
	}
	return names
}

// Cleanup drops all expired branches.
func (m *Manager) Cleanup(ctx context.Context) int {
	names := m.Expired()
	for _, name := range names {
		if err := m.Drop(ctx, name); err != nil {
			logrus.WithError(err).WithField("branch", name).Error("Drop failed")
		}
	}
	return len(names)
}

// CleanupLoop runs Cleanup periodically until ctx is cancelled.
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
		return fmt.Errorf("invalid character %q in name %q", strconv.QuoteRune(r), s)
	}
	return nil
}
