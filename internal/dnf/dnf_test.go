package dnf

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

type mockRunner struct {
	runFunc func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error
}

func (m *mockRunner) Run(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if m.runFunc != nil {
		return m.runFunc(ctx, name, args, stdin, stdout, stderr)
	}
	return nil
}

func TestDnfManager_BasicInfo(t *testing.T) {
	mgr := NewDnfManager()
	if mgr.Name() != "dnf" {
		t.Errorf("expected name dnf, got %s", mgr.Name())
	}
	aliases := mgr.Aliases()
	if len(aliases) != 3 || aliases[0] != "yum" {
		t.Errorf("unexpected aliases: %v", aliases)
	}
	if mgr.FetchTimeout() <= 0 {
		t.Errorf("expected positive timeout, got %v", mgr.FetchTimeout())
	}
	if err := mgr.ValidateID("curl"); err != nil {
		t.Errorf("expected curl to be valid ID, got: %v", err)
	}
	if err := mgr.ValidateID("-curl"); err == nil {
		t.Errorf("expected -curl to be invalid ID")
	}
}

func TestDnfManager_Upgrade(t *testing.T) {
	var capturedArgs []string
	mgr := NewDnfManager()
	mgr.exePath = "/usr/bin/dnf"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			capturedArgs = args
			return nil
		},
	}

	err := mgr.UpgradePackages(context.Background(), []string{"curl", "git"})
	if err != nil {
		t.Fatalf("unexpected upgrade error: %v", err)
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "upgrade -y curl git") {
		t.Errorf("expected upgrade args, got %v", capturedArgs)
	}
}

func TestDnfManager_CleanupAndRefresh(t *testing.T) {
	var commands []string
	mgr := NewDnfManager()
	mgr.exePath = "/usr/bin/dnf"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			commands = append(commands, strings.Join(args, " "))
			return nil
		},
	}

	var buf bytes.Buffer
	if err := mgr.Cleanup(context.Background(), &buf, &buf); err != nil {
		t.Fatalf("cleanup failed: %v", err)
	}
	if len(commands) < 2 {
		t.Errorf("expected clean and autoremove, got: %v", commands)
	}

	commands = nil
	var mgrOut, mgrErr bytes.Buffer
	var sawNilStdin bool
	mgr.SetIO(strings.NewReader("ignored"), &mgrOut, &mgrErr)
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			commands = append(commands, strings.Join(args, " "))
			sawNilStdin = stdin == nil
			_, _ = stdout.Write([]byte("Metadata cache created.\n"))
			return nil
		},
	}
	if err := mgr.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	if len(commands) != 1 || !strings.Contains(commands[0], "makecache") {
		t.Errorf("expected makecache command, got: %v", commands)
	}
	if !sawNilStdin {
		t.Errorf("expected nil stdin on Refresh")
	}
	if mgrOut.Len() != 0 {
		t.Errorf("expected Refresh not to write to mgr.stdout, got %q", mgrOut.String())
	}

	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stderr.Write([]byte("makecache failed: repo unreachable"))
			return errors.New("exit status 1")
		},
	}
	if err := mgr.Refresh(context.Background()); err == nil || !strings.Contains(err.Error(), "makecache failed: repo unreachable") {
		t.Errorf("expected Refresh error to include stderr, got: %v", err)
	}
}

func TestDnfManager_GetAvailableUpdates_ExitCode100(t *testing.T) {
	mgr := NewDnfManager()
	mgr.exePath = "/usr/bin/dnf"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stdout.Write([]byte("curl.x86_64 7.82.0-15.fc38 updates\n"))
			// Exit code 100 indicates updates found
			return errors.New("exit status 100")
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("unexpected error on exit code 100: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "curl" {
		t.Errorf("expected 1 update for curl, got: %+v", updates)
	}
}

func TestDnfManager_InstalledMapFiltering(t *testing.T) {
	input := `curl.x86_64 7.82.0-15.fc38 updates
git.x86_64 2.40.1-1.fc38 updates
`
	installed := map[string]string{
		"curl": "7.82.0-14.fc38",
		"git":  "2.40.1-2.fc38", // newer installed -> downgrade filtered!
	}
	updates, err := parseDnfCheckUpdate(input, installed)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "curl" {
		t.Errorf("expected only curl to be an upgrade, got: %+v", updates)
	}
	if updates[0].Version != "7.82.0-14.fc38" {
		t.Errorf("expected installed version 7.82.0-14.fc38, got %s", updates[0].Version)
	}
}

