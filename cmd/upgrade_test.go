package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/exitcodes"
	"github.com/karan-banwasi/patchwork/internal/history"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/upgrade"
)

func TestUpgradeCmd_InteractiveWithMockSelector(t *testing.T) {
	mockMgr := &mockUpgradeManager{
		name: "mockpm",
		updates: []pm.PackageUpdate{
			{Id: "pkg.one", Name: "PkgOne", Version: "1.0", AvailableVersion: "2.0", ManagerName: "mockpm"},
			{Id: "pkg.two", Name: "PkgTwo", Version: "2.0", AvailableVersion: "3.0", ManagerName: "mockpm"},
		},
	}
	registryOverride = pm.NewRegistry(mockMgr)
	t.Cleanup(func() { registryOverride = nil })

	// Select only the second package (index 1: pkg.two)
	mockSel := &MockMultiSelector{SelectedIndices: []int{1}}
	SetDefaultSelectorForTest(mockSel)
	t.Cleanup(func() { SetDefaultSelectorForTest(nil) })

	var stdout, stderr bytes.Buffer
	cmd := NewRootCmd()
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"upgrade", "--no-refresh"})

	err := cmd.Execute()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(mockMgr.upgradedIDs) != 1 || mockMgr.upgradedIDs[0] != "pkg.two" {
		t.Errorf("expected only pkg.two upgraded, got: %v", mockMgr.upgradedIDs)
	}
}

func TestUpgradeCmd_InteractiveCanceled(t *testing.T) {
	mockMgr := &mockUpgradeManager{
		name: "mockpm",
		updates: []pm.PackageUpdate{
			{Id: "pkg.one", Name: "PkgOne", Version: "1.0", AvailableVersion: "2.0", ManagerName: "mockpm"},
		},
	}
	registryOverride = pm.NewRegistry(mockMgr)
	t.Cleanup(func() { registryOverride = nil })

	mockSel := &MockMultiSelector{Err: ErrSelectionCanceled}
	SetDefaultSelectorForTest(mockSel)
	t.Cleanup(func() { SetDefaultSelectorForTest(nil) })

	var stdout, stderr bytes.Buffer
	cmd := NewRootCmd()
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"upgrade", "--no-refresh"})

	err := cmd.Execute()
	if err == nil {
		t.Fatalf("expected error on canceled selection, got nil")
	}
	exitCode := exitcodes.Determine(context.Background(), err)
	if exitCode != exitcodes.ExitCanceled {
		t.Errorf("expected exit code %d (ExitCanceled), got: %d", exitcodes.ExitCanceled, exitCode)
	}
	if !strings.Contains(stdout.String(), "Selection canceled.") {
		t.Errorf("expected cancellation message, got: %s", stdout.String())
	}
	if len(mockMgr.upgradedIDs) != 0 {
		t.Errorf("expected no packages upgraded, got: %v", mockMgr.upgradedIDs)
	}
}

func TestUpgradeCmd_JsonRequiresAllOrArgs(t *testing.T) {
	mockMgr := &mockUpgradeManager{name: "mockpm"}
	registryOverride = pm.NewRegistry(mockMgr)
	t.Cleanup(func() { registryOverride = nil })

	cmd := NewRootCmd()
	cmd.SetArgs([]string{"upgrade", "--json"})
	err := cmd.Execute()
	if err == nil {
		t.Fatalf("expected error when --json used without --all or args, got nil")
	}
	if !strings.Contains(err.Error(), "--json requires either --all or explicit package IDs") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestUpgradeCmd_JsonDryRun(t *testing.T) {
	mockMgr := &mockUpgradeManager{
		name: "mockpm",
		updates: []pm.PackageUpdate{
			{Id: "pkg.one", Name: "PkgOne", Version: "1.0", AvailableVersion: "2.0", ManagerName: "mockpm"},
		},
	}
	registryOverride = pm.NewRegistry(mockMgr)
	t.Cleanup(func() { registryOverride = nil })

	var stdout, stderr bytes.Buffer
	cmd := NewRootCmd()
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"upgrade", "--all", "--dry-run", "--json", "--no-refresh"})

	err := cmd.Execute()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var summary upgrade.JSONSummary
	if err := json.Unmarshal(stdout.Bytes(), &summary); err != nil {
		t.Fatalf("failed to unmarshal JSON output (%v):\n%s", err, stdout.String())
	}
	if summary.SchemaVersion != "1.0.0" {
		t.Errorf("expected schema_version 1.0.0, got %q", summary.SchemaVersion)
	}
	if !summary.DryRun {
		t.Errorf("expected dry_run to be true in JSON output")
	}
	if len(summary.Results) != 1 || summary.Results[0].Package.ID != "pkg.one" {
		t.Errorf("unexpected results in JSON: %+v", summary.Results)
	}
}

