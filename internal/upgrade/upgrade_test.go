package upgrade

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/karan-banwasi/patchwork/internal/choco"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/scoop"
)

type mockUpgradeManager struct {
	name      string
	available bool
	upgraded  []string
	bulk      []string
	err       error
	deferIDs  map[string]bool
}

func (m *mockUpgradeManager) Name() string                         { return m.name }
func (m *mockUpgradeManager) Aliases() []string                    { return nil }
func (m *mockUpgradeManager) IsAvailable(ctx context.Context) bool { return m.available }
func (m *mockUpgradeManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	return nil, nil
}

func (m *mockUpgradeManager) UpgradePackage(ctx context.Context, id string) error {
	m.upgraded = append(m.upgraded, id)
	return m.err
}

func (m *mockUpgradeManager) ValidateID(id string) error {
	if strings.Contains(id, "invalid") {
		return errors.New("invalid package id")
	}
	return nil
}

func (m *mockUpgradeManager) ShouldDefer(id string) bool {
	return m.deferIDs != nil && m.deferIDs[id]
}

type mockBulkUpgradeManager struct {
	mockUpgradeManager
}

func (m *mockBulkUpgradeManager) UpgradePackages(ctx context.Context, ids []string) error {
	m.bulk = append(m.bulk, ids...)
	return m.err
}

func TestOrderTargets(t *testing.T) {
	m := &mockUpgradeManager{
		name: "winget",
		deferIDs: map[string]bool{
			"Microsoft.PowerShell":      true,
			"Microsoft.WindowsTerminal": true,
		},
	}
	reg := pm.NewRegistry(m)

	input := []pm.PackageUpdate{
		{Id: "Microsoft.PowerShell", ManagerName: "winget"},
		{Id: "Git.Git", ManagerName: "winget"},
		{Id: "Microsoft.WindowsTerminal", ManagerName: "winget"},
		{Id: "Node.Node", ManagerName: "winget"},
	}

	ordered := OrderTargets(reg, input)
	expected := []string{
		"Git.Git",
		"Node.Node",
		"Microsoft.PowerShell",
		"Microsoft.WindowsTerminal",
	}

	if len(ordered) != len(expected) {
		t.Fatalf("expected %d packages, got %d", len(expected), len(ordered))
	}
	for i, id := range expected {
		if ordered[i].Id != id {
			t.Errorf("at index %d: expected %s, got %s", i, id, ordered[i].Id)
		}
	}

	// Nil registry test
	same := OrderTargets(nil, input)
	if len(same) != len(input) {
		t.Errorf("expected same length with nil registry")
	}
}

