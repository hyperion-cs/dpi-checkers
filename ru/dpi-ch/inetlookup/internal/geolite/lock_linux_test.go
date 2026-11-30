package geolite

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"
)

func TestGeoliteVolumeLockWaitsForPublisher(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "android" {
		t.Skip("uses flock")
	}
	root := t.TempDir()
	unlock, err := lockDirectory(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	const contendedLockTimeout = 100 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), contendedLockTimeout)
	second, err := lockDirectory(ctx, root)
	cancel()
	unlock()
	if err == nil {
		second()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second lock error = %v, want deadline exceeded", err)
	}
	ctx, cancel = context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	after, err := lockDirectory(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	after()
}
