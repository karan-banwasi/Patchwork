package winget

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

func TestParseWingetOutput_CRLF(t *testing.T) {
	sampleOutput := "Name                                   Id                                Version      Available  Source\r\n" +
		"-------------------------------------------------------------------------------------------------------\r\n" +
		"EpsonNet Print                         EPSON.EpsonNetPrint               3.2.1.0      3.3.1      winget\r\n" +
		"Gemini                                 Google.GeminiDesktop              1.17.0       1.18.0     winget\r\n"

	updates, err := parseWingetOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 2 {
		t.Fatalf("expected 2 updates, got %d", len(updates))
	}

	if updates[0].Id != "EPSON.EpsonNetPrint" || updates[1].Id != "Google.GeminiDesktop" {
		t.Errorf("unexpected updates: %+v", updates)
	}
}

func TestWingetManager_Name(t *testing.T) {
	mgr := NewWingetManager()
	if mgr.Name() != "winget" {
		t.Errorf("expected manager name 'winget', got %q", mgr.Name())
	}
	var _ pm.Manager = mgr // compile-time interface check
}

func TestParseWingetOutput_Standard(t *testing.T) {
	sampleOutput := `Name                                      Id                                     Version       Available     Source
------------------------------------------------------------------------------------------------------------------
Git                                       Git.Git                                2.55.0.2      2.55.0.3      winget
Visual Studio Code                        Microsoft.VisualStudioCode             1.90.0        1.91.0        winget
`

	updates, err := parseWingetOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 2 {
		t.Fatalf("expected 2 updates, got %d", len(updates))
	}

	if updates[0].Name != "Git" || updates[0].Id != "Git.Git" || updates[0].Version != "2.55.0.2" || updates[0].AvailableVersion != "2.55.0.3" || updates[0].Source != "winget" || updates[0].ManagerName != "winget" {
		t.Errorf("unexpected package 0 parse: %+v", updates[0])
	}

	if updates[1].Name != "Visual Studio Code" || updates[1].Id != "Microsoft.VisualStudioCode" || updates[1].Version != "1.90.0" || updates[1].AvailableVersion != "1.91.0" {
		t.Errorf("unexpected package 1 parse: %+v", updates[1])
	}
}

func TestParseWingetOutput_WithAnsiAndSpinnerPrefix(t *testing.T) {
	sampleOutput := "\x1b[0m\x1b[2K\r/ Name                                      Id                                     Version       Available     Source\n" +
		"------------------------------------------------------------------------------------------------------------------\n" +
		"Oh My Posh                                JanDeDobbeleer.OhMyPosh                29.26.0.0     29.31.1       winget\n"

	updates, err := parseWingetOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 1 {
		t.Fatalf("expected 1 update, got %d", len(updates))
	}

	if updates[0].Name != "Oh My Posh" || updates[0].Id != "JanDeDobbeleer.OhMyPosh" || updates[0].Version != "29.26.0.0" || updates[0].AvailableVersion != "29.31.1" {
		t.Errorf("unexpected package parse result: %+v", updates[0])
	}
}

func TestParseWingetOutput_NoUpdates(t *testing.T) {
	sampleOutput := "No installed package found matching input criteria."

	updates, err := parseWingetOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 0 {
		t.Fatalf("expected 0 updates, got %d", len(updates))
	}
}

func TestParseWingetOutput_Empty(t *testing.T) {
	updates, err := parseWingetOutput("")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 0 {
		t.Fatalf("expected 0 updates, got %d", len(updates))
	}
}

func TestParseWingetOutput_LeadingSpacesHeader(t *testing.T) {
	sampleOutput := "    Name                                  Id                                     Version       Available     Source\n" +
		"------------------------------------------------------------------------------------------------------------------\n" +
		"Docker Desktop                            Docker.DockerDesktop                   4.30.0        4.31.0        winget\n"

	updates, err := parseWingetOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 1 {
		t.Fatalf("expected 1 update, got %d", len(updates))
	}

	if updates[0].Name != "Docker Desktop" || updates[0].Id != "Docker.DockerDesktop" || updates[0].Version != "4.30.0" || updates[0].AvailableVersion != "4.31.0" {
		t.Errorf("unexpected package parse result: %+v", updates[0])
	}
}

