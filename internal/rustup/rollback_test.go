package rustup

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

type mockRollbackRunner struct {
	calls [][]string
	errOn int
	err   error
}

func (m *mockRollbackRunner) Run(_ context.Context, _ string, args []string, _ io.Reader, _, _ io.Writer) error {
	m.calls = append(m.calls, append([]string(nil), args...))
	if m.err != nil && len(m.calls) == m.errOn {
		return m.err
	}
	return nil
}

func TestRustupRollbackPackage(t *testing.T) {
	t.Run("preserves host triple and sets default", func(t *testing.T) {
		mock := &mockRollbackRunner{}
		mgr := &RustupManager{runner: mock, exePath: "rustup"}

		if err := mgr.RollbackPackage(context.Background(), "stable-x86_64-unknown-linux-gnu", "1.78.0"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := [][]string{
			{"toolchain", "install", "1.78.0-x86_64-unknown-linux-gnu"},
			{"default", "1.78.0-x86_64-unknown-linux-gnu"},
		}
		if !reflect.DeepEqual(mock.calls, want) {
			t.Errorf("calls = %v, want %v", mock.calls, want)
		}
	})

	t.Run("handles dated nightly triple and explicit version without triple", func(t *testing.T) {
		mock := &mockRollbackRunner{}
		mgr := &RustupManager{runner: mock, exePath: "rustup"}

		if err := mgr.RollbackPackage(context.Background(), "nightly-2024-05-01-aarch64-apple-darwin", "1.79.0"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := [][]string{
			{"toolchain", "install", "1.79.0-aarch64-apple-darwin"},
			{"default", "1.79.0-aarch64-apple-darwin"},
		}
		if !reflect.DeepEqual(mock.calls, want) {
			t.Errorf("calls = %v, want %v", mock.calls, want)
		}

		mock.calls = nil
		if err := mgr.RollbackPackage(context.Background(), "stable", "1.77.2"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		wantNoTriple := [][]string{
			{"toolchain", "install", "1.77.2"},
			{"default", "1.77.2"},
		}
		if !reflect.DeepEqual(mock.calls, wantNoTriple) {
			t.Errorf("calls = %v, want %v", mock.calls, wantNoTriple)
		}
	})

	t.Run("validation and runner failure", func(t *testing.T) {
		mgr := &RustupManager{runner: &mockRollbackRunner{errOn: 2, err: errors.New("exit status 1")}, exePath: "rustup"}
		if err := mgr.RollbackPackage(context.Background(), "-bad", "1.78.0"); err == nil {
			t.Errorf("expected error for invalid id")
		}
		if err := mgr.RollbackPackage(context.Background(), "stable", ""); err == nil {
			t.Errorf("expected error for empty version")
		}
		if err := mgr.RollbackPackage(context.Background(), "stable", "1.78.0"); err == nil || !strings.Contains(err.Error(), "setting default") {
			t.Errorf("expected default failure error, got: %v", err)
		}
	})
}
