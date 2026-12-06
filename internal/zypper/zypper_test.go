package zypper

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

func TestZypperManager_BasicInfo(t *testing.T) {
	mgr := NewZypperManager()
	if mgr.Name() != "zypper" {
		t.Errorf("expected name zypper, got %s", mgr.Name())
	}
	aliases := mgr.Aliases()
	if len(aliases) != 2 || aliases[0] != "opensuse" {
		t.Errorf("unexpected aliases: %v", aliases)
	}
	if err := mgr.ValidateID("curl"); err != nil {
		t.Errorf("expected curl to be valid ID, got: %v", err)
	}
	if err := mgr.ValidateID("-curl"); err == nil {
		t.Errorf("expected -curl to be invalid ID")
	}
}

func TestZypperManager_Upgrade(t *testing.T) {
	var capturedArgs []string
	mgr := NewZypperManager()
	mgr.exePath = "/usr/bin/zypper"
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
	if !strings.Contains(joined, "--non-interactive update curl git") {
		t.Errorf("expected update args, got %v", capturedArgs)
	}
}

func TestZypperManager_CleanupAndRefresh(t *testing.T) {
	var commands []string
	mgr := NewZypperManager()
	mgr.exePath = "/usr/bin/zypper"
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
	if len(commands) != 1 || !strings.Contains(commands[0], "clean --all") {
		t.Errorf("expected clean --all, got: %v", commands)
	}

	commands = nil
	var mgrOut, mgrErr bytes.Buffer
	var sawNilStdin bool
	mgr.SetIO(strings.NewReader("ignored"), &mgrOut, &mgrErr)
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			commands = append(commands, strings.Join(args, " "))
			sawNilStdin = stdin == nil
			_, _ = stdout.Write([]byte("Repository 'Main' is up to date.\n"))
			return nil
		},
	}
	if err := mgr.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	if len(commands) != 1 || !strings.Contains(commands[0], "--non-interactive") || !strings.Contains(commands[0], "refresh") {
		t.Errorf("expected --non-interactive refresh command, got: %v", commands)
	}
	if !sawNilStdin {
		t.Errorf("expected nil stdin on Refresh")
	}
	if mgrOut.Len() != 0 {
		t.Errorf("expected Refresh not to write to mgr.stdout, got %q", mgrOut.String())
	}

	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stderr.Write([]byte("Repository refresh failed"))
			return errors.New("exit status 1")
		},
	}
	if err := mgr.Refresh(context.Background()); err == nil || !strings.Contains(err.Error(), "Repository refresh failed") {
		t.Errorf("expected Refresh error to include stderr, got: %v", err)
	}
}

func TestZypperManager_GetAvailableUpdates_ExitCode100(t *testing.T) {
	mgr := NewZypperManager()
	mgr.exePath = "/usr/bin/zypper"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stdout.Write([]byte("v | repo | curl | 8.4.0-1.1 | 8.5.0-1.1 | x86_64\n"))
			// Exit code 100 indicates updates available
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

func TestZypperManager_NonInteractiveNoRefreshAndExitCode106(t *testing.T) {
	var seenArgs []string
	mgr := NewZypperManager()
	mgr.exePath = "/usr/bin/zypper"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			seenArgs = append([]string(nil), args...)
			_, _ = stdout.Write([]byte("v | repo | git | 2.43.0-1.1 | 2.44.0-1.1 | x86_64\n"))
			return errors.New("exit status 106")
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("expected exit code 106 to succeed with parsed updates, got: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "git" {
		t.Fatalf("expected git update, got %+v", updates)
	}
	joined := strings.Join(seenArgs, " ")
	if !strings.Contains(joined, "--non-interactive") || !strings.Contains(joined, "--no-refresh") {
		t.Errorf("expected --non-interactive and --no-refresh flags, got %v", seenArgs)
	}
}

func TestZypperManager_Version(t *testing.T) {
	mgr := NewZypperManager()
	mgr.exePath = "/usr/bin/zypper"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte("zypper 1.14.74\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "zypper 1.14.74" {
		t.Fatalf("expected zypper 1.14.74, got %q, %v", ver, err)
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

func TestZypperManager_OfflineMode(t *testing.T) {
	var ran [][]string
	mgr := NewZypperManager()
	mgr.exePath = "/usr/bin/zypper"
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
	if len(ran) != 1 || !strings.Contains(strings.Join(ran[0], " "), "--no-refresh") {
		t.Errorf("expected --no-refresh in offline list-updates, got: %v", ran)
	}
	ran = nil
	if err := mgr.UpgradePackages(context.Background(), []string{"curl"}); err != nil {
		t.Fatalf("offline UpgradePackages failed: %v", err)
	}
	if len(ran) != 1 || !strings.Contains(strings.Join(ran[0], " "), "--no-refresh") {
		t.Errorf("expected --no-refresh in offline update, got: %v", ran)
	}
}