func TestParseWingetOutput_UTF8(t *testing.T) {
	sampleOutput := "Name                                      Id                                     Version       Available     Source\n" +
		"------------------------------------------------------------------------------------------------------------------\n" +
		"7-Zip® Archiver                            7zip.7zip                              23.01         24.05         winget\n"

	updates, err := parseWingetOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 1 {
		t.Fatalf("expected 1 update, got %d", len(updates))
	}

	if updates[0].Name != "7-Zip® Archiver" || updates[0].Id != "7zip.7zip" || updates[0].Version != "23.01" || updates[0].AvailableVersion != "24.05" {
		t.Errorf("unexpected package parse result: %+v", updates[0])
	}
}

func TestParseWingetOutput_LocalizedHeader(t *testing.T) {
	// Sample German winget output
	sampleOutput := "Name                                      ID                                     Version       Verfügbar     Quelle\n" +
		"------------------------------------------------------------------------------------------------------------------\n" +
		"VLC media player                          VideoLAN.VLC                           3.0.18        3.0.20        winget\n"

	updates, err := parseWingetOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 1 {
		t.Fatalf("expected 1 update, got %d", len(updates))
	}

	if updates[0].Name != "VLC media player" || updates[0].Id != "VideoLAN.VLC" || updates[0].Version != "3.0.18" || updates[0].AvailableVersion != "3.0.20" {
		t.Errorf("unexpected package parse result: %+v", updates[0])
	}

	// Sample Japanese winget output where no English column names match
	jpOutput := "名前                                      ID                                     バージョン    利用可能      ソース\n" +
		"------------------------------------------------------------------------------------------------------------------\n" +
		"Git                                       Git.Git                                2.45.0        2.46.0        winget\n"

	jpUpdates, err := parseWingetOutput(jpOutput)
	if err != nil {
		t.Fatalf("unexpected error parsing Japanese winget output: %v", err)
	}
	if len(jpUpdates) != 1 || jpUpdates[0].Id != "Git.Git" || jpUpdates[0].AvailableVersion != "2.46.0" {
		t.Errorf("unexpected Japanese parse result: %+v", jpUpdates)
	}
}

func TestParseWingetOutput_UppercaseID(t *testing.T) {
	sampleOutput := "Name                                      ID                                     Version       Available     Source\n" +
		"------------------------------------------------------------------------------------------------------------------\n" +
		"Notepad++                                 Notepad++.Notepad++                    8.5.8         8.6.0         winget\n"

	updates, err := parseWingetOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 1 {
		t.Fatalf("expected 1 update, got %d", len(updates))
	}

	if updates[0].Name != "Notepad++" || updates[0].Id != "Notepad++.Notepad++" {
		t.Errorf("unexpected package parse result: %+v", updates[0])
	}
}

func TestParseWingetOutput_FiltersUnknownVersion(t *testing.T) {
	sampleOutput := "Name                                      Id                                     Version       Available     Source\n" +
		"------------------------------------------------------------------------------------------------------------------\n" +
		"Some Legacy App                           Vendor.LegacyApp                       Unknown       2.0.0         winget\n" +
		"Git                                       Git.Git                                2.55.0.2      2.55.0.3      winget\n"

	updates, err := parseWingetOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(updates) != 1 {
		t.Fatalf("expected 1 update after filtering Unknown version, got %d", len(updates))
	}

	if updates[0].Id != "Git.Git" {
		t.Errorf("expected Git.Git, got %q", updates[0].Id)
	}
}

func TestParseWingetOutput_SecondaryTableSkipped(t *testing.T) {
	sampleOutput := `Name                                      Id                                     Version       Available     Source
------------------------------------------------------------------------------------------------------------------
Git                                       Git.Git                                2.55.0.2      2.55.0.3      winget
1 upgrades available.

The following packages have an upgrade available, but require explicit targeting for upgrade:
Name                                      Id                                     Version       Available     Source
------------------------------------------------------------------------------------------------------------------
Pinned Tool                               Vendor.PinnedTool                      1.0.0         2.0.0         winget
`

	updates, err := parseWingetOutput(sampleOutput)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, u := range updates {
		if strings.EqualFold(u.Name, "Name") && strings.EqualFold(u.Id, "Id") {
			t.Errorf("secondary table header was parsed as a package update: %+v", u)
		}
	}
}