func TestUpgradeCmd_JsonExecution(t *testing.T) {
	mockMgr := &mockUpgradeManager{
		name: "mockpm",
		updates: []pm.PackageUpdate{
			{Id: "pkg.one", Name: "PkgOne", Version: "1.0", AvailableVersion: "2.0", ManagerName: "mockpm"},
		},
	}
	registryOverride = pm.NewRegistry(mockMgr)
	t.Cleanup(func() { registryOverride = nil })

	var stdout, stderr bytes.Buffer
	cmd := NewRootCmd()
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"upgrade", "--all", "--json", "--no-refresh"})

	err := cmd.Execute()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var summary upgrade.JSONSummary
	if err := json.Unmarshal(stdout.Bytes(), &summary); err != nil {
		t.Fatalf("failed to unmarshal JSON output (%v):\n%s", err, stdout.String())
	}
	if summary.SchemaVersion != "1.0.0" {
		t.Errorf("expected schema_version 1.0.0, got %q", summary.SchemaVersion)
	}
	if summary.DryRun {
		t.Errorf("expected dry_run to be false in execution JSON output")
	}
	if summary.Total != 1 || summary.Succeeded != 1 {
		t.Errorf("unexpected summary counts: total=%d, succeeded=%d", summary.Total, summary.Succeeded)
	}
}

