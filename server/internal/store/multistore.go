package store

import (
	"fmt"
	"path/filepath"
	"sync"
)

// MultiStore manages completely isolated per-user Stores under <rootDir>/users/<username>/.
type MultiStore struct {
	rootDir    string
	maxHistory int
	mu         sync.Mutex
	stores     map[string]*Store
}

// NewMulti creates a MultiStore rooted at rootDir with the given per-vault history retention limit.
func NewMulti(rootDir string, maxHistory int) *MultiStore {
	return &MultiStore{
		rootDir:    rootDir,
		maxHistory: maxHistory,
		stores:     make(map[string]*Store),
	}
}

// ForUser returns the isolated Store for a specific user, creating its directories lazily.
func (ms *MultiStore) ForUser(username string) (*Store, error) {
	if err := ValidateVaultID(username); err != nil {
		return nil, fmt.Errorf("invalid username %q: %w", username, err)
	}
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if st, ok := ms.stores[username]; ok {
		return st, nil
	}
	userRoot := filepath.Join(ms.rootDir, "users", username)
	st, err := New(userRoot, ms.maxHistory)
	if err != nil {
		return nil, err
	}
	ms.stores[username] = st
	return st, nil
}
