package psresource

import (
	"context"
	"errors"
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
