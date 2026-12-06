package zypper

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

func TestZypperRollbackPackage(t *testing.T) {
	mock := &mockRollbackRunner{}
	mgr := &ZypperManager{runner: mock, exePath: "/usr/bin/zypper"}

	if err := mgr.RollbackPackage(context.Background(), "curl", "8.4.0-1.1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantSuffix := []string{"--non-interactive", "install", "--oldpackage", "curl=8.4.0-1.1"}
	if len(mock.args) < len(wantSuffix) || !reflect.DeepEqual(mock.args[len(mock.args)-len(wantSuffix):], wantSuffix) {
		t.Errorf("args = %v, want suffix %v", mock.args, wantSuffix)
	}

	if err := mgr.RollbackPackage(context.Background(), "-bad", "1.0.0"); err == nil {
		t.Errorf("expected error for invalid id")
	}
	if err := mgr.RollbackPackage(context.Background(), "curl", ""); err == nil {
		t.Errorf("expected error for empty version")
	}

	mgr.runner = &mockRollbackRunner{err: errors.New("exit status 104")}
	if err := mgr.RollbackPackage(context.Background(), "curl", "8.4.0-1.1"); err == nil || !strings.Contains(err.Error(), "zypper rollback failed") {
		t.Errorf("expected wrapped rollback failure, got: %v", err)
	}
}
