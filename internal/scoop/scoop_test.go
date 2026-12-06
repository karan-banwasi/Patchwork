package scoop

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

func TestScoopManager_Name(t *testing.T) {
	mgr := NewScoopManager()
	if mgr.Name() != "scoop" {
		t.Errorf("expected manager name 'scoop', got %q", mgr.Name())
	}
	var _ pm.Manager = mgr // compile-time interface check
}

func TestParseScoopOutput_Standard(t *testing.T) {
	sampleOutput := `Scoop is up to date.
Updates are available for:

Name      Installed Version Latest Version Missing dependencies
----      ----------------- -------------- --------------------
git       2.40.0            2.41.0
neovim    0.8.3             0.9.0
`

	updates, err := parseScoopOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 2 {
		t.Fatalf("expected 2 updates, got %d", len(updates))
	}

	if updates[0].Name != "git" || updates[0].Id != "git" || updates[0].Version != "2.40.0" || updates[0].AvailableVersion != "2.41.0" || updates[0].ManagerName != "scoop" {
		t.Errorf("unexpected package 0 parse: %+v", updates[0])
	}

	if updates[1].Name != "neovim" || updates[1].Id != "neovim" || updates[1].Version != "0.8.3" || updates[1].AvailableVersion != "0.9.0" {
		t.Errorf("unexpected package 1 parse: %+v", updates[1])
	}
}

func TestParseScoopOutput_WithAnsi(t *testing.T) {
	sampleOutput := "\x1b[0m\x1b[2KScoop is up to date.\n" +
		"Name      Installed Version Latest Version\n" +
		"----      ----------------- --------------\n" +
		"vscode    1.77.3            1.78.0        \n"

	updates, err := parseScoopOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 1 {
		t.Fatalf("expected 1 update, got %d", len(updates))
	}

	if updates[0].Name != "vscode" || updates[0].Id != "vscode" || updates[0].Version != "1.77.3" || updates[0].AvailableVersion != "1.78.0" {
		t.Errorf("unexpected package parse: %+v", updates[0])
	}
}

func TestParseScoopOutput_NoUpdates(t *testing.T) {
	sampleOutput := "Everything is up to date."

	updates, err := parseScoopOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 0 {
		t.Fatalf("expected 0 updates, got %d", len(updates))
	}
}

func TestParseScoopOutput_LocaleIndependentNoUpdates(t *testing.T) {
	// Scoop output parser should not rely on English strings like "Everything is up to date."
	// Any non-tabular status text, non-English translation, or arbitrary status output with 0 rows
	// must cleanly return 0 updates and nil error.
	nonEnglishOutputs := []string{
		"Tous les paquets sont à jour.",
		"Alles ist auf dem neuesten Stand.",
		"すべてのパッケージは最新です。",
		"Все пакеты обновлены.",
		"Scoop status: OK",
	}

	for _, sample := range nonEnglishOutputs {
		updates, err := parseScoopOutput(sample)
		if err != nil {
			t.Errorf("unexpected error on non-English output %q: %v", sample, err)
		}
		if len(updates) != 0 {
			t.Errorf("expected 0 updates on non-English output %q, got %d", sample, len(updates))
		}
	}
}

func TestParseScoopOutput_Empty(t *testing.T) {
	updates, err := parseScoopOutput("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 0 {
		t.Fatalf("expected 0 updates, got %d", len(updates))
	}
}

func TestParseScoopOutput_LineFormat(t *testing.T) {
	sampleOutput := `
Updates are available for:
  curl: 7.88.1 -> 8.0.1
  7zip: 22.01 -> 23.01
`

	updates, err := parseScoopOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 2 {
		t.Fatalf("expected 2 updates, got %d", len(updates))
	}

	if updates[0].Name != "curl" || updates[0].Version != "7.88.1" || updates[0].AvailableVersion != "8.0.1" {
		t.Errorf("unexpected package 0 parse: %+v", updates[0])
	}
}