func TestShouldOmitSilent(t *testing.T) {
	tests := []struct {
		id       string
		expected bool
	}{
		{"Microsoft.PowerShell", true},
		{"Microsoft.PowerShell.Preview", true},
		{"microsoft.powershell", true},
		{"MICROSOFT.POWERSHELL", true},
		{"Microsoft.WindowsTerminal", true},
		{"Microsoft.WindowsTerminal.Preview", true},
		{"Git.Git", false},
		{"JanDeDobbeleer.OhMyPosh", false},
		{"Docker.DockerDesktop", false},
	}

	for _, tc := range tests {
		t.Run(tc.id, func(t *testing.T) {
			actual := shouldOmitSilent(tc.id)
			if actual != tc.expected {
				t.Errorf("shouldOmitSilent(%q) = %v, expected %v", tc.id, actual, tc.expected)
			}
		})
	}
}

func TestBuildUpgradeArgs(t *testing.T) {
	psArgs := buildUpgradeArgsWithOptions("Microsoft.PowerShell", true)
	for _, arg := range psArgs {
		if arg == "--silent" {
			t.Errorf("expected --silent to be omitted for Microsoft.PowerShell, got args: %v", psArgs)
		}
	}

	gitArgs := buildUpgradeArgsWithOptions("Git.Git", true)
	hasSilent := false
	for _, arg := range gitArgs {
		if arg == "--silent" {
			hasSilent = true
			break
		}
	}
	if !hasSilent {
		t.Errorf("expected --silent to be included for Git.Git, got args: %v", gitArgs)
	}
}

func TestBuildIsolatedUpgradeScript(t *testing.T) {
	args := buildUpgradeArgsWithOptions("Microsoft.PowerShell", true)
	script := buildIsolatedUpgradeScript(
		`C:\Users\test\AppData\Local\Microsoft\WindowsApps\winget.exe`,
		"Microsoft.PowerShell",
		args,
		`C:\Users\test\AppData\Local\Temp\patchwork-isolated-upgrade.status`,
	)

	expectedSubstrings := []string{
		"@echo off",
		"title Patchwork - Upgrading Microsoft.PowerShell",
		`"C:\Users\test\AppData\Local\Microsoft\WindowsApps\winget.exe" upgrade --id Microsoft.PowerShell --exact --accept-source-agreements --accept-package-agreements`,
		`set "EXIT_CODE=%ERRORLEVEL%"`,
		`> "C:\Users\test\AppData\Local\Temp\patchwork-isolated-upgrade.status" echo %EXIT_CODE%`,
		`if NOT "%EXIT_CODE%"=="0" (`,
		"pause",
		"exit /b %EXIT_CODE%",
	}

	for _, sub := range expectedSubstrings {
		if !strings.Contains(script, sub) {
			t.Errorf("expected isolated upgrade script to contain %q, got:\n%s", sub, script)
		}
	}
}

func TestParseIsolatedUpgradeStatus(t *testing.T) {
	if err := parseIsolatedUpgradeStatus("Microsoft.PowerShell", "0\r\n", nil, nil); err != nil {
		t.Errorf("expected nil error for status 0, got: %v", err)
	}

	err1603 := parseIsolatedUpgradeStatus("Microsoft.PowerShell", "1603\r\n", nil, nil)
	if err1603 == nil || !strings.Contains(err1603.Error(), "exit code 1603") {
		t.Errorf("expected exit code 1603 error, got: %v", err1603)
	}

	errInterrupted := parseIsolatedUpgradeStatus("Microsoft.PowerShell", "", os.ErrNotExist, nil)
	if errInterrupted == nil || !strings.Contains(errInterrupted.Error(), "interrupted or closed before completion") {
		t.Errorf("expected interrupted error when status file is missing, got: %v", errInterrupted)
	}

	errRun := parseIsolatedUpgradeStatus("Microsoft.PowerShell", "", os.ErrNotExist, errors.New("process failed"))
	if errRun == nil || !strings.Contains(errRun.Error(), "process failed") {
		t.Errorf("expected underlying runErr when status file is missing, got: %v", errRun)
	}
}

