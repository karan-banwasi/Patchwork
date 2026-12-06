package choco

import (
	"context"
	"errors"
	"testing"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

func TestChocoManager_Name(t *testing.T) {
	mgr := NewChocoManager()
	if mgr.Name() != "choco" {
		t.Errorf("expected manager name 'choco', got %q", mgr.Name())
	}
	var _ pm.Manager = mgr // compile-time interface check
}

func TestParseChocoOutput_LimitOutput(t *testing.T) {
	sampleOutput := `Chocolatey v1.4.0
git.install|2.40.0|2.41.0|false
nodejs|20.0.0|20.1.0|false
Chocolatey has determined 2 package(s) are outdated.`

	updates, err := parseChocoOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 2 {
		t.Fatalf("expected 2 updates, got %d", len(updates))
	}

	if updates[0].Name != "git.install" || updates[0].Id != "git.install" || updates[0].Version != "2.40.0" || updates[0].AvailableVersion != "2.41.0" || updates[0].ManagerName != "choco" {
		t.Errorf("unexpected package 0 parse: %+v", updates[0])
	}

	if updates[1].Name != "nodejs" || updates[1].Id != "nodejs" || updates[1].Version != "20.0.0" || updates[1].AvailableVersion != "20.1.0" {
		t.Errorf("unexpected package 1 parse: %+v", updates[1])
	}
}

func TestParseChocoOutput_FallbackFormat(t *testing.T) {
	sampleOutput := `
Outdated Packages
-----------------
7zip.install 22.01 23.01 false
python3 3.10.0 3.11.0 false
`

	updates, err := parseChocoOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 2 {
		t.Fatalf("expected 2 updates, got %d", len(updates))
	}

	if updates[0].Name != "7zip.install" || updates[0].Version != "22.01" || updates[0].AvailableVersion != "23.01" {
		t.Errorf("unexpected package 0 parse: %+v", updates[0])
	}
}

func TestParseChocoOutput_NoUpdates(t *testing.T) {
	sampleOutput := "Chocolatey has determined 0 package(s) are outdated."

	updates, err := parseChocoOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 0 {
		t.Fatalf("expected 0 updates, got %d", len(updates))
	}
}

func TestParseChocoOutput_Empty(t *testing.T) {
	updates, err := parseChocoOutput("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 0 {
		t.Fatalf("expected 0 updates, got %d", len(updates))
	}
}

func TestParseChocoOutput_SkipsPinned(t *testing.T) {
	sampleOutput := `Chocolatey v1.4.0
git.install|2.40.0|2.41.0|false
nodejs|20.0.0|21.0.0|true
Chocolatey has determined 1 package(s) are outdated.`

	updates, err := parseChocoOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 1 {
		t.Fatalf("expected 1 update after skipping pinned choco package, got %d", len(updates))
	}
	if updates[0].Id != "git.install" {
		t.Errorf("expected git.install, got %q", updates[0].Id)
	}
}

func TestFormatElevatedArgs_EscapesBackslashesAndQuotes(t *testing.T) {
	got := formatElevatedArgs([]string{"upgrade", "git.install", `C:\Path With Spaces\`, "-y"})
	want := `upgrade git.install "C:\Path With Spaces\\" -y`
	if got != want {
		t.Errorf("formatElevatedArgs got %q, want %q", got, want)
	}
}

func TestParseChocoOutput_FiltersDowngradeAndIdentical(t *testing.T) {
	sampleOutput := `Chocolatey v2.7.5
chocolatey|2.7.5|2.7.5|false
vcredist140|14.51.36247|14.50.0|false
git.install|2.40.0|2.41.0|false`

	updates, err := parseChocoOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 1 {
		t.Fatalf("expected 1 update (git.install), got %d: %+v", len(updates), updates)
	}
	if updates[0].Id != "git.install" {
		t.Errorf("expected git.install, got %q", updates[0].Id)
	}
}

func TestParseChocoUpgradeOutput(t *testing.T) {
	t.Run("mixed success and failure", func(t *testing.T) {
		output := `Chocolatey v2.7.5
Upgrading the following packages:
git.install;nodejs.install

git.install v2.41.0 was installed successfully.
The upgrade of nodejs.install was NOT successful.

Failures
 - nodejs.install (exited 1603) - Error during installation

Chocolatey upgraded 1/2 packages. 1 packages failed.`

		ids := []string{"git.install", "nodejs.install"}
		results, ok := ParseChocoUpgradeOutput(output, ids)
		if !ok {
			t.Fatalf("expected output to be parsed")
		}
		if len(results) != 2 {
			t.Fatalf("expected 2 results, got %d", len(results))
		}
		if !results[0].Succeeded || results[0].ID != "git.install" {
			t.Errorf("expected git.install succeeded, got %+v", results[0])
		}
		if results[1].Succeeded || results[1].ID != "nodejs.install" || results[1].Error == nil {
			t.Errorf("expected nodejs.install failed with error, got %+v", results[1])
		}
	})

	t.Run("all succeeded", func(t *testing.T) {
		output := `Chocolatey v2.7.5
Upgrading the following packages:
curl;wget

The upgrade of curl was successful.
The upgrade of wget was successful.

Chocolatey upgraded 2/2 packages.`

		ids := []string{"curl", "wget"}
		results, ok := ParseChocoUpgradeOutput(output, ids)
		if !ok {
			t.Fatalf("expected output to be parsed")
		}
		if len(results) != 2 {
			t.Fatalf("expected 2 results, got %d", len(results))
		}
		if !results[0].Succeeded || !results[1].Succeeded {
			t.Errorf("expected both packages to succeed: %+v", results)
		}
	})

	t.Run("unrecognized output returns false", func(t *testing.T) {
		ids := []string{"curl"}
		_, ok := ParseChocoUpgradeOutput("random unformatted text", ids)
		if ok {
			t.Errorf("expected false for unrecognized output")
		}
	})

	t.Run("strips ANSI and marks unmentioned failed on non-zero exit", func(t *testing.T) {
		output := "\x1b[32mpkg1 v1.0 was installed successfully.\x1b[0m\n"
		results, ok := parseChocoUpgradeOutputWithErr(output, []string{"pkg1", "pkg2"}, errors.New("exit status 1"))
		if !ok || len(results) != 2 {
			t.Fatalf("expected 2 results, got ok=%v results=%+v", ok, results)
		}
		if !results[0].Succeeded {
			t.Errorf("expected pkg1 succeeded, got %+v", results[0])
		}
		if results[1].Succeeded || results[1].Error == nil {
			t.Errorf("expected unmentioned pkg2 failed when runErr != nil, got %+v", results[1])
		}
	})
}

func TestParseChocoOutput_IgnoresNonVersionTextAndExitCode2(t *testing.T) {
	updates, err := parseChocoOutput("Retrying in 5 seconds\nChocolatey found 1 outdated packages\n")
	if err != nil {
		t.Fatalf("parseChocoOutput failed: %v", err)
	}
	if len(updates) != 0 {
		t.Errorf("expected 0 phantom updates, got %+v", updates)
	}

	// Enhanced exit code 2 with all packages pinned should succeed with 0 updates
	mgr := NewChocoManager()
	mgr.runner = &mockChocoRunner{
		output: "git.install|2.40.0|2.41.0|true\n",
		err:    errors.New("exit status 2"),
	}
	updates, err = mgr.GetAvailableUpdates(context.Background())
	if err != nil || len(updates) != 0 {
		t.Errorf("expected exit status 2 with pinned pkg to succeed with 0 updates, got updates=%v err=%v", updates, err)
	}

	if !isChocoRebootExitCode(errors.New("exit status 3010")) || !isChocoRebootExitCode(errors.New("exit status 1641")) {
		t.Errorf("expected 3010 and 1641 to be recognized as reboot success codes")
	}

	// Canceled context propagates ctx.Err() even if partial output exists
	cCtx, cancel := context.WithCancel(context.Background())
	cancel()
	mgr.runner = &mockChocoRunner{
		output: "pkg1 v1.0 was installed successfully.\n",
		err:    context.Canceled,
	}
	if _, cancelErr := mgr.UpgradePackagesDetailed(cCtx, []string{"pkg1", "pkg2"}); !errors.Is(cancelErr, context.Canceled) {
		t.Errorf("expected context.Canceled from UpgradePackagesDetailed, got: %v", cancelErr)
	}
}

func TestChocoManager_ShouldDefer(t *testing.T) {
	mgr := NewChocoManager()
	var _ pm.Deferrer = mgr

	deferCases := []string{
		"powershell-core",
		"PowerShell-Core",
		"powershell",
		"pwsh",
		"microsoft-windows-terminal",
		"  Microsoft-Windows-Terminal  ",
	}
	for _, id := range deferCases {
		if !mgr.ShouldDefer(id) {
			t.Errorf("expected ShouldDefer(%q) to be true", id)
		}
	}

	nonDeferCases := []string{"git.install", "nodejs", "7zip", ""}
	for _, id := range nonDeferCases {
		if mgr.ShouldDefer(id) {
			t.Errorf("expected ShouldDefer(%q) to be false", id)
		}
	}
}