func TestFilterPins(t *testing.T) {
	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "config.json")
	t.Setenv("PATCHWORK_CONFIG", cfgFile)

	cfgContent := `{
		"pinned_packages": [
			"winget:Git.Git"
		]
	}`
	if err := os.WriteFile(cfgFile, []byte(cfgContent), 0600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	pkgs := []pm.PackageUpdate{
		{Id: "Git.Git", ManagerName: "winget"},
		{Id: "Git.Git", ManagerName: "scoop"},
		{Id: "Node.Node", ManagerName: "winget"},
	}

	// Standard filtering
	allowed, skipped, err := FilterPins(pkgs, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(allowed) != 2 {
		t.Errorf("expected 2 allowed packages, got %d", len(allowed))
	}
	if len(skipped) != 1 || skipped[0].Package.Id != "Git.Git" || skipped[0].Status != StatusSkippedPinned {
		t.Errorf("expected 1 skipped pinned package, got %+v", skipped)
	}

	// Ignore pins
	allowedForced, skippedForced, err := FilterPins(pkgs, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(allowedForced) != 3 || len(skippedForced) != 0 {
		t.Errorf("expected all 3 allowed when ignorePins=true, got %d", len(allowedForced))
	}

	// Corrupt config fails closed
	_ = os.WriteFile(cfgFile, []byte("corrupt-json"), 0600)
	_, _, err = FilterPins(pkgs, false)
	if err == nil || !strings.Contains(err.Error(), "cannot verify pinned packages") {
		t.Errorf("expected corrupt config error, got: %v", err)
	}
}

func TestFilterPins_RicherPins(t *testing.T) {
	tmpDir := t.TempDir()
	cfgFile := filepath.Join(tmpDir, "config.json")
	t.Setenv("PATCHWORK_CONFIG", cfgFile)

	past := time.Now().Add(-1 * time.Hour).UTC().Format(time.RFC3339)
	future := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)

	cfgContent := fmt.Sprintf(`{
		"pins": [
			{"id": "node", "version": "<23", "reason": "breaks db driver"},
			{"id": "legacy", "expires_at": %q},
			{"id": "active-temp", "expires_at": %q}
		]
	}`, past, future)

	if err := os.WriteFile(cfgFile, []byte(cfgContent), 0600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}

	pkgs := []pm.PackageUpdate{
		// node with available version satisfying <23 (allowed)
		{Id: "node", AvailableVersion: "22.5.0", ManagerName: "npm"},
		// node with available version violating <23 (skipped with reason)
		{Id: "node", AvailableVersion: "23.1.0", ManagerName: "npm"},
		// legacy with expired pin (allowed)
		{Id: "legacy", AvailableVersion: "2.0.0", ManagerName: "brew"},
		// active-temp with future expiry (skipped)
		{Id: "active-temp", AvailableVersion: "2.0.0", ManagerName: "scoop"},
	}

	allowed, skipped, err := FilterPins([]pm.PackageUpdate{pkgs[0]}, false)
	if err != nil || len(allowed) != 1 || len(skipped) != 0 {
		t.Errorf("expected node 22.5.0 to be allowed, got allowed=%d, skipped=%d, err=%v", len(allowed), len(skipped), err)
	}

	allowed, skipped, err = FilterPins([]pm.PackageUpdate{pkgs[1]}, false)
	if err != nil || len(allowed) != 0 || len(skipped) != 1 {
		t.Errorf("expected node 23.1.0 to be skipped, got allowed=%d, skipped=%d, err=%v", len(allowed), len(skipped), err)
	}
	expectedStatus := "Skipped (pinned: <23 - breaks db driver)"
	if len(skipped) > 0 && string(skipped[0].Status) != expectedStatus {
		t.Errorf("expected status %q, got %q", expectedStatus, skipped[0].Status)
	}

	allowed, skipped, err = FilterPins([]pm.PackageUpdate{pkgs[2]}, false)
	if err != nil || len(allowed) != 1 || len(skipped) != 0 {
		t.Errorf("expected expired pin 'legacy' to be allowed, got allowed=%d, skipped=%d, err=%v", len(allowed), len(skipped), err)
	}

	allowed, skipped, err = FilterPins([]pm.PackageUpdate{pkgs[3]}, false)
	if err != nil || len(allowed) != 0 || len(skipped) != 1 {
		t.Errorf("expected active-temp to be skipped, got allowed=%d, skipped=%d, err=%v", len(allowed), len(skipped), err)
	}
}

func TestPlan_DryRunSummaryAndResults(t *testing.T) {
	m := &mockUpgradeManager{
		name: "winget",
		deferIDs: map[string]bool{
			"terminal": true,
		},
	}
	reg := pm.NewRegistry(m)

	targets := []pm.PackageUpdate{
		{Id: "terminal", ManagerName: "winget"},
		{Id: "git", ManagerName: "winget"},
	}
	skipped := []Result{
		{Package: pm.PackageUpdate{Id: "pinned-pkg", ManagerName: "winget"}, Status: StatusSkippedPinned},
	}

	plan := NewPlan(reg, targets, skipped)
	if plan.IsEmpty() {
		t.Errorf("expected plan not to be empty")
	}

	// Targets should be ordered
	if plan.Targets[0].Id != "git" || plan.Targets[1].Id != "terminal" {
		t.Errorf("expected targets to be ordered: %+v", plan.Targets)
	}

	dryRunRes := plan.DryRunResults()
	if len(dryRunRes) != 3 {
		t.Fatalf("expected 3 dry run results, got %d", len(dryRunRes))
	}
	if dryRunRes[0].Status != StatusSkippedPinned || dryRunRes[1].Status != StatusDryRun || dryRunRes[2].Status != StatusDryRun {
		t.Errorf("unexpected dry run statuses: %+v", dryRunRes)
	}

	summary := plan.DryRunSummary()
	if summary.Total != 3 || summary.Skipped != 3 || summary.Failed != 0 {
		t.Errorf("unexpected dry run summary: %+v", summary)
	}
	if summary.HasFailures() {
		t.Errorf("expected no failures in dry run summary")
	}

	var buf bytes.Buffer
	summary.Render(&buf)
	out := buf.String()
	if !strings.Contains(out, "=== Upgrade Summary ===") || !strings.Contains(out, "Dry-Run") || !strings.Contains(out, "Skipped (pinned)") {
		t.Errorf("unexpected rendered summary: %s", out)
	}
}

func TestExecutor_Execute(t *testing.T) {
	mChoco := &mockBulkUpgradeManager{
		mockUpgradeManager: mockUpgradeManager{name: "choco", available: true},
	}
	mWinget := &mockUpgradeManager{
		name:      "winget",
		available: true,
	}
	reg := pm.NewRegistry(mChoco, mWinget)

	var stdout, stderr bytes.Buffer
	executor := NewExecutor(reg, &stdout, &stderr)

	targets := []pm.PackageUpdate{
		{Id: "pkg1", ManagerName: "choco"},
		{Id: "pkg2", ManagerName: "choco"},        // batchable with pkg1
		{Id: "w1", ManagerName: "winget"},         // single upgrade
		{Id: "invalid-id", ManagerName: "winget"}, // validation error
		{Id: "missing", ManagerName: "unknown"},   // unknown manager
	}
	skipped := []Result{
		{Package: pm.PackageUpdate{Id: "skip1", ManagerName: "choco"}, Status: StatusSkippedPinned},
	}

	plan := &Plan{
		Targets: targets,
		Skipped: skipped,
	}

	summary := executor.Execute(context.Background(), plan)
	if summary.Total != 6 {
		t.Fatalf("expected 6 total results, got %d", summary.Total)
	}
	if summary.Succeeded != 3 { // pkg1, pkg2 (bulk), w1 (single)
		t.Errorf("expected 3 succeeded, got %d", summary.Succeeded)
	}
	if summary.Failed != 2 { // invalid-id, missing
		t.Errorf("expected 2 failed, got %d", summary.Failed)
	}
	if summary.Skipped != 1 { // skip1
		t.Errorf("expected 1 skipped, got %d", summary.Skipped)
	}
	if !summary.HasFailures() {
		t.Errorf("expected summary to have failures")
	}

	if len(mChoco.bulk) != 2 || mChoco.bulk[0] != "pkg1" || mChoco.bulk[1] != "pkg2" {
		t.Errorf("expected choco bulk upgrade with pkg1 and pkg2, got: %v", mChoco.bulk)
	}
	if len(mWinget.upgraded) != 1 || mWinget.upgraded[0] != "w1" {
		t.Errorf("expected winget upgrade with w1, got: %v", mWinget.upgraded)
	}
}

func TestExecutor_Execute_BulkFailure(t *testing.T) {
	mChoco := &mockBulkUpgradeManager{
		mockUpgradeManager: mockUpgradeManager{
			name:      "choco",
			available: true,
			err:       errors.New("bulk failure"),
		},
	}
	reg := pm.NewRegistry(mChoco)

	executor := NewExecutor(reg, nil, nil)
	plan := &Plan{
		Targets: []pm.PackageUpdate{
			{Id: "p1", ManagerName: "choco"},
			{Id: "p2", ManagerName: "choco"},
		},
	}

	summary := executor.Execute(context.Background(), plan)
	if summary.Failed != 2 || summary.Succeeded != 0 {
		t.Errorf("expected 2 failures on bulk error, got: %+v", summary)
	}
}

type mockDetailedBulkUpgradeManager struct {
	mockUpgradeManager
	detailedResults []pm.BulkPackageResult
	detailedErr     error
}

func (m *mockDetailedBulkUpgradeManager) UpgradePackagesDetailed(ctx context.Context, ids []string) ([]pm.BulkPackageResult, error) {
	m.bulk = append(m.bulk, ids...)
	return m.detailedResults, m.detailedErr
}

func TestExecutor_Execute_DetailedBulk(t *testing.T) {
	pkgErr := errors.New("install error 1603")
	mChoco := &mockDetailedBulkUpgradeManager{
		mockUpgradeManager: mockUpgradeManager{
			name:      "choco",
			available: true,
		},
		detailedResults: []pm.BulkPackageResult{
			{ID: "p1", Succeeded: true},
			{ID: "p2", Succeeded: false, Error: pkgErr},
		},
	}
	reg := pm.NewRegistry(mChoco)

	executor := NewExecutor(reg, nil, nil)
	plan := &Plan{
		Targets: []pm.PackageUpdate{
			{Id: "p1", ManagerName: "choco"},
			{Id: "p2", ManagerName: "choco"},
		},
	}

	summary := executor.Execute(context.Background(), plan)
	if summary.Succeeded != 1 {
		t.Errorf("expected 1 succeeded, got %d", summary.Succeeded)
	}
	if summary.Failed != 1 {
		t.Errorf("expected 1 failed, got %d", summary.Failed)
	}
	if len(summary.Results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(summary.Results))
	}
	if summary.Results[0].Status != StatusSucceeded {
		t.Errorf("expected p1 to succeed, got %s", summary.Results[0].Status)
	}
	if summary.Results[1].Status != StatusFailed || !errors.Is(summary.Results[1].Error, pkgErr) {
		t.Errorf("expected p2 to fail with %v, got %v (%s)", pkgErr, summary.Results[1].Error, summary.Results[1].Status)
	}
}

