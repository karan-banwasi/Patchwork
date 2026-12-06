package dnf

import (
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

func TestDnfRollbackPackage(t *testing.T) {
	mock := &mockRollbackRunner{}
	mgr := &DnfManager{runner: mock, exePath: "/usr/bin/dnf"}

	if err := mgr.RollbackPackage(context.Background(), "curl", "8.2.1-3.fc39"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantSuffix := []string{"downgrade", "-y", "curl-8.2.1-3.fc39"}
	if len(mock.args) < len(wantSuffix) || !reflect.DeepEqual(mock.args[len(mock.args)-len(wantSuffix):], wantSuffix) {
		t.Errorf("args = %v, want suffix %v", mock.args, wantSuffix)
	}

	if err := mgr.RollbackPackage(context.Background(), "../bad", "1.0.0"); err == nil {
		t.Errorf("expected error for invalid id")
	}
	if err := mgr.RollbackPackage(context.Background(), "curl", ""); err == nil {
		t.Errorf("expected error for empty version")
	}

	mgr.runner = &mockRollbackRunner{err: errors.New("exit status 1")}
	if err := mgr.RollbackPackage(context.Background(), "curl", "8.2.1-3.fc39"); err == nil || !strings.Contains(err.Error(), "dnf rollback failed") {
		t.Errorf("expected wrapped rollback failure, got: %v", err)
	}
}
