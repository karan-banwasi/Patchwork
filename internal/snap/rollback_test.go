package snap

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

type mockRollbackRunner struct {
	exe  string
	args []string
	err  error
}

func (m *mockRollbackRunner) Run(_ context.Context, name string, args []string, _ io.Reader, _, _ io.Writer) error {
	m.exe = name
	m.args = append([]string(nil), args...)
	return m.err
}

func TestSnapRollbackPackage(t *testing.T) {
	t.Run("numeric revision passes --revision", func(t *testing.T) {
		mock := &mockRollbackRunner{}
		var errBuf bytes.Buffer
		mgr := &SnapManager{runner: mock, exePath: "/usr/bin/snap", stderr: &errBuf}

		if err := mgr.RollbackPackage(context.Background(), "firefox", "4821"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantSuffix := []string{"revert", "firefox", "--revision", "4821"}
		if len(mock.args) < len(wantSuffix) || !reflect.DeepEqual(mock.args[len(mock.args)-len(wantSuffix):], wantSuffix) {
			t.Errorf("args = %v, want suffix %v", mock.args, wantSuffix)
		}
		if errBuf.Len() != 0 {
			t.Errorf("unexpected stderr note for numeric revision: %s", errBuf.String())
		}
	})

	t.Run("semver version reverts to cached revision with stderr note", func(t *testing.T) {
		mock := &mockRollbackRunner{}
		var errBuf bytes.Buffer
		mgr := &SnapManager{runner: mock, exePath: "/usr/bin/snap", stderr: &errBuf}

		if err := mgr.RollbackPackage(context.Background(), "firefox", "124.0.2"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantSuffix := []string{"revert", "firefox"}
		if len(mock.args) < len(wantSuffix) || !reflect.DeepEqual(mock.args[len(mock.args)-len(wantSuffix):], wantSuffix) {
			t.Errorf("args = %v, want suffix %v", mock.args, wantSuffix)
		}
		if !strings.Contains(errBuf.String(), "does not accept arbitrary version") {
			t.Errorf("expected stderr note explaining snap revert semantics, got: %q", errBuf.String())
		}
	})

	t.Run("validation and errors", func(t *testing.T) {
		mgr := &SnapManager{runner: &mockRollbackRunner{err: errors.New("exit status 1")}, exePath: "/usr/bin/snap"}
		if err := mgr.RollbackPackage(context.Background(), "BadUpper", "12"); err == nil {
			t.Errorf("expected error for invalid snap id")
		}
		if err := mgr.RollbackPackage(context.Background(), "firefox", ""); err == nil {
			t.Errorf("expected error for empty version")
		}
		if err := mgr.RollbackPackage(context.Background(), "firefox", "12"); err == nil || !strings.Contains(err.Error(), "snap rollback failed") {
			t.Errorf("expected wrapped rollback error, got: %v", err)
		}
	})
}