type mockCancelAndIOManager struct {
	mockUpgradeManager
	mu         sync.Mutex
	seenStdins []bool
	onUpgrade  func(id string)
	deferPkg   string
}

func (m *mockCancelAndIOManager) SetIO(stdin io.Reader, stdout, stderr io.Writer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seenStdins = append(m.seenStdins, stdin != nil)
}

func (m *mockCancelAndIOManager) ShouldDefer(id string) bool {
	return m.deferPkg != "" && id == m.deferPkg
}

func (m *mockCancelAndIOManager) UpgradePackage(ctx context.Context, id string) error {
	m.mu.Lock()
	m.upgraded = append(m.upgraded, id)
	cb := m.onUpgrade
	m.mu.Unlock()
	if cb != nil {
		cb(id)
	}
	return m.err
}

func TestExecutor_Execute_ContextCanceledSkipsRemainingAndDeferred(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	mWinget := &mockCancelAndIOManager{
		mockUpgradeManager: mockUpgradeManager{name: "winget", available: true},
		deferPkg:           "Microsoft.PowerShell",
		onUpgrade: func(id string) {
			if id == "pkg1" {
				cancel()
			}
		},
	}
	reg := pm.NewRegistry(mWinget)
	executor := NewExecutor(reg, nil, nil)
	executor.Concurrency = 1

	plan := &Plan{
		Targets: []pm.PackageUpdate{
			{Id: "pkg1", ManagerName: "winget"},
			{Id: "pkg2", ManagerName: "winget"},
			{Id: "Microsoft.PowerShell", ManagerName: "winget"},
		},
	}

	summary := executor.Execute(ctx, plan)
	if len(mWinget.upgraded) != 1 || mWinget.upgraded[0] != "pkg1" {
		t.Fatalf("expected only pkg1 to run before cancellation, got: %v", mWinget.upgraded)
	}
	if summary.Succeeded != 1 || summary.Failed != 0 || summary.Skipped != 2 {
		t.Fatalf("expected 1 succeeded, 0 failed, 2 canceled/skipped, got: %+v", summary)
	}
	if summary.Results[1].Status != StatusCanceled || summary.Results[2].Status != StatusCanceled {
		t.Errorf("expected remaining and deferred targets to be %s, got %q and %q", StatusCanceled, summary.Results[1].Status, summary.Results[2].Status)
	}
}

