package updatefile

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestDueAndTouch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state", "ts")
	const period = time.Hour

	if !Due(path, period) {
		t.Fatal("missing timestamp should be due")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, tc := range []struct {
		name, contents string
		due            bool
	}{
		{"malformed", "bad timestamp", true},
		{"fresh", strconv.FormatInt(now.Unix(), 10), false},
		{"expired", strconv.FormatInt(now.Add(-2*time.Hour).Unix(), 10), true},
		{"future", strconv.FormatInt(now.Add(24*time.Hour).Unix(), 10), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.contents), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := Due(path, period); got != tc.due {
				t.Fatalf("Due = %v, want %v", got, tc.due)
			}
		})
	}

	touched := filepath.Join(dir, "nested", "touched-ts")
	if err := Touch(touched); err != nil {
		t.Fatalf("Touch failed: %v", err)
	}
	if Due(touched, period) {
		t.Fatal("freshly touched timestamp should not be due")
	}
}
