package apt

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

func TestAptManager_BasicInfo(t *testing.T) {
	mgr := NewAptManager()
	if mgr.Name() != "apt" {
		t.Errorf("expected name apt, got %s", mgr.Name())
	}
	aliases := mgr.Aliases()
	if len(aliases) != 3 || aliases[0] != "apt-get" {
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

func TestAptManager_Upgrade(t *testing.T) {
	var capturedArgs []string
	mgr := NewAptManager()
	mgr.exePath = "/usr/bin/apt-get"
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
	if !strings.Contains(joined, "install --only-upgrade -y curl git") {
		t.Errorf("expected install args, got %v", capturedArgs)
	}
}

func TestAptManager_CleanupAndRefresh(t *testing.T) {
	var commands []string
	mgr := NewAptManager()
	mgr.exePath = "/usr/bin/apt-get"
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
		t.Errorf("expected autoremove and clean, got: %v", commands)
	}

	commands = nil
	var mgrOut, mgrErr bytes.Buffer
	var sawNilStdin bool
	mgr.SetIO(strings.NewReader("ignored"), &mgrOut, &mgrErr)
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			commands = append(commands, strings.Join(args, " "))
			sawNilStdin = stdin == nil
			_, _ = stdout.Write([]byte("Hit:1 http://deb.debian.org\n"))
			return nil
		},
	}
	if err := mgr.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	if len(commands) != 1 || !strings.Contains(commands[0], "update") {
		t.Errorf("expected update command, got: %v", commands)
	}
	if !sawNilStdin {
		t.Errorf("expected nil stdin on Refresh")
	}
	if mgrOut.Len() != 0 {
		t.Errorf("expected Refresh not to write to mgr.stdout, got %q", mgrOut.String())
	}

	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stderr.Write([]byte("sudo: a password is required"))
			return errors.New("exit status 1")
		},
	}
	if err := mgr.Refresh(context.Background()); err == nil || !strings.Contains(err.Error(), "sudo: a password is required") {
		t.Errorf("expected Refresh error to include stderr, got: %v", err)
	}
}

func TestAptManager_GetAvailableUpdates_Failure(t *testing.T) {
	mgr := NewAptManager()
	mgr.exePath = "/usr/bin/apt-get"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stderr.Write([]byte("dpkg locked"))
			return errors.New("exit status 100")
		},
	}

	_, err := mgr.GetAvailableUpdates(context.Background())
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "dpkg locked") {
		t.Errorf("expected error message to contain stderr, got: %v", err)
	}
}

func TestAptManager_LocalizedOutputAndHeldPackageFiltering(t *testing.T) {
	mgr := NewAptManager()
	mgr.exePath = "/usr/bin/apt"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			if strings.HasSuffix(name, "apt-mark") {
				_, _ = stdout.Write([]byte("linux-image-generic\n"))
				return nil
			}
			_, _ = stdout.Write([]byte("Listing...\n" +
				"curl/stable 8.5.0-2 all [aktualisierbar von: 8.4.0-1]\n" +
				"linux-image-generic/jammy-updates 5.15.0.101 amd64 [aktualisierbar von: 5.15.0.100]\n"))
			return nil
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("GetAvailableUpdates failed: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "curl" {
		t.Fatalf("expected only curl after filtering held package, got: %+v", updates)
	}
}

func TestAptManager_Version(t *testing.T) {
	mgr := NewAptManager()
	mgr.exePath = "/usr/bin/apt-get"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			if len(args) != 1 || args[0] != "--version" {
				t.Fatalf("unexpected args: %v", args)
			}
			_, _ = stdout.Write([]byte("apt 2.7.14 (amd64)\nSupported modules:\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ver != "apt 2.7.14 (amd64)" {
		t.Errorf("expected first line version, got %q", ver)
	}

	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			return context.DeadlineExceeded
		},
	}
	ver, err = mgr.Version(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) || ver != "unknown" {
		t.Errorf("expected unknown + DeadlineExceeded, got %q, %v", ver, err)
	}
}

func TestAptManager_OfflineMode(t *testing.T) {
	var ranArgs [][]string
	mgr := NewAptManager()
	mgr.exePath = "/usr/bin/apt-get"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			ranArgs = append(ranArgs, args)
			return nil
		},
	}
	mgr.SetOffline(true)
	if err := mgr.Refresh(context.Background()); err != nil {
		t.Fatalf("offline refresh failed: %v", err)
	}
	if len(ranArgs) != 0 {
		t.Errorf("expected 0 runner calls during offline Refresh, got: %v", ranArgs)
	}
	if _, err := mgr.GetAvailableUpdates(context.Background()); err != nil {
		t.Fatalf("offline GetAvailableUpdates failed: %v", err)
	}
	if len(ranArgs) != 1 || strings.Join(ranArgs[0], " ") != "list --upgradable" {
		t.Errorf("expected local apt list --upgradable in offline mode, got: %v", ranArgs)
	}
}

func TestAptManager_UpgradePackagesDetailed_PartialFailure(t *testing.T) {
	var calls [][]string
	mgr := NewAptManager()
	mgr.exePath = "/usr/bin/apt-get"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			calls = append(calls, append([]string(nil), args...))
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "curl git") {
				return errors.New("exit status 100")
			}
			if strings.HasSuffix(joined, " git") {
				return errors.New("exit status 100")
			}
			return nil
		},
	}

	results, err := mgr.UpgradePackagesDetailed(context.Background(), []string{"curl", "git"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 2 || !results[0].Succeeded || results[1].Succeeded || results[1].Error == nil {
		t.Fatalf("unexpected detailed results: %+v", results)
	}
	if len(calls) != 3 {
		t.Errorf("expected 1 bulk + 2 fallback calls, got %d", len(calls))
	}
}