func TestExecutor_Execute_ParallelDisablesBufferedStdin(t *testing.T) {
	m1 := &mockCancelAndIOManager{mockUpgradeManager: mockUpgradeManager{name: "mgr1", available: true}}
	m2 := &mockCancelAndIOManager{mockUpgradeManager: mockUpgradeManager{name: "mgr2", available: true}}
	reg := pm.NewRegistry(m1, m2)

	executor := NewExecutor(reg, nil, nil)
	executor.Stdin = strings.NewReader("y\n")
	executor.Concurrency = 0 // parallel

	plan := &Plan{
		Targets: []pm.PackageUpdate{
			{Id: "a", ManagerName: "mgr1"},
			{Id: "b", ManagerName: "mgr2"},
		},
	}

	summary := executor.Execute(context.Background(), plan)
	if summary.Succeeded != 2 {
		t.Fatalf("expected 2 succeeded, got %+v", summary)
	}
	// First SetIO call during execution should be false (nil stdin); final restore call is true.
	if len(m1.seenStdins) == 0 || m1.seenStdins[0] {
		t.Errorf("expected parallel manager mgr1 to receive nil stdin during buffered execution, got %v", m1.seenStdins)
	}
	if len(m2.seenStdins) == 0 || m2.seenStdins[0] {
		t.Errorf("expected parallel manager mgr2 to receive nil stdin during buffered execution, got %v", m2.seenStdins)
	}

	// Serial mode must forward e.Stdin
	m1.seenStdins = nil
	executor.Concurrency = 1
	summary = executor.Execute(context.Background(), &Plan{
		Targets: []pm.PackageUpdate{{Id: "a", ManagerName: "mgr1"}},
	})
	if summary.Succeeded != 1 || len(m1.seenStdins) == 0 || !m1.seenStdins[0] {
		t.Errorf("expected serial mode to forward Stdin, got %v", m1.seenStdins)
	}
}

