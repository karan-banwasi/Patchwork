package filelock

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestLockContention(t *testing.T) {
	p := filepath.Join(t.TempDir(), "file")
	release, err := Acquire(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := Acquire(ctx, p); err == nil {
		t.Fatal("duplicate lock")
	}
	release()
	release, err = Acquire(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	release()
}
