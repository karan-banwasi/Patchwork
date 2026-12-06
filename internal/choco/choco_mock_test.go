package choco

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

type mockChocoRunner struct {
	ranExe  string
	ranArgs []string
	output  string
	err     error
}

func (m *mockChocoRunner) Run(ctx context.Context, exe string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	m.ranExe = exe
	m.ranArgs = args
	if stdout != nil && m.output != "" {
		_, _ = stdout.Write([]byte(m.output))
	}
	return m.err
}

func TestChocoManager_UpgradePackagesDetailed_MockRunnerNoElevation(t *testing.T) {
	mock := &mockChocoRunner{
		output: `Chocolatey v2.4.0
The upgrade of git.install was successful.
Chocolatey upgraded 1/1 packages.`,
	}

	mgr := &ChocoManager{
		runner: mock,
	}

	results, err := mgr.UpgradePackagesDetailed(context.Background(), []string{"git.install"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if !results[0].Succeeded {
		t.Errorf("expected git.install to succeed, got %+v", results[0])
	}
	if mock.ranExe == "" {
		t.Errorf("expected mock runner to execute without elevation")
	}
}

func TestChocoManager_IsProductionRunner(t *testing.T) {
	prodMgr := NewChocoManager()
	if !isProductionRunner(prodMgr.runner) {
		t.Errorf("expected NewChocoManager() to have isProductionRunner == true, got false")
	}

	var nilRunner pm.Runner
	if !isProductionRunner(nilRunner) {
		t.Errorf("expected nil runner to have isProductionRunner == true, got false")
	}

	execRunner := pm.ExecRunner{}
	if !isProductionRunner(execRunner) {
		t.Errorf("expected pm.ExecRunner{} to have isProductionRunner == true, got false")
	}

	execRunnerPtr := &pm.ExecRunner{}
	if !isProductionRunner(execRunnerPtr) {
		t.Errorf("expected &pm.ExecRunner{} to have isProductionRunner == true, got false")
	}

	mock := &mockChocoRunner{}
	if isProductionRunner(mock) {
		t.Errorf("expected mock runner to have isProductionRunner == false, got true")
	}
}

func TestChocoManager_Version(t *testing.T) {
	mgr := &ChocoManager{runner: &mockChocoRunner{output: "2.4.0\n"}}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "2.4.0" {
		t.Fatalf("expected 2.4.0, got %q, %v", ver, err)
	}
	mgr.runner = &mockChocoRunner{err: errors.New("exit status 1")}
	if ver, err := mgr.Version(context.Background()); err == nil || ver != "unknown" {
		t.Errorf("expected unknown + error, got %q, %v", ver, err)
	}
}

func TestChocoManager_OfflineMode(t *testing.T) {
	mock := &mockChocoRunner{}
	mgr := &ChocoManager{runner: mock}
	mgr.SetOffline(true)
	if !mgr.RequiresNetwork() {
		t.Errorf("expected RequiresNetwork() == true")
	}
	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil || len(updates) != 0 || mock.ranExe != "" {
		t.Fatalf("expected 0 updates and 0 runner calls, got %+v, %v, ran=%q", updates, err, mock.ranExe)
	}
}