type delegatingDeferUpgradeManager struct {
	mockUpgradeManager
	deferrer pm.Deferrer
	orderLog *[]string
}

func (m *delegatingDeferUpgradeManager) ShouldDefer(id string) bool {
	return m.deferrer.ShouldDefer(id)
}

func (m *delegatingDeferUpgradeManager) UpgradePackage(ctx context.Context, id string) error {
	*m.orderLog = append(*m.orderLog, m.name+":"+id)
	return m.mockUpgradeManager.UpgradePackage(ctx, id)
}

func TestPlanAndExecutor_ScoopAndChocoDeferralPhase2(t *testing.T) {
	realScoop := scoop.NewScoopManager()
	realChoco := choco.NewChocoManager()

	targets := []pm.PackageUpdate{
		{Id: "main/pwsh", ManagerName: "scoop"},
		{Id: "microsoft-windows-terminal", ManagerName: "choco"},
		{Id: "git", ManagerName: "scoop"},
		{Id: "7zip.install", ManagerName: "choco"},
	}

	plan := NewPlan(pm.NewRegistry(realScoop, realChoco), targets, nil)
	if len(plan.Targets) != 4 {
		t.Fatalf("expected 4 targets, got %d", len(plan.Targets))
	}
	if plan.Targets[0].Id != "git" || plan.Targets[1].Id != "7zip.install" {
		t.Errorf("expected regular packages first in plan, got %+v", plan.Targets)
	}
	if plan.Targets[2].Id != "main/pwsh" || plan.Targets[3].Id != "microsoft-windows-terminal" {
		t.Errorf("expected deferred shell/terminal packages last in plan, got %+v", plan.Targets)
	}

	var execOrder []string
	mScoop := &delegatingDeferUpgradeManager{
		mockUpgradeManager: mockUpgradeManager{name: "scoop", available: true},
		deferrer:           realScoop,
		orderLog:           &execOrder,
	}
	mChoco := &delegatingDeferUpgradeManager{
		mockUpgradeManager: mockUpgradeManager{name: "choco", available: true},
		deferrer:           realChoco,
		orderLog:           &execOrder,
	}

	exec := NewExecutor(pm.NewRegistry(mScoop, mChoco), nil, nil)
	exec.Concurrency = 1
	summary := exec.Execute(context.Background(), plan)
	if summary.Succeeded != 4 || summary.Failed != 0 {
		t.Fatalf("expected 4 succeeded, got %+v", summary)
	}
	if len(execOrder) != 4 || execOrder[2] != "scoop:main/pwsh" || execOrder[3] != "choco:microsoft-windows-terminal" {
		t.Errorf("expected deferred packages to execute in Phase 2, got order: %v", execOrder)
	}
}

func TestFailedManagerBlocksDependents(t *testing.T) {
	a := &mockUpgradeManager{name: "a", err: errors.New("failed")}
	b := &mockUpgradeManager{name: "b"}
	r := pm.NewRegistry(a, b)
	r.Settings = map[string]pm.ManagerSettings{"b": {After: []string{"a"}}}
	summary := NewExecutor(r, nil, nil).Execute(t.Context(), NewPlan(r, []pm.PackageUpdate{{ManagerName: "b", Id: "two"}, {ManagerName: "a", Id: "one"}}, nil))
	if len(b.upgraded) > 0 || len(a.upgraded) != 1 || summary.Failed != 2 {
		t.Fatal(summary)
	}
}