func TestBuildIsolatedUpgradeScript_EscapesMetacharacters(t *testing.T) {
	maliciousID := "Microsoft.PowerShell&calc|echo %PATH% !VAR! (x)"
	script := buildIsolatedUpgradeScript(
		`C:\winget.exe`,
		maliciousID,
		[]string{"upgrade", "--id", maliciousID},
		`C:\status.txt`,
	)
	if strings.Contains(script, "&calc") && !strings.Contains(script, "^&calc") {
		t.Errorf("expected '&' to be escaped in isolated batch script, got:\n%s", script)
	}
	if strings.Contains(script, "%PATH%") && !strings.Contains(script, "%%PATH%%") {
		t.Errorf("expected '%%PATH%%' to be escaped in isolated batch script, got:\n%s", script)
	}
}

func TestBuildUpgradeArgsWithOptions_DisableAgreements(t *testing.T) {
	args := buildUpgradeArgsWithOptions("Git.Git", false)
	for _, a := range args {
		if strings.HasPrefix(a, "--accept-") {
			t.Errorf("expected agreement flags to be omitted when acceptAgreements=false, got: %v", args)
		}
		if a == "--silent" {
			t.Errorf("expected --silent to be omitted when acceptAgreements=false, got: %v", args)
		}
	}
}

func TestParseWingetOutput_SecondaryTableDifferentOffsetsAndEllipsis(t *testing.T) {
	// Secondary section uses narrower column widths than the primary table, and includes a truncated ID row.
	sampleOutput := "Name                                      Id                                     Version       Available     Source\n" +
		"------------------------------------------------------------------------------------------------------------------\n" +
		"Git                                       Git.Git                                2.40.0        2.41.0        winget\n" +
		"Very Long Package Name                    Vendor.TruncatedPackage\u2026               1.0.0         2.0.0         winget\n" +
		"\n" +
		"The following packages have an upgrade available, but require explicit targeting for upgrade:\n" +
		"Name                Id                  Version   Available  Source\n" +
		"-------------------------------------------------------------------\n" +
		"Pinned Tool         Vendor.PinnedTool   1.0.0     2.0.0      winget\n"

	updates, err := parseWingetOutput(sampleOutput)
	if err != nil {
		t.Fatalf("parseWingetOutput failed: %v", err)
	}
	if len(updates) != 2 {
		t.Fatalf("expected 2 updates (Git + Pinned Tool, skipping truncated ellipsis ID), got %d: %+v", len(updates), updates)
	}
	if updates[1].Id != "Vendor.PinnedTool" || updates[1].AvailableVersion != "2.0.0" {
		t.Errorf("expected secondary table row parsed accurately, got %+v", updates[1])
	}
}

type wingetVersionMockRunner struct {
	called bool
	out    string
	err    error
}

func (m *wingetVersionMockRunner) Run(_ context.Context, _ string, _ []string, _ io.Reader, stdout, _ io.Writer) error {
	m.called = true
	if stdout != nil && m.out != "" {
		_, _ = stdout.Write([]byte(m.out))
	}
	return m.err
}

func TestWingetManager_Version(t *testing.T) {
	mgr := &WingetManager{runner: &wingetVersionMockRunner{out: "v1.8.1911\n"}}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "v1.8.1911" {
		t.Fatalf("expected v1.8.1911, got %q, %v", ver, err)
	}
	mgr.runner = &wingetVersionMockRunner{err: context.Canceled}
	if ver, err := mgr.Version(context.Background()); !errors.Is(err, context.Canceled) || ver != "unknown" {
		t.Errorf("expected unknown + Canceled, got %q, %v", ver, err)
	}
}

func TestWingetManager_OfflineMode(t *testing.T) {
	mock := &wingetVersionMockRunner{}
	mgr := NewWingetManager()
	mgr.runner = mock
	mgr.SetOffline(true)
	if !mgr.RequiresNetwork() {
		t.Errorf("expected RequiresNetwork() == true")
	}
	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil || len(updates) != 0 || mock.called {
		t.Fatalf("expected 0 updates and 0 runner calls in offline mode, got %+v, %v, called=%v", updates, err, mock.called)
	}
}
