// Package updatefile stores the time of the last successful update check.
package updatefile

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Due reports whether the period has passed since the time stored at path.
// A missing or malformed file counts as due.
func Due(path string, period time.Duration) bool {
	return NextDue(path, period) == 0
}

// NextDue returns how long remains until period has elapsed since the time
// stored at path, or 0 if an update is already due.
func NextDue(path string, period time.Duration) time.Duration {
	if period <= 0 {
		return 0
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	ts, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return 0
	}
	elapsed := time.Since(time.Unix(ts, 0))
	if elapsed < 0 || elapsed >= period {
		return 0
	}
	return period - elapsed
}

// Touch atomically stores the current time at path.
func Touch(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ts-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_, writeErr := tmp.WriteString(strconv.FormatInt(time.Now().Unix(), 10))
	if err := errors.Join(writeErr, tmp.Chmod(0o644), tmp.Close()); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}