type mockBulkAndExactManager struct {
	mockBulkUpgradeManager
	exactCalls []string
	installed  map[string]string
	onUpgrade  func(id string)
}

func (m *mockBulkAndExactManager) UpgradePackage(ctx context.Context, id string) error {
	err := m.mockBulkUpgradeManager.UpgradePackage(ctx, id)
	if m.onUpgrade != nil {
		m.onUpgrade(id)
	}
	return err
}

func (m *mockBulkAndExactManager) UpgradeTo(_ context.Context, id, v string) error {
	m.exactCalls = append(m.exactCalls, id+"="+v)
	if m.installed != nil {
		m.installed[id] = v
	}
	return m.err
}

func (m *mockBulkAndExactManager) UpgradePackages(ctx context.Context, ids []string) error {
	if err := m.mockBulkUpgradeManager.UpgradePackages(ctx, ids); err != nil {
		return err
	}
	for _, id := range ids {
		if m.installed != nil {
			m.installed[id] = "2.0.0"
		}
	}
	return nil
}

func (m *mockBulkAndExactManager) ListInstalled(ctx context.Context) ([]pm.InstalledPackage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []pm.InstalledPackage
	for id, v := range m.installed {
		out = append(out, pm.InstalledPackage{ID: id, Version: v, ManagerName: m.name})
	}
	return out, nil
}

func TestExecutor_BulkWhenUnconstrainedAndExactWhenRequired(t *testing.T) {
	mgr := &mockBulkAndExactManager{
		mockBulkUpgradeManager: mockBulkUpgradeManager{mockUpgradeManager: mockUpgradeManager{name: "choco", available: true}},
		installed:              map[string]string{"a": "1.0.0", "b": "1.0.0"},
	}
	reg := pm.NewRegistry(mgr)

	plan := NewPlan(reg, []pm.PackageUpdate{
		{Id: "a", ManagerName: "choco", Version: "1.0.0", AvailableVersion: "2.0.0"},
		{Id: "b", ManagerName: "choco", Version: "1.0.0", AvailableVersion: "2.0.0"},
	}, nil)
	summary := NewExecutor(reg, nil, nil).Execute(t.Context(), plan)
	if summary.Succeeded != 2 || len(mgr.bulk) != 2 || len(mgr.exactCalls) != 0 {
		t.Fatalf("expected unconstrained batch to use bulk, got summary=%+v bulk=%v exact=%v", summary, mgr.bulk, mgr.exactCalls)
	}

	// Exact requirement forces UpgradeTo
	mgr.bulk = nil
	mgr.exactCalls = nil
	mgr.installed = map[string]string{"a": "1.0.0", "b": "1.0.0"}
	exactMap, err := ResolveExactTargets(reg, plan.Targets, nil, "patch", true, false)
	if err != nil {
		t.Fatalf("ResolveExactTargets failed: %v", err)
	}
	plan.ExactTargets = exactMap
	summary = NewExecutor(reg, nil, nil).Execute(t.Context(), plan)
	if summary.Succeeded != 2 || len(mgr.bulk) != 0 || len(mgr.exactCalls) != 2 {
		t.Fatalf("expected constrained batch to use UpgradeTo, got summary=%+v bulk=%v exact=%v", summary, mgr.bulk, mgr.exactCalls)
	}
}

func TestExecutor_CancelPreservesSucceededVerification(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	lw := &mockCancelListerManager{
		mockCancelAndIOManager: mockCancelAndIOManager{
			mockUpgradeManager: mockUpgradeManager{name: "brew", available: true},
		},
		installed: map[string]string{"pkg1": "1.0.0", "pkg2": "1.0.0"},
	}
	lw.onUpgrade = func(id string) {
		if id == "pkg1" {
			lw.installed["pkg1"] = "2.0.0"
			cancel()
		}
	}
	reg := pm.NewRegistry(lw)
	summary := NewExecutor(reg, nil, nil).Execute(ctx, &Plan{
		Targets: []pm.PackageUpdate{
			{Id: "pkg1", ManagerName: "brew", Version: "1.0.0", AvailableVersion: "2.0.0"},
			{Id: "pkg2", ManagerName: "brew", Version: "1.0.0", AvailableVersion: "2.0.0"},
		},
	})
	if summary.Succeeded != 1 || summary.Failed != 0 || summary.Skipped != 1 {
		t.Fatalf("expected 1 succeeded and 1 canceled without verification failure, got %+v", summary)
	}
}

