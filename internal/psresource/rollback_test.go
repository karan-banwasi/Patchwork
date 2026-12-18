package psresource

import (
	"context"
	"io"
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

func TestPSResourceRollbackPackage(t *testing.T) {
	mock := &mockRollbackRunner{}
	mgr := &PSResourceManager{runner: mock}

	if err := mgr.RollbackPackage(context.Background(), "PSReadLine", "2.3.4"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(mock.args) != 6 || mock.args[4] != "PSReadLine" || mock.args[5] != "2.3.4" {
		t.Fatalf("unexpected args: %v", mock.args)
	}
	if !strings.Contains(mock.args[3], "Install-PSResource") || strings.Contains(mock.args[3], "-TrustRepository") {
		t.Errorf("unexpected script block when TrustRepository=false: %q", mock.args[3])
	}
	if !strings.Contains(mock.args[3], "$ErrorActionPreference = 'Stop'") || !strings.Contains(mock.args[3], "-ErrorAction Stop") {
		t.Errorf("expected RollbackPackage scriptblock to enforce terminating errors: %q", mock.args[3])
	}

	mgr.TrustRepository = true
	if err := mgr.RollbackPackage(context.Background(), "PSReadLine", "2.3.4"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(mock.args[3], "-TrustRepository") {
		t.Errorf("expected -TrustRepository in script block when TrustRepository=true: %q", mock.args[3])
	}

	if err := mgr.RollbackPackage(context.Background(), "-bad", "1.0.0"); err == nil {
		t.Errorf("expected error for invalid id")
	}
	if err := mgr.RollbackPackage(context.Background(), "PSReadLine", ""); err == nil {
		t.Errorf("expected error for empty version")
	}
	if err := mgr.RollbackPackage(context.Background(), "PSReadLine", "--force"); err == nil {
		t.Errorf("expected error for flag-injected version")
	}
}

func TestPSResource_UpgradeToPrereleaseAndBulkTerminatingErrors(t *testing.T) {
	mock := &mockRollbackRunner{}
	mgr := &PSResourceManager{runner: mock, TrustRepository: true}

	if err := mgr.UpgradeTo(context.Background(), "PSReadLine", "2.4.0-beta1"); err != nil {
		t.Fatalf("UpgradeTo failed: %v", err)
	}
	if !strings.Contains(mock.args[3], "Update-PSResource") || !strings.Contains(mock.args[3], "-Prerelease") || !strings.Contains(mock.args[3], "-TrustRepository") {
		t.Errorf("unexpected UpgradeTo scriptblock: %q", mock.args[3])
	}

	if err := mgr.RollbackPackage(context.Background(), "PSReadLine", "2.3.4-rc1"); err != nil {
		t.Fatalf("RollbackPackage prerelease failed: %v", err)
	}
	if !strings.Contains(mock.args[3], "-Prerelease") || !strings.Contains(mock.args[3], "Uninstall-PSResource") {
		t.Errorf("expected RollbackPackage to pass -Prerelease and clean newer side-by-side versions: %q", mock.args[3])
	}

	if err := mgr.UpgradePackages(context.Background(), []string{"PSReadLine", "Pester"}); err != nil {
		t.Fatalf("UpgradePackages failed: %v", err)
	}
	if !strings.Contains(mock.args[3], "$ErrorActionPreference = 'Stop'") || !strings.Contains(mock.args[3], "-ErrorAction Stop") {
		t.Errorf("expected UpgradePackages to enforce terminating errors: %q", mock.args[3])
	}
}