func TestUpgradeCmd_MutuallyExclusiveAllAndArg(t *testing.T) {
	cmd := NewRootCmd()
	cmd.SetArgs([]string{"upgrade", "--all", "Some.Package"})
	err := cmd.Execute()
	if err == nil {
		t.Fatalf("expected error when combining --all and package argument, got nil")
	}
	if !strings.Contains(err.Error(), "mutually exclusive") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestUpgradeCmd_UnknownManager(t *testing.T) {
	cmd := NewRootCmd()
	cmd.SetArgs([]string{"upgrade", "Some.Package", "-m", "unknown-mgr"})
	err := cmd.Execute()
	if err == nil {
		t.Fatalf("expected error for unknown manager, got nil")
	}
	if !strings.Contains(err.Error(), "unknown package manager") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestUpgradeCmd_MutuallyExclusiveByManagerAndArg(t *testing.T) {
	cmd := NewRootCmd()
	cmd.SetArgs([]string{"upgrade", "--by-manager", "Some.Package"})
	err := cmd.Execute()
	if err == nil {
		t.Fatalf("expected error when combining --by-manager and package argument, got nil")
	}
	if !strings.Contains(err.Error(), "mutually exclusive") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestOrderSelectedPackages_DefersShellAndTerminal(t *testing.T) {
	mockMgr := &mockUpgradeManager{name: "winget"}
	registryOverride = pm.NewRegistry(mockMgr)
	t.Cleanup(func() { registryOverride = nil })

	input := []pm.PackageUpdate{
		{Id: "Microsoft.PowerShell", Name: "PowerShell", ManagerName: "winget"},
		{Id: "Git.Git", Name: "Git", ManagerName: "winget"},
		{Id: "Microsoft.WindowsTerminal", Name: "Windows Terminal", ManagerName: "winget"},
		{Id: "OpenJS.NodeJS.LTS", Name: "Node.js LTS", ManagerName: "winget"},
	}

	ordered := upgrade.OrderTargets(registryOverride, input)
	expectedOrder := []string{
		"Git.Git",
		"OpenJS.NodeJS.LTS",
		"Microsoft.PowerShell",
		"Microsoft.WindowsTerminal",
	}

	if len(ordered) != len(expectedOrder) {
		t.Fatalf("expected %d packages, got %d", len(expectedOrder), len(ordered))
	}
	for i, exp := range expectedOrder {
		if ordered[i].Id != exp {
			t.Errorf("at index %d: expected %q, got %q", i, exp, ordered[i].Id)
		}
	}
}

func TestFilterPins_SkipsPinnedUnlessForced(t *testing.T) {
	tmpCfg := t.TempDir() + "/config.json"
	t.Setenv("PATCHWORK_CONFIG", tmpCfg)

	cmd := NewRootCmd()
	cmd.SetArgs([]string{"pin", "winget:Git.Git"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("failed to pin: %v", err)
	}

	targets := []pm.PackageUpdate{
		{Id: "Git.Git", Name: "Git", ManagerName: "winget"},
		{Id: "Git.Git", Name: "Git", ManagerName: "scoop"},
	}

	allowed, skipped, err := upgrade.FilterPins(targets, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(allowed) != 1 || allowed[0].ManagerName != "scoop" {
		t.Errorf("expected only scoop Git.Git to be allowed, got: %+v", allowed)
	}
	if len(skipped) != 1 || skipped[0].Status != upgrade.StatusSkippedPinned {
		t.Errorf("expected winget Git.Git to be Skipped (pinned), got: %+v", skipped)
	}

	allowedForced, skippedForced, err := upgrade.FilterPins(targets, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(allowedForced) != 2 || len(skippedForced) != 0 {
		t.Errorf("expected all targets allowed when ignorePins=true, got allowed=%d, skipped=%d", len(allowedForced), len(skippedForced))
	}
}

func TestFilterPins_CorruptConfigFailsClosed(t *testing.T) {
	tmpCfg := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("PATCHWORK_CONFIG", tmpCfg)

	if err := os.WriteFile(tmpCfg, []byte("{ bad-json: 123"), 0600); err != nil {
		t.Fatalf("failed to write corrupt config: %v", err)
	}

	targets := []pm.PackageUpdate{
		{Id: "Git.Git", Name: "Git", ManagerName: "winget"},
	}

	_, _, err := upgrade.FilterPins(targets, false)
	if err == nil {
		t.Fatalf("expected error from FilterPins on corrupt config, got nil")
	}
	if !strings.Contains(err.Error(), "cannot verify pinned packages") {
		t.Errorf("expected fail-closed error message, got: %v", err)
	}

	// Forced override succeeds
	allowed, _, err := upgrade.FilterPins(targets, true)
	if err != nil {
		t.Fatalf("expected forced FilterPins to succeed, got: %v", err)
	}
	if len(allowed) != 1 {
		t.Errorf("expected 1 allowed target, got %d", len(allowed))
	}
}

func TestUpgradeCmd_DisabledManagerRejectedWithPackageArg(t *testing.T) {
	mockMgr := &mockUpgradeManager{name: "winget"}
	reg := pm.NewRegistry(mockMgr)
	reg.SetDisabled([]string{"winget"})
	registryOverride = reg
	t.Cleanup(func() { registryOverride = nil })

	cmd := NewRootCmd()
	cmd.SetArgs([]string{"upgrade", "Git.Git", "-m", "winget", "--dry-run"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "disabled in configuration") {
		t.Fatalf("expected disabled manager error when upgrading explicit package with -m, got: %v", err)
	}
}

func TestUpgradeCmd_AcceptAgreementsNotice(t *testing.T) {
	var buf bytes.Buffer
	pkgs := []pm.PackageUpdate{
		{Id: "Git.Git", Name: "Git", ManagerName: "winget"},
	}

	// When acceptAgreements is true, prints notice
	maybePrintWingetAgreementsNotice(&buf, pkgs, true)
	if !strings.Contains(buf.String(), "Notice: Automatically accepting Winget package and source agreements") {
		t.Errorf("expected agreement notice, got: %s", buf.String())
	}

	// When acceptAgreements is false, does not print notice
	buf.Reset()
	maybePrintWingetAgreementsNotice(&buf, pkgs, false)
	if buf.Len() != 0 {
		t.Errorf("expected no notice when acceptAgreements=false, got: %s", buf.String())
	}

	// When no winget packages are present, does not print notice
	buf.Reset()
	nonWinget := []pm.PackageUpdate{
		{Id: "git", Name: "git", ManagerName: "brew"},
	}
	maybePrintWingetAgreementsNotice(&buf, nonWinget, true)
	if buf.Len() != 0 {
		t.Errorf("expected no notice for non-winget packages, got: %s", buf.String())
	}
}

func TestUpgradeCmd_DefaultTimeoutIsZero(t *testing.T) {
	cmd := newUpgradeCmd()
	f := cmd.Flags().Lookup("timeout")
	if f == nil {
		t.Fatalf("expected --timeout flag to exist")
	}
	if f.DefValue != "0s" && f.DefValue != "0" {
		t.Errorf("expected default timeout to be 0s, got: %s", f.DefValue)
	}
}

type mockUpgradeManager struct {
	name        string
	updates     []pm.PackageUpdate
	upgradedIDs []string
}

func (m *mockUpgradeManager) Name() string                         { return m.name }
func (m *mockUpgradeManager) Aliases() []string                    { return nil }
func (m *mockUpgradeManager) IsAvailable(ctx context.Context) bool { return true }
func (m *mockUpgradeManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	return m.updates, nil
}

func (m *mockUpgradeManager) UpgradePackage(ctx context.Context, id string) error {
	m.upgradedIDs = append(m.upgradedIDs, id)
	return nil
}

func (m *mockUpgradeManager) ValidateID(id string) error { return nil }
func (m *mockUpgradeManager) ShouldDefer(id string) bool {
	lower := strings.ToLower(id)
	return strings.Contains(lower, "powershell") || strings.Contains(lower, "terminal")
}

func TestUpgradeCmd_DryRunAllPlan(t *testing.T) {
	mockMgr := &mockUpgradeManager{
		name: "mockpm",
		updates: []pm.PackageUpdate{
			{Id: "pkg.one", Name: "PkgOne", Version: "1.0", AvailableVersion: "2.0", ManagerName: "mockpm"},
			{Id: "pkg.two", Name: "PkgTwo", Version: "2.0", AvailableVersion: "3.0", ManagerName: "mockpm"},
		},
	}
	registryOverride = pm.NewRegistry(mockMgr)
	t.Cleanup(func() { registryOverride = nil })

	var stdout, stderr bytes.Buffer
	cmd := NewRootCmd()
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"upgrade", "--all", "--dry-run", "--no-refresh"})

	err := cmd.Execute()
	if err != nil {
		t.Fatalf("expected dry-run upgrade to succeed, got: %v", err)
	}

	outStr := stdout.String()
	if !strings.Contains(outStr, "[Dry Run] Would upgrade 2 package(s):") {
		t.Errorf("expected dry run header, got: %s", outStr)
	}
	if !strings.Contains(outStr, "=== Upgrade Summary ===") {
		t.Errorf("expected upgrade summary table, got: %s", outStr)
	}
	if !strings.Contains(outStr, "Dry-Run") {
		t.Errorf("expected Dry-Run status in summary table, got: %s", outStr)
	}

	if len(mockMgr.upgradedIDs) != 0 {
		t.Errorf("expected 0 packages upgraded during dry-run, got: %v", mockMgr.upgradedIDs)
	}
}

type mockOptionsManager struct {
	mockUpgradeManager
	configuredOpts pm.UpgradeOptions
}

func (m *mockOptionsManager) ConfigureOptions(opts pm.UpgradeOptions) {
	m.configuredOpts = opts
}

func TestUpgradeCmd_DefaultFlagsMerging(t *testing.T) {
	tmpCfg := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("PATCHWORK_CONFIG", tmpCfg)

	fVal := false
	tVal := true
	cfg := &config.Config{
		Defaults: config.DefaultsConfig{
			AcceptAgreements: &fVal,
			TrustRepository:  &tVal,
			Timeout:          "15s",
		},
	}
	if err := cfg.SaveTo(tmpCfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	mockMgr := &mockOptionsManager{
		mockUpgradeManager: mockUpgradeManager{
			name: "mockpm",
			updates: []pm.PackageUpdate{
				{Id: "pkg.one", Name: "PkgOne", Version: "1.0", AvailableVersion: "2.0", ManagerName: "mockpm"},
			},
		},
	}
	registryOverride = pm.NewRegistry(mockMgr)
	t.Cleanup(func() { registryOverride = nil })

	// Run without explicit flags: defaults from config should apply
	cmd := NewRootCmd()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"upgrade", "--all", "--dry-run", "--no-refresh"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("upgrade execute: %v", err)
	}

	if mockMgr.configuredOpts.AcceptAgreements != false {
		t.Errorf("expected AcceptAgreements to be false from config default, got: %v", mockMgr.configuredOpts.AcceptAgreements)
	}
	if mockMgr.configuredOpts.TrustRepository != true {
		t.Errorf("expected TrustRepository to be true from config default, got: %v", mockMgr.configuredOpts.TrustRepository)
	}

	// Run with explicit flag overriding config: --accept-agreements
	mockMgr.configuredOpts = pm.UpgradeOptions{}
	cmd2 := NewRootCmd()
	cmd2.SetOut(&stdout)
	cmd2.SetErr(&stderr)
	cmd2.SetArgs([]string{"upgrade", "--all", "--dry-run", "--no-refresh", "--accept-agreements"})

	if err := cmd2.Execute(); err != nil {
		t.Fatalf("upgrade execute: %v", err)
	}

	if mockMgr.configuredOpts.AcceptAgreements != true {
		t.Errorf("expected explicit CLI flag --accept-agreements to override config default, got: %v", mockMgr.configuredOpts.AcceptAgreements)
	}
}

func TestUpgradeCmd_YesBypassesSelector(t *testing.T) {
	mockMgr := &mockUpgradeManager{
		name: "npm",
		updates: []pm.PackageUpdate{
			{Id: "pkg-a", Name: "pkg-a", Version: "1.0.0", AvailableVersion: "1.0.1", ManagerName: "npm"},
			{Id: "pkg-b", Name: "pkg-b", Version: "1.0.0", AvailableVersion: "1.1.0", ManagerName: "npm"},
		},
	}
	registryOverride = pm.NewRegistry(mockMgr)
	t.Cleanup(func() { registryOverride = nil })

	// Selector would fail/cancel if invoked
	SetDefaultSelectorForTest(&MockMultiSelector{Err: ErrSelectionCanceled})
	t.Cleanup(func() { SetDefaultSelectorForTest(nil) })

	var stdout, stderr bytes.Buffer
	cmd := NewRootCmd()
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"upgrade", "--yes", "--no-refresh"})

	if err := cmd.Execute(); err != nil {
		t.Fatalf("expected upgrade --yes to succeed without invoking selector, got: %v", err)
	}

	if len(mockMgr.upgradedIDs) != 2 {
		t.Errorf("expected both packages upgraded with --yes, got: %v", mockMgr.upgradedIDs)
	}
}

type versionedTestManager struct{ *mockUpgradeManager }

func (m versionedTestManager) UpgradeTo(ctx context.Context, id, v string) error {
	return m.UpgradePackage(ctx, id)
}

func TestUpgradeCmd_PoliciesChangelogAndConcurrency(t *testing.T) {
	tmpCfg := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("PATCHWORK_CONFIG", tmpCfg)

	cfg := &config.Config{
		Defaults: config.DefaultsConfig{
			Level:   "minor",
			Exclude: []string{"cargo:*skip*"},
		},
	}
	if err := cfg.SaveTo(tmpCfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	npmMgr := &mockUpgradeManager{
		name: "npm",
		updates: []pm.PackageUpdate{
			{Id: "eslint", Name: "eslint", Version: "8.0.0", AvailableVersion: "9.0.0", ManagerName: "npm"},     // major -> skipped
			{Id: "prettier", Name: "prettier", Version: "3.0.0", AvailableVersion: "3.1.0", ManagerName: "npm"}, // minor -> allowed
		},
	}
	cargoMgr := &mockUpgradeManager{
		name: "cargo",
		updates: []pm.PackageUpdate{
			{Id: "skip-me", Name: "skip-me", Version: "1.0.0", AvailableVersion: "1.0.1", ManagerName: "cargo"},   // excluded -> skipped
			{Id: "ripgrep", Name: "ripgrep", Version: "14.0.0", AvailableVersion: "14.0.1", ManagerName: "cargo"}, // patch -> allowed
		},
	}
	registryOverride = pm.NewRegistry(versionedTestManager{npmMgr}, versionedTestManager{cargoMgr})
	t.Cleanup(func() { registryOverride = nil })

	// 1. Dry-run with --yes, --changelog, and config defaults
	var stdout, stderr bytes.Buffer
	cmd := NewRootCmd()
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"upgrade", "-y", "--dry-run", "--changelog", "--no-refresh"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, "=== Changelog Preview ===") || !strings.Contains(out, "https://www.npmjs.com/package/prettier") {
		t.Errorf("expected changelog preview in dry-run output:\n%s", out)
	}
	if !strings.Contains(out, "Skipped (level)") || !strings.Contains(out, "Skipped (excluded)") {
		t.Errorf("expected policy skip statuses in summary:\n%s", out)
	}
	if len(npmMgr.upgradedIDs) != 0 || len(cargoMgr.upgradedIDs) != 0 {
		t.Errorf("expected no upgrades in dry-run")
	}

	// 2. Actual execution with -y -j 2 --json
	stdout.Reset()
	cmd2 := NewRootCmd()
	cmd2.SetOut(&stdout)
	cmd2.SetErr(&stderr)
	cmd2.SetArgs([]string{"upgrade", "-y", "-j", "2", "--json", "--no-refresh"})
	if err := cmd2.Execute(); err != nil {
		t.Fatalf("upgrade -y -j 2 --json failed: %v", err)
	}

	var summary upgrade.JSONSummary
	if err := json.Unmarshal(stdout.Bytes(), &summary); err != nil {
		t.Fatalf("unmarshal json: %v\n%s", err, stdout.String())
	}
	if summary.Succeeded != 2 || summary.Skipped != 2 || summary.Total != 4 {
		t.Errorf("unexpected summary counts: %+v", summary)
	}
	if len(npmMgr.upgradedIDs) != 1 || npmMgr.upgradedIDs[0] != "prettier" {
		t.Errorf("expected only prettier upgraded for npm, got %v", npmMgr.upgradedIDs)
	}
	if len(cargoMgr.upgradedIDs) != 1 || cargoMgr.upgradedIDs[0] != "ripgrep" {
		t.Errorf("expected only ripgrep upgraded for cargo, got %v", cargoMgr.upgradedIDs)
	}
}

func TestUpgradeCmd_ByManagerCancelAndCacheInvalidation(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("PATCHWORK_CONFIG", filepath.Join(tmpDir, "config.json"))
	t.Setenv("PATCHWORK_HISTORY", filepath.Join(tmpDir, "history.jsonl"))
	cachePath := filepath.Join(tmpDir, "cache.json")
	t.Setenv("PATCHWORK_CACHE", cachePath)

	mockMgr := &mockUpgradeManager{
		name: "mockpm",
		updates: []pm.PackageUpdate{
			{Id: "pkg.one", Name: "PkgOne", Version: "1.0", AvailableVersion: "2.0", ManagerName: "mockpm"},
		},
	}
	registryOverride = pm.NewRegistry(mockMgr)
	t.Cleanup(func() { registryOverride = nil })

	// 1. --by-manager cancellation returns ExitCanceled (3)
	SetDefaultSelectorForTest(&MockMultiSelector{Err: ErrSelectionCanceled})
	t.Cleanup(func() { SetDefaultSelectorForTest(nil) })

	var stdout, stderr bytes.Buffer
	cmdCancel := NewRootCmd()
	cmdCancel.SetOut(&stdout)
	cmdCancel.SetErr(&stderr)
	cmdCancel.SetArgs([]string{"upgrade", "--by-manager", "--no-refresh"})
	err := cmdCancel.Execute()
	if err == nil {
		t.Fatalf("expected error on canceled --by-manager selection, got nil")
	}
	if code := exitcodes.Determine(context.Background(), err); code != exitcodes.ExitCanceled {
		t.Errorf("expected ExitCanceled (%d), got %d", exitcodes.ExitCanceled, code)
	}

	// 2. Successful upgrade removes update cache file
	SetDefaultSelectorForTest(nil)
	if err := config.SaveUpdateCache(mockMgr.updates); err != nil {
		t.Fatalf("failed to seed update cache: %v", err)
	}
	if _, statErr := os.Stat(cachePath); statErr != nil {
		t.Fatalf("expected seeded cache file to exist: %v", statErr)
	}

	stdout.Reset()
	cmdExec := NewRootCmd()
	cmdExec.SetOut(&stdout)
	cmdExec.SetErr(&stderr)
	cmdExec.SetArgs([]string{"upgrade", "-y", "--no-refresh"})
	if err := cmdExec.Execute(); err != nil {
		t.Fatalf("upgrade -y failed: %v", err)
	}
	if _, statErr := os.Stat(cachePath); !os.IsNotExist(statErr) {
		t.Errorf("expected update cache to be removed after successful upgrade, stat err: %v", statErr)
	}
}

type validatingUpgradeManager struct {
	mockUpgradeManager
}

func (v *validatingUpgradeManager) ValidateID(id string) error {
	return pm.ValidateGenericID(id)
}

func TestUpgradeCmd_MediumValidationDedupAndPinMessage(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.json")
	t.Setenv("PATCHWORK_CONFIG", cfgPath)
	t.Setenv("PATCHWORK_HISTORY", filepath.Join(tmpDir, "history.jsonl"))

	mockMgr := &validatingUpgradeManager{
		mockUpgradeManager: mockUpgradeManager{
			name: "winget",
			updates: []pm.PackageUpdate{
				{Id: "Git.Git", Name: "Git", Version: "2.40.0", AvailableVersion: "2.41.0", ManagerName: "winget"},
			},
		},
	}
	registryOverride = pm.NewRegistry(mockMgr)
	t.Cleanup(func() { registryOverride = nil })

	// 1. Invalid ID fails even under --dry-run with -m
	badCmd := NewRootCmd()
	badCmd.SetArgs([]string{"upgrade", "-m", "winget", "../evil", "--dry-run"})
	if err := badCmd.Execute(); err == nil {
		t.Fatalf("expected invalid ID to fail even on --dry-run")
	}

	// 2. Duplicate CLI IDs are deduplicated when upgrading
	dupCmd := NewRootCmd()
	dupCmd.SetOut(&bytes.Buffer{})
	dupCmd.SetErr(&bytes.Buffer{})
	dupCmd.SetArgs([]string{"upgrade", "-m", "winget", "Git.Git", "git.git", "-y"})
	if err := dupCmd.Execute(); err != nil {
		t.Fatalf("dedup upgrade failed: %v", err)
	}
	if len(mockMgr.upgradedIDs) != 1 {
		t.Errorf("expected 1 upgrade call after dedup, got %v", mockMgr.upgradedIDs)
	}

	// 3. Pin + notFound reports only the pinned package in the error message
	_ = os.WriteFile(cfgPath, []byte(`{"pinned_packages":["winget:Git.Git"]}`), 0600)
	pinErrCmd := NewRootCmd()
	pinErrCmd.SetOut(&bytes.Buffer{})
	pinErrCmd.SetErr(&bytes.Buffer{})
	pinErrCmd.SetArgs([]string{"upgrade", "Git.Git", "Missing.Pkg", "-y"})
	err := pinErrCmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "Git.Git") || strings.Contains(err.Error(), "Missing.Pkg") {
		t.Errorf("expected pinned error mentioning only Git.Git, got: %v", err)
	}
}

type mockDetailedBulkCmdManager struct {
	mockUpgradeManager
}

func (m *mockDetailedBulkCmdManager) UpgradePackagesDetailed(ctx context.Context, ids []string) ([]pm.BulkPackageResult, error) {
	return pm.RunDetailedBulk(ctx, ids, m.ValidateID,
		func(context.Context, []string) error { return errors.New("bulk failed") },
		func(_ context.Context, id string) error {
			if id == "bad.pkg" {
				return errors.New("bad.pkg failed")
			}
			m.upgradedIDs = append(m.upgradedIDs, id)
			return nil
		},
	)
}

func TestUpgradeCmd_DetailedBulkPartialFailurePreservesHistory(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("PATCHWORK_CONFIG", filepath.Join(tmpDir, "config.json"))
	t.Setenv("PATCHWORK_CACHE", filepath.Join(tmpDir, "cache.json"))
	histPath := filepath.Join(tmpDir, "history.jsonl")
	t.Setenv("PATCHWORK_HISTORY", histPath)

	mgr := &mockDetailedBulkCmdManager{
		mockUpgradeManager: mockUpgradeManager{
			name: "mockbulk",
			updates: []pm.PackageUpdate{
				{Id: "good.pkg", Name: "GoodPkg", Version: "1.0.0", AvailableVersion: "1.1.0", ManagerName: "mockbulk"},
				{Id: "bad.pkg", Name: "BadPkg", Version: "2.0.0", AvailableVersion: "2.1.0", ManagerName: "mockbulk"},
			},
		},
	}
	registryOverride = pm.NewRegistry(mgr)
	t.Cleanup(func() { registryOverride = nil })

	var stdout, stderr bytes.Buffer
	cmd := NewRootCmd()
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"upgrade", "--all", "--json", "--no-refresh"})

	err := cmd.Execute()
	if err == nil {
		t.Fatalf("expected ExitUpgradeFailure on partial failure, got nil")
	}

	var summary upgrade.JSONSummary
	if uErr := json.Unmarshal(stdout.Bytes(), &summary); uErr != nil {
		t.Fatalf("unmarshal JSON output failed: %v\n%s", uErr, stdout.String())
	}
	if summary.Succeeded != 1 || summary.Failed != 1 || summary.Total != 2 {
		t.Fatalf("expected 1 succeeded and 1 failed, got: %+v", summary)
	}

	entries, hErr := history.LoadAll()
	if hErr != nil {
		t.Fatalf("LoadAll history failed: %v", hErr)
	}
	if len(entries) != 1 || entries[0].Succeeded != 1 || entries[0].Failed != 1 {
		t.Fatalf("expected history to record 1 succeeded + 1 failed, got: %+v", entries)
	}
	statusByID := make(map[string]string, len(entries[0].Items))
	for _, it := range entries[0].Items {
		statusByID[it.ID] = it.Status
	}
	if statusByID["good.pkg"] != string(upgrade.StatusSucceeded) || statusByID["bad.pkg"] != string(upgrade.StatusFailed) {
		t.Errorf("expected good.pkg Succeeded and bad.pkg Failed in history, got: %+v", entries[0].Items)
	}
}