func TestParseScoopOutput_UTF8HeaderPrefix(t *testing.T) {
	// Multi-byte rune before header columns ensures rune-based offset matching works properly
	sampleOutput := "• Name      Installed Version Latest Version Info\n" +
		"  ----      ----------------- -------------- ----\n" +
		"  ripgrep   13.0.0            14.1.0         Outdated\n"

	updates, err := parseScoopOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(updates) != 1 {
		t.Fatalf("expected 1 update, got %d", len(updates))
	}
	if updates[0].Name != "ripgrep" || updates[0].Version != "13.0.0" || updates[0].AvailableVersion != "14.1.0" {
		t.Errorf("unexpected package parse with UTF-8 prefix: %+v", updates[0])
	}
}

func TestParseScoopOutput_FiltersHeldRemovedFailedAndBlankLatest(t *testing.T) {
	sampleOutput := "Name      Installed Version Latest Version Info\n" +
		"----      ----------------- -------------- ----\n" +
		"heldpkg   1.0.0             2.0.0          Held package\n" +
		"gonepkg   1.0.0                            Manifest removed\n" +
		"badpkg    1.0.0                            Install failed\n" +
		"deppkg    1.0.0             2.0.0          Deprecated\n" +
		"goodpkg   1.0.0             1.1.0\n"

	updates, err := parseScoopOutput(sampleOutput)
	if err != nil {
		t.Fatalf("parseScoopOutput failed: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "goodpkg" {
		t.Fatalf("expected only goodpkg, got: %+v", updates)
	}
}

func TestScoopManager_ShouldDefer(t *testing.T) {
	mgr := NewScoopManager()
	var _ pm.Deferrer = mgr

	deferCases := []string{
		"pwsh",
		"PWSH",
		"main/pwsh",
		"versions/pwsh-beta",
		"powershell",
		"extras/windows-terminal",
		"windows-terminal-preview",
		"  extras/Windows-Terminal  ",
	}
	for _, id := range deferCases {
		if !mgr.ShouldDefer(id) {
			t.Errorf("expected ShouldDefer(%q) to be true", id)
		}
	}

	nonDeferCases := []string{"git", "curl", "main/7zip", "posh-git", ""}
	for _, id := range nonDeferCases {
		if mgr.ShouldDefer(id) {
			t.Errorf("expected ShouldDefer(%q) to be false", id)
		}
	}
}

type scoopMockRunner struct {
	calls [][]string
}

func (m *scoopMockRunner) Run(_ context.Context, _ string, args []string, _ io.Reader, _, _ io.Writer) error {
	m.calls = append(m.calls, args)
	return nil
}

type scoopDetailedMockRunner struct {
	calls [][]string
}

func (m *scoopDetailedMockRunner) Run(_ context.Context, _ string, args []string, _ io.Reader, _, _ io.Writer) error {
	m.calls = append(m.calls, append([]string(nil), args...))
	if len(args) > 2 {
		return context.DeadlineExceeded // fail bulk call to trigger fallback
	}
	if len(args) == 2 && args[1] == "badpkg" {
		return context.Canceled
	}
	return nil
}

func TestScoopManager_BulkAndDetailed(t *testing.T) {
	mock := &scoopDetailedMockRunner{}
	mgr := NewScoopManager()
	mgr.runner = mock

	results, err := mgr.UpgradePackagesDetailed(context.Background(), []string{"git", "badpkg", "curl"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}
	if !results[0].Succeeded || results[1].Succeeded || results[1].Error == nil || !results[2].Succeeded {
		t.Errorf("unexpected detailed results: %+v", results)
	}
	if len(mock.calls) != 4 {
		t.Errorf("expected 1 bulk + 3 individual calls, got %d: %v", len(mock.calls), mock.calls)
	}
}

func TestScoopManager_OfflineMode(t *testing.T) {
	mock := &scoopMockRunner{}
	mgr := NewScoopManager()
	mgr.runner = mock
	mgr.SetOffline(true)

	if err := mgr.Refresh(context.Background()); err != nil {
		t.Fatalf("offline refresh failed: %v", err)
	}
	if len(mock.calls) != 0 {
		t.Errorf("expected 0 calls during offline Refresh, got: %v", mock.calls)
	}
	if _, err := mgr.GetAvailableUpdates(context.Background()); err != nil {
		t.Fatalf("offline GetAvailableUpdates failed: %v", err)
	}
	if len(mock.calls) != 1 || strings.Join(mock.calls[0], " ") != "status --local" {
		t.Errorf("expected scoop status --local in offline mode, got: %v", mock.calls)
	}
}
