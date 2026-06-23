// Package branch manages database branch lifecycle: creation, tracking, and TTL-based cleanup.
// A "branch" is a database named {base}{separator}{branch} that is a clone of {base}.
package branch

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/backend"
	"gitlab.showcheeks.sk/lobster.link/db-branch-proxy/config"
	"github.com/sirupsen/logrus"
)

// State tracks the lifecycle state of a single branch.
type State string

const (
	StateCreating State = "creating"
	StateReady    State = "ready"
	StateError    State = "error"
)

// Info holds metadata about an active branch.
type Info struct {
	Name       string    `json:"name"`       // full database name, e.g. align-test__feature-xyz
	BaseDB     string    `json:"base_db"`    // base database, e.g. align-test
	BranchID   string    `json:"branch_id"`  // branch identifier, e.g. feature-xyz
	State      State     `json:"state"`      // lifecycle state
	CreatedAt  time.Time `json:"created_at"` // when the branch was created
	LastAccess time.Time `json:"last_access"` // last time a connection touched this branch
	CloneError string    `json:"clone_error,omitempty"` // error message if StateError
}

// Manager orchestrates branch lifecycle: parse, clone, track, cleanup.
type Manager struct {
	mu       sync.RWMutex
	cfg      config.Config
	backend  *backend.Manager
	branches map[string]*Info // full DB name → info
}

// NewManager creates a branch manager connected to the real database backend.
func NewManager(cfg config.Config, bm *backend.Manager) *Manager {
	return &Manager{
		cfg:      cfg,
		backend:  bm,
		branches: make(map[string]*Info),
	}
}

// ParseDBName splits a database name into (baseDB, branchID).
// If the configured separator (default __) is not found, branchID is empty.
//
// Examples (separator = "__"):
//
//	"align-test"              → ("align-test", "")
//	"align-test__feature-xyz" → ("align-test", "feature-xyz")
func (m *Manager) ParseDBName(dbName string) (baseDB string, branchID string) {
	sep := m.cfg.BranchSeparator
	idx := strings.Index(dbName, sep)
	if idx < 0 {
		return dbName, ""
	}
	return dbName[:idx], dbName[idx+len(sep):]
}

// IsBranch returns true if the database name contains the branch separator.
func (m *Manager) IsBranch(dbName string) bool {
	_, bid := m.ParseDBName(dbName)
	return bid != ""
}

// FullDBName returns the canonical database name for a branch.
func (m *Manager) FullDBName(baseDB, branchID string) string {
	if branchID == "" {
		return baseDB
	}
	return baseDB + m.cfg.BranchSeparator + branchID
}

// GetOrCreateBranch ensures a branch database exists, cloning from the base if needed.
// It is safe for concurrent callers — the first one clones, others wait or get the existing branch.
func (m *Manager) GetOrCreateBranch(ctx context.Context, baseDB, branchID string) (*Info, error) {
	fullName := m.FullDBName(baseDB, branchID)

	// Fast path: check if branch already tracked and ready.
	m.mu.RLock()
	if info, ok := m.branches[fullName]; ok && info.State == StateReady {
		info.LastAccess = time.Now()
		m.mu.RUnlock()
		return info, nil
	}
	m.mu.RUnlock()

	// Slow path: create or wait.
	return m.createBranch(ctx, baseDB, branchID, fullName)
}

