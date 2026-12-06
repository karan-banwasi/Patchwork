package pacman

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/karan-banwasi/patchwork/internal/pm"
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

func TestPacmanManager_BasicInfo(t *testing.T) {
	mgr := NewPacmanManager()
	if mgr.Name() != "pacman" {
		t.Errorf("expected name pacman, got %s", mgr.Name())
	}
	aliases := mgr.Aliases()
	if len(aliases) != 1 || aliases[0] != "arch" {
		t.Errorf("unexpected aliases: %v", aliases)
	}
	if err := mgr.ValidateID("curl"); err != nil {
		t.Errorf("expected curl to be valid ID, got: %v", err)
	}
	if err := mgr.ValidateID("-curl"); err == nil {
		t.Errorf("expected -curl to be invalid ID")
	}
}

func TestPacmanManager_Upgrade(t *testing.T) {
	var capturedArgs []string
	var out bytes.Buffer
	mgr := NewPacmanManager()
	mgr.exePath = "/usr/bin/pacman"
	mgr.SetIO(nil, &out, nil)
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
	if !strings.Contains(joined, "-Syu --noconfirm") {
		t.Errorf("expected full system upgrade -Syu --noconfirm args, got %v", capturedArgs)
	}
	if strings.Contains(joined, "-S --noconfirm") {
		t.Errorf("unexpected partial upgrade -S args, got %v", capturedArgs)
	}
	if !strings.Contains(out.String(), "pacman -Syu") {
		t.Errorf("expected full system upgrade note on stdout, got %q", out.String())
	}
}

func TestPacmanManager_CleanupAndNoRefresh(t *testing.T) {
	var commands []string
	mgr := NewPacmanManager()
	mgr.exePath = "/usr/bin/pacman"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			commands = append(commands, strings.Join(args, " "))
			return nil
		},
	}

	if _, isRefresher := any(mgr).(pm.Refresher); isRefresher {
		t.Fatalf("PacmanManager must not implement pm.Refresher (pacman -Sy mutates local DB on check and causes partial upgrades)")
	}

	var buf bytes.Buffer
	if err := mgr.Cleanup(context.Background(), &buf, &buf); err != nil {
		t.Fatalf("cleanup failed: %v", err)
	}
	if len(commands) != 1 || !strings.Contains(commands[0], "-Sc --noconfirm") {
		t.Errorf("expected -Sc --noconfirm, got: %v", commands)
	}
}

func TestPacmanManager_GetAvailableUpdates_ExitCode2(t *testing.T) {
	mgr := NewPacmanManager()
	mgr.exePath = "/usr/bin/pacman"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			// checkupdates exit code 2 means system up to date
			return errors.New("exit status 2")
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("unexpected error on up-to-date exit: %v", err)
	}
	if len(updates) != 0 {
		t.Errorf("expected 0 updates, got: %+v", updates)
	}
}

func TestPacmanManager_GetAvailableUpdates_RejectsAmbiguousErrorDigits(t *testing.T) {
	for _, errMsg := range []string{"exit status 127", "signal 11", "exit status 12", "timeout after 1s"} {
		t.Run(errMsg, func(t *testing.T) {
			mgr := NewPacmanManager()
			mgr.exePath = "/usr/bin/pacman"
			mgr.runner = &mockRunner{
				runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
					return errors.New(errMsg)
				},
			}
			if _, err := mgr.GetAvailableUpdates(context.Background()); err == nil {
				t.Errorf("expected error for %q, got nil", errMsg)
			}
		})
	}
}

func TestParsePacmanCheckupdates_SkipsIgnoredPackages(t *testing.T) {
	out := "linux 6.8.1.arch1-1 -> 6.8.2.arch1-1 [ignored]\ncurl 8.6.0-1 -> 8.7.1-1\n"
	updates, err := parsePacmanCheckupdates(out)
	if err != nil {
		t.Fatalf("parsePacmanCheckupdates failed: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "curl" {
		t.Fatalf("expected [ignored] linux package skipped and only curl returned, got: %+v", updates)
	}
}

func TestPacmanManager_Version(t *testing.T) {
	mgr := NewPacmanManager()
	mgr.exePath = "/usr/bin/pacman"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte(" .--.                  Pacman v6.1.0 - libalpm v14.0.0\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || !strings.Contains(ver, "Pacman v6.1.0") {
		t.Fatalf("unexpected pacman version: %q, %v", ver, err)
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

func TestPacmanManager_OfflineMode(t *testing.T) {
	var ran [][]string
	mgr := NewPacmanManager()
	mgr.exePath = "/usr/bin/pacman"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			ran = append(ran, args)
			return nil
		},
	}
	mgr.SetOffline(true)
	if _, err := mgr.GetAvailableUpdates(context.Background()); err != nil {
		t.Fatalf("offline GetAvailableUpdates failed: %v", err)
	}
	if len(ran) != 1 || strings.Join(ran[0], " ") != "-Qu" {
		t.Errorf("expected pacman -Qu in offline mode, got: %v", ran)
	}
}
