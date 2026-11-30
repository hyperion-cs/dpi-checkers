package geolite

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

var (
	fileLocksMu sync.Mutex
	fileLocks   = make(map[string]chan struct{})
)

// withFiles serializes local loads and publication per data directory.
// Linux processes sharing a data directory also synchronize on that directory.
func withFiles(ctx context.Context, root string, use func() error) error {
	lock := fileLockFor(root)
	select {
	case lock <- struct{}{}:
		defer func() { <-lock }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if root != "" {
		unlock, err := lockDirectory(ctx, root)
		if err == nil {
			defer unlock()
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return use()
}

func fileLockFor(root string) chan struct{} {
	key := ""
	if root != "" {
		key = filepath.Clean(root)
	}
	fileLocksMu.Lock()
	defer fileLocksMu.Unlock()
	lock := fileLocks[key]
	if lock == nil {
		lock = make(chan struct{}, 1)
		fileLocks[key] = lock
	}
	return lock
}
