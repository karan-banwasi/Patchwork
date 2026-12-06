package apt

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

func TestAptRollbackPackage(t *testing.T) {
	mock := &mockRollbackRunner{}
	mgr := &AptManager{runner: mock, exePath: "/usr/bin/apt-get"}

	if err := mgr.RollbackPackage(context.Background(), "curl", "7.88.1-10+deb12u5"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantSuffix := []string{"install", "-y", "--allow-downgrades", "curl=7.88.1-10+deb12u5"}
	if len(mock.args) < len(wantSuffix) || !reflect.DeepEqual(mock.args[len(mock.args)-len(wantSuffix):], wantSuffix) {
		t.Errorf("args = %v, want suffix %v", mock.args, wantSuffix)
	}

	if err := mgr.RollbackPackage(context.Background(), "-bad", "1.0.0"); err == nil {
		t.Errorf("expected error for invalid id")
	}
	if err := mgr.RollbackPackage(context.Background(), "curl", ""); err == nil {
		t.Errorf("expected error for empty version")
	}
	if err := mgr.RollbackPackage(context.Background(), "curl", "--force"); err == nil {
		t.Errorf("expected error for flag-injected version")
	}

	mgr.runner = &mockRollbackRunner{err: errors.New("exit status 100")}
	if err := mgr.RollbackPackage(context.Background(), "curl", "7.88.1-1"); err == nil || !strings.Contains(err.Error(), "apt rollback failed") {
		t.Errorf("expected wrapped rollback failure, got: %v", err)
	}
}
