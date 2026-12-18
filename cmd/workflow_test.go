package cmd

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/karan-banwasi/patchwork/internal/history"
	"github.com/karan-banwasi/patchwork/internal/pm"
)

type reviewedManager struct {
	mockUpgradeManager
	installed, target string
	wrong             bool
}

func (m *reviewedManager) ListInstalled(context.Context) ([]pm.InstalledPackage, error) {
	return []pm.InstalledPackage{{ID: "demo", Version: m.installed, ManagerName: m.name}}, nil
}

func (m *reviewedManager) UpgradeTo(_ context.Context, id, v string) error {
	if id != "demo" {
		return fmt.Errorf("unexpected id %q", id)
	}
	m.target = v
	m.installed = v
	if m.wrong {
		m.installed = "9.0.0"
	}
	return nil
}

func (m *reviewedManager) InstallPackage(ctx context.Context, id, v string) error {
	return m.UpgradeTo(ctx, id, v)
}

func TestReviewedWorkflow(t *testing.T) {
	d := t.TempDir()
	t.Setenv("PATCHWORK_CONFIG", filepath.Join(d, "config"))
	t.Setenv("PATCHWORK_HISTORY", filepath.Join(d, "history"))
	t.Setenv("PATCHWORK_CACHE", filepath.Join(d, "cache"))
	t.Setenv("PATCHWORK_NO_UPDATE_CHECK", "1")
	m := &reviewedManager{mockUpgradeManager: mockUpgradeManager{name: "npm", updates: []pm.PackageUpdate{{Id: "demo", Name: "demo", ManagerName: "npm", Version: "1.0.0", AvailableVersion: "1.0.1"}}}, installed: "1.0.0"}
	registryOverride = pm.NewRegistry(m)
	t.Cleanup(func() { registryOverride = nil })
	run := func(wantErr bool, args ...string) string {
		t.Helper()
		var b bytes.Buffer
		c := NewRootCmd()
		c.SetArgs(args)
		c.SetOut(&b)
		c.SetErr(&b)
		if err := c.Execute(); (err != nil) != wantErr {
			t.Fatalf("%v: %v %s", args, err, b.String())
		}
		return b.String()
	}
	plan := filepath.Join(d, "plan.json")
	lock := filepath.Join(d, "Patchfile.lock")
	run(false, "export", "--lock", "-o", lock)
	run(false, "plan", "-o", plan)
	m.updates[0].AvailableVersion = "2.0.0"
	run(true, "apply", plan)
	m.updates[0].AvailableVersion = "1.0.1"
	run(false, "pin", "demo")
	run(true, "apply", plan)
	run(false, "unpin", "demo")
	if m.target != "" {
		t.Fatal("stale plan executed")
	}
	run(false, "apply", plan)
	run(false, "apply", plan, "--resume")
	if m.target != "1.0.1" || len(m.upgradedIDs) != 0 {
		t.Fatal("did not execute exact version")
	}
	if !strings.Contains(run(false, "diff", lock), "different") {
		t.Fatal("missing drift")
	}
	run(false, "import", lock)
	if m.installed != "1.0.0" {
		t.Fatal(m.installed)
	}
	m.wrong = true
	run(true, "upgrade", "-m", "npm", "demo", "--level", "patch")
	h, err := history.LoadAll()
	if err != nil || len(h) != 2 || h[1].Failed != 1 || h[1].Items[0].ToVersion != "9.0.0" {
		t.Fatal(h, err)
	}
}

func TestManagerContracts(t *testing.T) {
	for _, m := range defaultManagers() {
		c := pm.Describe(m)
		if c.Exact && !c.Inventory {
			t.Errorf("%s lacks verification", m.Name())
		}
		if m.ValidateID("-bad") == nil {
			t.Errorf("%s permits option-like ID", m.Name())
		}
		if u, ok := m.(pm.VersionedUpgrader); ok {
			if err := u.UpgradeTo(t.Context(), "-bad", "-bad"); err == nil {
				t.Errorf("%s accepted invalid version", m.Name())
			}
		}
	}
}