// createBranch handles the actual cloning with a lock to prevent duplicate clones.
func (m *Manager) createBranch(ctx context.Context, baseDB, branchID, fullName string) (*Info, error) {
	m.mu.Lock()

	// Double-check after acquiring write lock.
	if info, ok := m.branches[fullName]; ok {
		if info.State == StateReady {
			info.LastAccess = time.Now()
			m.mu.Unlock()
			return info, nil
		}
		if info.State == StateCreating {
			m.mu.Unlock()
			// Another goroutine is already creating this branch — wait for it.
			return m.waitForReady(ctx, fullName)
		}
	}

	// Register as "creating" to block other goroutines.
	now := time.Now()
	info := &Info{
		Name:       fullName,
		BaseDB:     baseDB,
		BranchID:   branchID,
		State:      StateCreating,
		CreatedAt:  now,
		LastAccess: now,
	}
	m.branches[fullName] = info
	m.mu.Unlock()

	// Perform the clone.
	logrus.WithFields(logrus.Fields{
		"base":   baseDB,
		"branch": fullName,
	}).Info("Cloning branch database")

	cloneCtx, cancel := context.WithTimeout(context.Background(), m.cfg.CloneTimeout)
	defer cancel()

	if err := m.backend.CloneDatabase(cloneCtx, baseDB, fullName); err != nil {
		m.mu.Lock()
		info.State = StateError
		info.CloneError = err.Error()
		m.mu.Unlock()
		return nil, fmt.Errorf("clone failed: %w", err)
	}

	m.mu.Lock()
	info.State = StateReady
	m.mu.Unlock()

	logrus.WithField("branch", fullName).Info("Branch ready")
	return info, nil
}

// waitForReady polls until the branch becomes ready or ctx is cancelled.
func (m *Manager) waitForReady(ctx context.Context, fullName string) (*Info, error) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			m.mu.RLock()
			info, ok := m.branches[fullName]
			m.mu.RUnlock()
			if !ok {
				return nil, fmt.Errorf("branch %s disappeared during wait", fullName)
			}
			if info.State == StateReady {
				return info, nil
			}
			if info.State == StateError {
				return nil, fmt.Errorf("branch %s clone failed: %s", fullName, info.CloneError)
			}
		}
	}
}

// Touch updates the last access time for a branch to prevent TTL cleanup.
func (m *Manager) Touch(dbName string) {
	if !m.IsBranch(dbName) {
		return
	}
	m.mu.Lock()
	if info, ok := m.branches[dbName]; ok {
		info.LastAccess = time.Now()
	}
	m.mu.Unlock()
}

// ListBranches returns all tracked branches (any state).
func (m *Manager) ListBranches() []Info {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]Info, 0, len(m.branches))
	for _, info := range m.branches {
		result = append(result, *info)
	}
	return result
}

// DropBranch removes a branch database and its tracking info.
func (m *Manager) DropBranch(ctx context.Context, dbName string) error {
	m.mu.Lock()
	info, exists := m.branches[dbName]
	if !exists {
		m.mu.Unlock()
		return fmt.Errorf("branch %s not found", dbName)
	}
	delete(m.branches, dbName)
	m.mu.Unlock()

	logrus.WithField("branch", dbName).Info("Dropping branch")

	dropCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := m.backend.DropDatabase(dropCtx, dbName); err != nil {
		return fmt.Errorf("drop branch %s: %w", dbName, err)
	}

	_ = info // keep for metrics/logging
	return nil
}

// StartCleanupLoop runs a background goroutine that periodically drops expired branches.
// It returns immediately; the goroutine runs until the context is cancelled.
func (m *Manager) StartCleanupLoop(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(m.cfg.CleanupInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				logrus.Info("Cleanup loop shutting down")
				return
			case <-ticker.C:
				m.cleanupExpired(ctx)
			}
		}
	}()
	logrus.WithFields(logrus.Fields{
		"ttl":        m.cfg.BranchTTL,
		"interval":    m.cfg.CleanupInterval,
	}).Info("Cleanup loop started")
}

// cleanupExpired drops branches that have exceeded their TTL since last access.
func (m *Manager) cleanupExpired(ctx context.Context) {
	m.mu.RLock()
	var expired []string
	now := time.Now()
	for name, info := range m.branches {
		if info.State != StateReady {
			continue
		}
		if now.Sub(info.LastAccess) > m.cfg.BranchTTL {
			expired = append(expired, name)
		}
	}
	m.mu.RUnlock()

	for _, name := range expired {
		logrus.WithFields(logrus.Fields{
			"branch": name,
		}).Info("Cleaning up expired branch")
		if err := m.DropBranch(ctx, name); err != nil {
			logrus.WithError(err).WithField("branch", name).Error("Failed to drop expired branch")
		}
	}

	if len(expired) > 0 {
		logrus.WithField("count", len(expired)).Info("Expired branches cleaned up")
	}
}
