package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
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
	actions           []string
}

func (m *reviewedManager) ListInstalled(context.Context) ([]pm.InstalledPackage, error) {
	return []pm.InstalledPackage{{ID: "demo", Version: m.installed, ManagerName: m.name}}, nil
}

func (m *reviewedManager) UpgradeTo(_ context.Context, id, v string) error {
	if id != "demo" {
		return fmt.Errorf("unexpected id %q", id)
	}
	m.actions = append(m.actions, "upgradeTo:"+v)
	m.target = v
	m.installed = v
	if m.wrong {
		m.installed = "9.0.0"
	}
	return nil
}

func (m *reviewedManager) RollbackPackage(_ context.Context, id, v string) error {
	if id != "demo" {
		return fmt.Errorf("unexpected id %q", id)
	}
	m.actions = append(m.actions, "rollback:"+v)
	m.target = v
	m.installed = v
	return nil
}

func (m *reviewedManager) InstallPackage(_ context.Context, id, v string) error {
	if id != "demo" {
		return fmt.Errorf("unexpected id %q", id)
	}
	m.actions = append(m.actions, "install:"+v)
	m.target = v
	m.installed = v
	return nil
}

type listerOnlyManager struct {
	mockUpgradeManager
	installed string
}

func (m *listerOnlyManager) ListInstalled(context.Context) ([]pm.InstalledPackage, error) {
	return []pm.InstalledPackage{{ID: "tool", Version: m.installed, ManagerName: m.name}}, nil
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

func TestLockedImportDispatchesUpgradeAndRollbackAndExportLockFilters(t *testing.T) {
	d := t.TempDir()
	t.Setenv("PATCHWORK_CONFIG", filepath.Join(d, "config"))
	t.Setenv("PATCHWORK_HISTORY", filepath.Join(d, "history"))
	t.Setenv("PATCHWORK_CACHE", filepath.Join(d, "cache"))
	t.Setenv("PATCHWORK_NO_UPDATE_CHECK", "1")

	exactMgr := &reviewedManager{mockUpgradeManager: mockUpgradeManager{name: "npm"}, installed: "1.0.0"}
	inexactMgr := &listerOnlyManager{mockUpgradeManager: mockUpgradeManager{name: "mise"}, installed: "1.0.0"}
	registryOverride = pm.NewRegistry(exactMgr, inexactMgr)
	t.Cleanup(func() { registryOverride = nil })

	// 1. export --lock with -m mise (lacks VersionedUpgrader) must fail.
	lockPath := filepath.Join(d, "Patchfile.lock")
	c := NewRootCmd()
	var errOut bytes.Buffer
	c.SetOut(&bytes.Buffer{})
	c.SetErr(&errOut)
	c.SetArgs([]string{"export", "--lock", "-m", "mise", "-o", lockPath})
	if err := c.Execute(); err == nil {
		t.Fatal("expected export --lock -m mise to fail")
	}

	// 2. export --lock without -m prints confirmation when --json not explicitly passed.
	c2 := NewRootCmd()
	var out bytes.Buffer
	c2.SetOut(&out)
	c2.SetErr(&bytes.Buffer{})
	c2.SetArgs([]string{"export", "--lock", "-o", lockPath})
	if err := c2.Execute(); err != nil {
		t.Fatalf("export --lock failed: %v", err)
	}
	if !strings.Contains(out.String(), "Exported 1 package(s)") {
		t.Fatalf("expected export --lock confirmation on stdout, got %q", out.String())
	}

	// 3. Locked import dispatches UpgradeTo for 1.0.0 -> 1.2.0 and RollbackPackage for 1.2.0 -> 1.0.0.
	upgradeLock := filepath.Join(d, "upgrade.lock")
	data, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(upgradeLock, []byte(strings.ReplaceAll(string(data), `"version": "1.0.0"`, `"version": "1.2.0"`)), 0600); err != nil {
		t.Fatal(err)
	}
	c3 := NewRootCmd()
	c3.SetOut(&bytes.Buffer{})
	c3.SetErr(&bytes.Buffer{})
	c3.SetArgs([]string{"import", upgradeLock})
	if err := c3.Execute(); err != nil {
		t.Fatalf("locked upgrade import failed: %v", err)
	}
	c4 := NewRootCmd()
	c4.SetOut(&bytes.Buffer{})
	c4.SetErr(&bytes.Buffer{})
	c4.SetArgs([]string{"import", lockPath})
	if err := c4.Execute(); err != nil {
		t.Fatalf("locked downgrade import failed: %v", err)
	}
	if strings.Join(exactMgr.actions, ",") != "upgradeTo:1.2.0,rollback:1.0.0" {
		t.Fatalf("expected upgradeTo then rollback, got %v", exactMgr.actions)
	}
}

type mockRoundTripper func(*http.Request) (*http.Response, error)

func (f mockRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type securityAuditManager struct {
	listerOnlyManager
	secUpdates []pm.PackageUpdate
}

func (m *securityAuditManager) SecurityUpdates(context.Context) ([]pm.PackageUpdate, error) {
	return m.secUpdates, nil
}

func TestAudit_CasePreservationNativeSecurityAndReleasePolicy(t *testing.T) {
	d := t.TempDir()
	t.Setenv("PATCHWORK_CONFIG", filepath.Join(d, "config"))
	t.Setenv("PATCHWORK_NO_UPDATE_CHECK", "1")

	dotnetMgr := &listerOnlyManager{mockUpgradeManager: mockUpgradeManager{name: "dotnet"}, installed: ""}
	_ = dotnetMgr
	mixedMgr := &mixedCaseLister{mockUpgradeManager: mockUpgradeManager{name: "dotnet"}, pkg: pm.InstalledPackage{ID: "Newtonsoft.Json", Version: "13.0.1", ManagerName: "dotnet"}}
	dnfMgr := &securityAuditManager{
		listerOnlyManager: listerOnlyManager{mockUpgradeManager: mockUpgradeManager{name: "dnf"}, installed: "1.0.0"},
		secUpdates:        []pm.PackageUpdate{{Id: "openssl", Name: "openssl", Version: "3.0.0-1", AvailableVersion: "3.0.0-2", ManagerName: "dnf"}},
	}
	registryOverride = pm.NewRegistry(mixedMgr, dnfMgr)
	t.Cleanup(func() { registryOverride = nil })

	var osvBody string
	origClient := auditHTTPClient
	auditHTTPClient = &http.Client{Transport: mockRoundTripper(func(req *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(req.Body)
		osvBody = string(b)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"results":[{"vulns":[{"id":"GHSA-1234"}]}]}`))}, nil
	})}
	t.Cleanup(func() { auditHTTPClient = origClient })

	// Offline flag must reject cleanly.
	offCmd := NewRootCmd()
	offCmd.SetArgs([]string{"audit", "--offline"})
	if err := offCmd.Execute(); err == nil {
		t.Fatal("expected audit --offline to fail")
	}

	var out bytes.Buffer
	c := NewRootCmd()
	c.SetOut(&out)
	c.SetErr(&bytes.Buffer{})
	c.SetArgs([]string{"audit", "--json"})
	if err := c.Execute(); err != nil {
		t.Fatalf("audit --json failed: %v", err)
	}
	if !strings.Contains(osvBody, `"Newtonsoft.Json"`) {
		t.Fatalf("expected original casing preserved in OSV query, got %s", osvBody)
	}
	var payload struct {
		Checked    int      `json:"checked"`
		Unassessed []string `json:"unassessed"`
		Findings   []struct {
			Manager    string   `json:"manager"`
			ID         string   `json:"id"`
			Advisories []string `json:"advisories"`
		} `json:"findings"`
	}
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal audit output failed: %v\n%s", err, out.String())
	}
	if payload.Unassessed == nil || len(payload.Unassessed) != 0 {
		t.Fatalf("expected non-nil empty unassessed slice, got %#v (%s)", payload.Unassessed, out.String())
	}
	if payload.Checked != 2 || len(payload.Findings) != 2 {
		t.Fatalf("expected 2 checked and 2 findings (dnf native + dotnet OSV), got %+v", payload)
	}

	// Verify releasePolicy.selectReleases allows superseding newer candidate on SecurityProvider.
	rp := releasePolicy{security: true}
	selected, err := rp.selectReleases(c, registryOverride, []pm.PackageUpdate{
		{Id: "OpenSSL", ManagerName: "dnf", Version: "3.0.0-1", AvailableVersion: "3.0.0-5"},
	})
	if err != nil || len(selected) != 1 || selected[0].AvailableVersion != "3.0.0-5" {
		t.Fatalf("expected superseding security candidate 3.0.0-5 selected, got %+v err=%v", selected, err)
	}
}

type mixedCaseLister struct {
	mockUpgradeManager
	pkg pm.InstalledPackage
}

func (m *mixedCaseLister) ListInstalled(context.Context) ([]pm.InstalledPackage, error) {
	return []pm.InstalledPackage{m.pkg}, nil
}

type bulkCapableTestManager struct {
	reviewedManager
	bulkCalls [][]string
}

func (m *bulkCapableTestManager) UpgradePackages(_ context.Context, ids []string) error {
	m.bulkCalls = append(m.bulkCalls, append([]string(nil), ids...))
	m.installed = "1.0.1"
	return nil
}

func (m *bulkCapableTestManager) UpgradePackagesDetailed(ctx context.Context, ids []string) ([]pm.BulkPackageResult, error) {
	if err := m.UpgradePackages(ctx, ids); err != nil {
		return nil, err
	}
	res := make([]pm.BulkPackageResult, len(ids))
	for i, id := range ids {
		res[i] = pm.BulkPackageResult{ID: id, Succeeded: true}
	}
	return res, nil
}

func (m *bulkCapableTestManager) ListInstalled(context.Context) ([]pm.InstalledPackage, error) {
	return []pm.InstalledPackage{
		{ID: "demo", Version: m.installed, ManagerName: m.name},
		{ID: "demo2", Version: m.installed, ManagerName: m.name},
	}, nil
}

func (m *bulkCapableTestManager) UpgradeTo(ctx context.Context, id, v string) error {
	m.actions = append(m.actions, "upgradeTo:"+id+"="+v)
	m.installed = v
	return nil
}

func TestPlanFilteringDiffUnverifiableAndUpgradeBulkVsExact(t *testing.T) {
	d := t.TempDir()
	t.Setenv("PATCHWORK_CONFIG", filepath.Join(d, "config"))
	t.Setenv("PATCHWORK_HISTORY", filepath.Join(d, "history"))
	t.Setenv("PATCHWORK_CACHE", filepath.Join(d, "cache"))
	t.Setenv("PATCHWORK_NO_UPDATE_CHECK", "1")

	exactMgr := &bulkCapableTestManager{
		reviewedManager: reviewedManager{
			mockUpgradeManager: mockUpgradeManager{
				name: "npm",
				updates: []pm.PackageUpdate{
					{Id: "demo", Name: "demo", ManagerName: "npm", Version: "1.0.0", AvailableVersion: "1.0.1"},
					{Id: "demo2", Name: "demo2", ManagerName: "npm", Version: "1.0.0", AvailableVersion: "1.0.1"},
				},
			},
			installed: "1.0.0",
		},
	}
	inexactMgr := &mockUpgradeManager{
		name:    "mise",
		updates: []pm.PackageUpdate{{Id: "node", Name: "node", ManagerName: "mise", Version: "20.0.0", AvailableVersion: "22.0.0"}},
	}
	registryOverride = pm.NewRegistry(exactMgr, inexactMgr)
	t.Cleanup(func() { registryOverride = nil })

	// 1. Unscoped `pw plan` warns and filters non-exact manager `mise`, keeping `npm`.
	planPath := filepath.Join(d, "plan.json")
	var planErr bytes.Buffer
	c1 := NewRootCmd()
	c1.SetOut(&bytes.Buffer{})
	c1.SetErr(&planErr)
	c1.SetArgs([]string{"plan", "-o", planPath})
	if err := c1.Execute(); err != nil {
		t.Fatalf("unscoped plan failed: %v\nstderr=%s", err, planErr.String())
	}
	if !strings.Contains(planErr.String(), "mise") {
		t.Fatalf("expected warning about skipped non-exact manager mise, got stderr=%q", planErr.String())
	}

	// 2. Explicit `pw plan -m mise` must fail clearly.
	c2 := NewRootCmd()
	c2.SetOut(&bytes.Buffer{})
	c2.SetErr(&bytes.Buffer{})
	c2.SetArgs([]string{"plan", "-m", "mise"})
	if err := c2.Execute(); err == nil {
		t.Fatal("expected plan -m mise to fail")
	}

	// 3. `pw diff` reports "unverifiable" instead of failing when manager lacks Inventory.
	profPath := filepath.Join(d, "profile.json")
	if err := os.WriteFile(profPath, []byte(`{"schema_version":"1.0.0","packages":[{"manager":"mise","id":"node","version":"20.0.0"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	var diffOut bytes.Buffer
	c3 := NewRootCmd()
	c3.SetOut(&diffOut)
	c3.SetErr(&bytes.Buffer{})
	c3.SetArgs([]string{"diff", profPath, "--json"})
	if err := c3.Execute(); err != nil {
		t.Fatalf("diff failed on non-inventory manager: %v", err)
	}
	if !strings.Contains(diffOut.String(), `"unverifiable"`) {
		t.Fatalf("expected unverifiable status in diff output, got %s", diffOut.String())
	}

	// 4. `pw upgrade -m npm --all` uses bulk path when unconstrained.
	c4 := NewRootCmd()
	c4.SetOut(&bytes.Buffer{})
	c4.SetErr(&bytes.Buffer{})
	c4.SetArgs([]string{"upgrade", "-m", "npm", "--all"})
	if err := c4.Execute(); err != nil {
		t.Fatalf("unconstrained bulk upgrade failed: %v", err)
	}
	if len(exactMgr.bulkCalls) != 1 || len(exactMgr.actions) != 0 {
		t.Fatalf("expected unconstrained upgrade to use bulk path once without UpgradeTo, got bulk=%v actions=%v", exactMgr.bulkCalls, exactMgr.actions)
	}

	// 5. `pw upgrade -m npm --all --level patch` uses UpgradeTo via ResolveExactTargets.
	exactMgr.installed = "1.0.0"
	exactMgr.bulkCalls = nil
	c5 := NewRootCmd()
	c5.SetOut(&bytes.Buffer{})
	c5.SetErr(&bytes.Buffer{})
	c5.SetArgs([]string{"upgrade", "-m", "npm", "--all", "--level", "patch"})
	if err := c5.Execute(); err != nil {
		t.Fatalf("constrained patch upgrade failed: %v", err)
	}
	if len(exactMgr.bulkCalls) != 0 || len(exactMgr.actions) != 2 {
		t.Fatalf("expected --level patch to use UpgradeTo for both packages, got bulk=%v actions=%v", exactMgr.bulkCalls, exactMgr.actions)
	}
}
