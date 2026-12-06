package psresource

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestParsePSResourceJSON_ArrayAndSingle(t *testing.T) {
	arrayJSON := `[{"Name":"PSReadLine","Id":"PSReadLine","Version":"2.3.4","Available":"2.3.5","Source":"PSGallery"},{"Name":"Posh-Git","Id":"Posh-Git","Version":"1.0.0","Available":"1.1.0","Source":"PSGallery"}]`
	updates, err := parsePSResourceJSON(arrayJSON)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(updates) != 2 {
		t.Fatalf("expected 2 updates, got %d", len(updates))
	}
	if updates[0].Id != "Posh-Git" || updates[0].ManagerName != "psresource" {
		t.Errorf("unexpected update[0]: %+v", updates[0])
	}

	singleJSON := `{"Name":"Terminal-Icons","Id":"Terminal-Icons","Version":"0.10.0","Available":"0.11.0","Source":"PSGallery"}`
	singleUpdates, err := parsePSResourceJSON(singleJSON)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(singleUpdates) != 1 || singleUpdates[0].Id != "Terminal-Icons" {
		t.Errorf("unexpected single update result: %+v", singleUpdates)
	}

	if _, err := parsePSResourceJSON("{malformed"); err == nil {
		t.Errorf("expected parse error for malformed JSON, got nil")
	}
}

func TestPSResourceManager_GetAvailableUpdates_SystemExecution(t *testing.T) {
	if os.Getenv("PATCHWORK_INTEGRATION") == "" {
		t.Skip("skipping live PowerShell execution in unit tests (set PATCHWORK_INTEGRATION=1 to run)")
	}
	mgr := NewPSResourceManager()
	ctx := context.Background()
	if !mgr.IsAvailable(ctx) {
		t.Skip("PowerShell not available on system, skipping")
	}

	updates, err := mgr.GetAvailableUpdates(ctx)
	if err != nil {
		t.Fatalf("expected GetAvailableUpdates to succeed even if no packages are installed, got: %v", err)
	}
	// If no updates or some updates, shouldn't panic or fail
	_ = updates
}