func TestDnf_WrappedLinesObsoletingStopAndRPMEpochs(t *testing.T) {
	out := `python3-very-long-package-name.noarch
                         3.12.2-2.fc40      updates
curl.x86_64              8.6.0-7.fc40       updates
Obsoleting Packages
    old-pkg.x86_64       1.0-1.fc40         @updates
`
	updates, err := parseDnfCheckUpdate(out, map[string]string{
		"python3-very-long-package-name": "3.12.1-1.fc40",
		"curl":                           "8.6.0-6.fc40",
	})
	if err != nil {
		t.Fatalf("parseDnfCheckUpdate failed: %v", err)
	}
	if len(updates) != 2 {
		t.Fatalf("expected 2 updates (wrapped line + curl, stopping before Obsoleting), got %+v", updates)
	}
	if updates[0].Id != "curl" || updates[1].Id != "python3-very-long-package-name" {
		t.Errorf("unexpected updates: %+v", updates)
	}

	rpms := parseInstalledRPMOutput("vim-enhanced 2:9.1.0-1.fc40\nkernel 0:6.8.1-1.fc40\nkernel 0:6.8.5-1.fc40\ncurl (none):8.6.0-6.fc40\n")
	if rpms["vim-enhanced"] != "2:9.1.0-1.fc40" {
		t.Errorf("expected epoch preserved for vim-enhanced, got %q", rpms["vim-enhanced"])
	}
	if rpms["kernel"] != "0:6.8.5-1.fc40" {
		t.Errorf("expected highest kernel version kept, got %q", rpms["kernel"])
	}
	if rpms["curl"] != "8.6.0-6.fc40" {
		t.Errorf("expected (none): stripped for curl, got %q", rpms["curl"])
	}
}

func TestDnfManager_Version(t *testing.T) {
	mgr := NewDnfManager()
	mgr.exePath = "/usr/bin/dnf"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte("4.19.0\n  Installed: dnf-0:4.19.0-1.fc39.noarch\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "4.19.0" {
		t.Fatalf("expected 4.19.0, got %q, %v", ver, err)
	}
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			return errors.New("exit status 1")
		},
	}
	if ver, err := mgr.Version(context.Background()); err == nil || ver != "unknown" {
		t.Errorf("expected unknown + error, got %q, %v", ver, err)
	}
}

func TestDnfManager_OfflineMode(t *testing.T) {
	var ran [][]string
	mgr := NewDnfManager()
	mgr.exePath = "/usr/bin/dnf"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			ran = append(ran, args)
			return nil
		},
	}
	mgr.SetOffline(true)
	if err := mgr.Refresh(context.Background()); err != nil {
		t.Fatalf("offline refresh failed: %v", err)
	}
	if len(ran) != 0 {
		t.Errorf("expected 0 runner calls during offline Refresh, got: %v", ran)
	}
	if _, err := mgr.GetAvailableUpdates(context.Background()); err != nil {
		t.Fatalf("offline GetAvailableUpdates failed: %v", err)
	}
	if len(ran) == 0 || !strings.Contains(strings.Join(ran[0], " "), "--cacheonly") {
		t.Errorf("expected --cacheonly in offline check-update, got: %v", ran)
	}
	ran = nil
	if err := mgr.UpgradePackages(context.Background(), []string{"curl"}); err != nil {
		t.Fatalf("offline UpgradePackages failed: %v", err)
	}
	if len(ran) == 0 || !strings.Contains(strings.Join(ran[0], " "), "--cacheonly") {
		t.Errorf("expected --cacheonly in offline upgrade, got: %v", ran)
	}
}

func TestNativeSecurityAndExactOffline(t *testing.T) {
	m := NewDnfManager()
	m.exePath = "dnf"
	m.SetOffline(true)
	m.runner = &mockRunner{runFunc: func(_ context.Context, _ string, args []string, _ io.Reader, stdout, _ io.Writer) error {
		text := strings.Join(args, " ")
		if !strings.Contains(text, "--cacheonly") {
			t.Fatal(text)
		}
		if strings.Contains(text, "check-update") {
			if !strings.Contains(text, "--security") {
				t.Fatal(text)
			}
			io.WriteString(stdout, "demo.x86_64 1.1-1 updates\n")
		} else if !strings.Contains(text, "demo-1.1-1") {
			t.Fatal(text)
		}
		return nil
	}}
	updates, err := m.SecurityUpdates(t.Context())
	if err != nil || len(updates) != 1 {
		t.Fatal(updates, err)
	}
	if err := m.UpgradeTo(t.Context(), "demo", "1.1-1"); err != nil {
		t.Fatal(err)
	}
}
