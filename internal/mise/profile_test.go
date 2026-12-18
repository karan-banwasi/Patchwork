package mise

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

type mockProfileRunner struct {
	ranArgs []string
	stdout  string
	stderr  string
	err     error
}

func (m *mockProfileRunner) Run(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	m.ranArgs = append([]string(nil), args...)
	if stdout != nil && m.stdout != "" {
		_, _ = stdout.Write([]byte(m.stdout))
	}
	if stderr != nil && m.stderr != "" {
		_, _ = stderr.Write([]byte(m.stderr))
	}
	return m.err
}

func TestMise_ListInstalled(t *testing.T) {
	mock := &mockProfileRunner{
		stdout: `{"node":[{"version":"18.0.0","active":false},{"version":"20.12.0","active":true}],"python":[{"version":"3.12.3","active":true}]}`,
	}
	mgr := NewMiseManager()
	mgr.exePath = "mise"
	mgr.runner = mock

	pkgs, err := mgr.ListInstalled(context.Background())
	if err != nil {
		t.Fatalf("ListInstalled failed: %v", err)
	}
	if len(pkgs) != 2 {
		t.Fatalf("expected 2 tools, got %d", len(pkgs))
	}
	if pkgs[0].ID != "node" || pkgs[0].Version != "20.12.0" || pkgs[0].ManagerName != "mise" {
		t.Errorf("unexpected pkg[0]: %+v", pkgs[0])
	}
}

func TestMise_ListInstalled_Error(t *testing.T) {
	mgr := NewMiseManager()
	mgr.exePath = "mise"
	mgr.runner = &mockProfileRunner{err: errors.New("exit 1")}
	if _, err := mgr.ListInstalled(context.Background()); err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestMise_InstallPackage(t *testing.T) {
	mock := &mockProfileRunner{}
	mgr := NewMiseManager()
	mgr.exePath = "mise"
	mgr.runner = mock

	if err := mgr.InstallPackage(context.Background(), "node", "20.12.0"); err != nil {
		t.Fatalf("InstallPackage failed: %v", err)
	}
	if strings.Join(mock.ranArgs, " ") != "use -g node@20.12.0" {
		t.Errorf("unexpected args: %v", mock.ranArgs)
	}

	if err := mgr.InstallPackage(context.Background(), "-bad", ""); err == nil {
		t.Error("expected error for invalid ID")
	}
	if err := mgr.InstallPackage(context.Background(), "node", "--yes"); err == nil {
		t.Error("expected error for flag injection in version")
	}
}

func TestMise_ListInstalledSkipsUninstalledEntries(t *testing.T) {
	jsonOut := `{
		"node": [
			{"version": "20.12.0", "active": true, "installed": true},
			{"version": "22.0.0", "active": true, "installed": false}
		],
		"python": [
			{"version": "3.12.0", "active": true, "installed": false}
		]
	}`
	pkgs, err := parseMiseLsJSON(jsonOut)
	if err != nil {
		t.Fatalf("parseMiseLsJSON failed: %v", err)
	}
	if len(pkgs) != 1 || pkgs[0].ID != "node" || pkgs[0].Version != "20.12.0" {
		t.Fatalf("expected only installed node 20.12.0, got %+v", pkgs)
	}
}

func TestMise_TieBreaksSameActiveByHighestVersionAndNotExact(t *testing.T) {
	if _, ok := any(NewMiseManager()).(pm.VersionedUpgrader); ok {
		t.Fatal("mise must not advertise VersionedUpgrader")
	}
	pkgs, err := parseMiseLsJSON(`{"node": [{"version": "18.0.0", "active": true, "installed": true}, {"version": "22.5.0", "active": true, "installed": true}]}`)
	if err != nil || len(pkgs) != 1 || pkgs[0].Version != "22.5.0" {
		t.Fatalf("expected highest active version 22.5.0, got %+v err=%v", pkgs, err)
	}
}