func TestPSResourceManager_GetAvailableUpdates_Mocked(t *testing.T) {
	ctx := context.Background()

	t.Run("empty stdout returns empty slice", func(t *testing.T) {
		mgr := NewPSResourceManager()
		mgr.runner = &mockProfileRunner{stdout: "   \n"}
		updates, err := mgr.GetAvailableUpdates(ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(updates) != 0 {
			t.Fatalf("expected 0 updates, got %d: %+v", len(updates), updates)
		}
	})

	t.Run("valid JSON array parses updates", func(t *testing.T) {
		mgr := NewPSResourceManager()
		mgr.runner = &mockProfileRunner{
			stdout: `[{"Name":"PSReadLine","Id":"PSReadLine","Version":"2.3.4","Available":"2.3.5","Source":"PSGallery"}]`,
		}
		updates, err := mgr.GetAvailableUpdates(ctx)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(updates) != 1 || updates[0].Id != "PSReadLine" || updates[0].AvailableVersion != "2.3.5" {
			t.Fatalf("unexpected updates: %+v", updates)
		}
	})

	t.Run("runner error with stderr returns wrapped error", func(t *testing.T) {
		mgr := NewPSResourceManager()
		mgr.runner = &mockProfileRunner{
			stderr: "PSGallery unavailable",
			err:    errors.New("exit status 1"),
		}
		_, err := mgr.GetAvailableUpdates(ctx)
		if err == nil || !strings.Contains(err.Error(), "PSGallery unavailable") {
			t.Fatalf("expected error containing stderr message, got: %v", err)
		}
	})
}

func TestPSResource_UpgradePackage(t *testing.T) {
	mock := &mockProfileRunner{}
	mgr := NewPSResourceManager()
	mgr.runner = mock

	if err := mgr.UpgradePackage(context.Background(), "PSReadLine"); err != nil {
		t.Fatalf("UpgradePackage failed: %v", err)
	}
	if len(mock.ranArgs) != 5 || mock.ranArgs[4] != "PSReadLine" {
		t.Fatalf("unexpected args: %v", mock.ranArgs)
	}
	script := mock.ranArgs[3]
	if !strings.Contains(script, "$ErrorActionPreference = 'Stop'") || !strings.Contains(script, "-ErrorAction Stop") {
		t.Errorf("expected UpgradePackage scriptblock to enforce terminating errors, got: %q", script)
	}
	if strings.Contains(script, "-TrustRepository") {
		t.Errorf("did not expect -TrustRepository when TrustRepository=false, got: %q", script)
	}

	mgr.TrustRepository = true
	if err := mgr.UpgradePackage(context.Background(), "PSReadLine"); err != nil {
		t.Fatalf("UpgradePackage with TrustRepository failed: %v", err)
	}
	if !strings.Contains(mock.ranArgs[3], "-TrustRepository") || !strings.Contains(mock.ranArgs[3], "-ErrorAction Stop") {
		t.Errorf("expected -TrustRepository and -ErrorAction Stop in scriptblock, got: %q", mock.ranArgs[3])
	}

	mgr.TrustRepository = false
	mgr.runner = &mockProfileRunner{
		stderr: "Repository 'PSGallery' is untrusted.",
		err:    errors.New("exit status 1"),
	}
	err := mgr.UpgradePackage(context.Background(), "PSReadLine")
	if err == nil || !strings.Contains(err.Error(), "repository is not trusted") {
		t.Errorf("expected untrusted repository guidance error, got: %v", err)
	}
}

func TestPSResource_ScriptCapturesFindErrorsAndPrereleases(t *testing.T) {
	if !strings.Contains(checkPSResourceScript, "-ErrorVariable findErr") {
		t.Errorf("expected checkPSResourceScript to capture Find-PSResource errors via -ErrorVariable findErr")
	}
	if !strings.Contains(checkPSResourceScript, "$pkg.Prerelease") {
		t.Errorf("expected checkPSResourceScript to preserve .Prerelease strings")
	}
	if strings.Contains(psResourceInstalledPreamble, "-Scope CurrentUser") {
		t.Errorf("expected Get-InstalledPSResource not to restrict exclusively to CurrentUser")
	}
}

type psMockRunner struct {
	calls [][]string
}

func (m *psMockRunner) Run(_ context.Context, _ string, args []string, _ io.Reader, _, _ io.Writer) error {
	m.calls = append(m.calls, append([]string(nil), args...))
	// args: -NoProfile -NonInteractive -Command <script> <id1> [<id2>...]
	if len(args) > 5 {
		return errors.New("bulk failed")
	}
	if len(args) == 5 && args[4] == "BadModule" {
		return errors.New("module failed")
	}
	return nil
}

func TestPSResourceManager_BulkAndDetailed(t *testing.T) {
	mock := &psMockRunner{}
	mgr := NewPSResourceManager()
	mgr.runner = mock
	mgr.TrustRepository = true

	results, err := mgr.UpgradePackagesDetailed(context.Background(), []string{"PSReadLine", "BadModule"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 2 || !results[0].Succeeded || results[1].Succeeded || results[1].Error == nil {
		t.Fatalf("unexpected detailed results: %+v", results)
	}
	if len(mock.calls) != 3 {
		t.Fatalf("expected 3 calls (1 bulk + 2 single), got %d", len(mock.calls))
	}
	if !strings.Contains(mock.calls[0][3], "-TrustRepository") {
		t.Errorf("expected -TrustRepository in script block, got: %s", mock.calls[0][3])
	}
}

func TestPSResourceManager_IsAvailable_AbsentPwsh(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	mgr := NewPSResourceManager()
	if mgr.IsAvailable(context.Background()) {
		t.Errorf("expected IsAvailable to return false when pwsh is absent from PATH")
	}
}
