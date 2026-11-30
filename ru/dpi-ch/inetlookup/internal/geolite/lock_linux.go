package geolite

import (
	"context"
	"os"
	"syscall"
	"time"
)

// Containers can share a named volume. Serialize refreshes in that volume and
// let the kernel release the lock when a container exits.
func lockDirectory(ctx context.Context, root string) (func(), error) {
	const lockRetryInterval = 50 * time.Millisecond

	file, err := os.Open(root)
	if err != nil {
		return nil, err
	}

	retry := time.NewTicker(lockRetryInterval)
	defer retry.Stop()
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { file.Close() }, nil
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EINTR {
			file.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			file.Close()
			return nil, ctx.Err()
		case <-retry.C:
		}
	}
}