type mockCancelListerManager struct {
	mockCancelAndIOManager
	installed map[string]string
}

func (m *mockCancelListerManager) ListInstalled(ctx context.Context) ([]pm.InstalledPackage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []pm.InstalledPackage
	for id, v := range m.installed {
		out = append(out, pm.InstalledPackage{ID: id, Version: v, ManagerName: m.name})
	}
	return out, nil
}

func TestTransitiveManagerOrderingWithMissingMiddle(t *testing.T) {
	var order []string
	a := &mockCancelAndIOManager{
		mockUpgradeManager: mockUpgradeManager{name: "a", available: true},
		onUpgrade:          func(id string) { order = append(order, "a:"+id) },
	}
	b := &mockCancelAndIOManager{
		mockUpgradeManager: mockUpgradeManager{name: "b", available: true},
	}
	c := &mockCancelAndIOManager{
		mockUpgradeManager: mockUpgradeManager{name: "c", available: true},
		onUpgrade:          func(id string) { order = append(order, "c:"+id) },
	}
	r := pm.NewRegistry(a, b, c)
	r.Settings = map[string]pm.ManagerSettings{
		"c": {After: []string{"b"}},
		"b": {After: []string{"a"}},
	}
	plan := NewPlan(r, []pm.PackageUpdate{
		{ManagerName: "c", Id: "pkgC"},
		{ManagerName: "a", Id: "pkgA"},
	}, nil)
	summary := NewExecutor(r, nil, nil).Execute(t.Context(), plan)
	if summary.Succeeded != 2 || len(order) != 2 || order[0] != "a:pkgA" || order[1] != "c:pkgC" {
		t.Fatalf("expected a before c via transitive b, got summary=%+v order=%v", summary, order)
	}

	// Failure in a blocks c even though b has no targets
	a.err = errors.New("boom")
	order = nil
	summary = NewExecutor(r, nil, nil).Execute(t.Context(), plan)
	if summary.Failed != 2 || len(order) != 1 || order[0] != "a:pkgA" {
		t.Fatalf("expected a failure to block c transitively, got summary=%+v order=%v", summary, order)
	}
}

type observedVersionManager struct {
	mockBulkAndExactManager
	actual string
}

func (m *observedVersionManager) ListInstalled(context.Context) ([]pm.InstalledPackage, error) {
	return []pm.InstalledPackage{{ID: "sample", Version: m.actual}}, nil
}

func TestExecutorVerificationEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, expected, actual string
		exact                  bool
		wantError              string
	}{
		{"different local build", "2.0+cpu", "2.0+gpu", true, "expected 2.0+cpu"},
		{"same local build", "2.0+cpu", "2.0+cpu", true, ""},
		{"newer exact", "2.0", "2.1", true, "expected 2.0"},
		{"newer unconstrained", "2.0", "2.1", false, ""},
		{"unknown", "", "unknown", false, "cannot verify"},
		{"blank", "", "", false, "cannot verify"},
		{"padded unknown", "", " UNKNOWN ", false, "cannot verify"},
		{"padded unknown preserves expected", "2.0", " UNKNOWN ", false, "cannot verify"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &observedVersionManager{actual: tc.actual}
			m.name, m.available = "uv", true
			reg := pm.NewRegistry(m)
			plan := NewPlan(reg, []pm.PackageUpdate{{ManagerName: m.name, Id: "sample", Version: "1.0", AvailableVersion: tc.expected}}, nil)
			plan.RequireExact = tc.exact
			s := NewExecutor(reg, nil, nil).Execute(t.Context(), plan)
			if tc.wantError == "" {
				if s.Succeeded != 1 {
					t.Fatalf("expected success: %+v", s)
				}
			} else {
				if s.Failed != 1 || s.Succeeded != 0 || s.Results[0].Error == nil || !strings.Contains(s.Results[0].Error.Error(), tc.wantError) {
					t.Fatalf("expected failure containing %q: %+v", tc.wantError, s)
				}
				if tc.wantError == "cannot verify" && s.Results[0].Package.AvailableVersion != tc.expected {
					t.Fatalf("expected AvailableVersion preserved as %q on unverifiable result, got %q", tc.expected, s.Results[0].Package.AvailableVersion)
				}
			}
		})
	}
}
