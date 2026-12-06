package snap

import (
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

func TestSnapManager_BasicInfo(t *testing.T) {
	mgr := NewSnapManager()
	if mgr.Name() != "snap" {
		t.Errorf("expected name snap, got %s", mgr.Name())
	}
	aliases := mgr.Aliases()
	if len(aliases) != 2 || aliases[0] != "snapcraft" {
		t.Errorf("unexpected aliases: %v", aliases)
	}
	if err := mgr.ValidateID("firefox"); err != nil {
		t.Errorf("expected firefox to be valid ID, got: %v", err)
	}
	if err := mgr.ValidateID("-firefox"); err == nil {
		t.Errorf("expected -firefox to be invalid ID")
	}
}

func TestSnapManager_Upgrade(t *testing.T) {
	var capturedArgs []string
	mgr := NewSnapManager()
	mgr.exePath = "/usr/bin/snap"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			capturedArgs = args
			return nil
		},
	}

	err := mgr.UpgradePackages(context.Background(), []string{"firefox", "vlc"})
	if err != nil {
		t.Fatalf("unexpected upgrade error: %v", err)
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "refresh firefox vlc") {
		t.Errorf("expected refresh args, got %v", capturedArgs)
	}
}

func TestSnapManager_GetAvailableUpdates_Success(t *testing.T) {
	mgr := NewSnapManager()
	mgr.exePath = "/usr/bin/snap"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			if len(args) > 0 && args[0] == "list" {
				stdout.Write([]byte("Name Version Rev Tracking Publisher Notes\nfirefox 119.0 3400 latest/stable canonical -"))
				return nil
			}
			stdout.Write([]byte("Name Version Rev Publisher Notes\nfirefox 120.0 3456 canonical✓ -\n"))
			return nil
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "firefox" {
		t.Fatalf("expected 1 update, got: %+v", updates)
	}
	if updates[0].Version != "119.0" || updates[0].AvailableVersion != "120.0" {
		t.Errorf("expected version 119.0 -> 120.0, got: %+v", updates[0])
	}
}

func TestSnapManager_GetAvailableUpdates_Error(t *testing.T) {
	mgr := NewSnapManager()
	mgr.exePath = "/usr/bin/snap"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stderr.Write([]byte("snapd not running"))
			return errors.New("exit status 1")
		},
	}

	_, err := mgr.GetAvailableUpdates(context.Background())
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "snapd not running") {
		t.Errorf("expected error to contain stderr, got: %v", err)
	}
}

func TestParseSnapRefreshList_RevisionOnlyUpdate(t *testing.T) {
	installed := map[string]snapInstalledInfo{
		"firefox": {version: "125.0.1", rev: "4173"},
	}
	refreshOut := "Name     Version   Rev   Size    Publisher  Notes\nfirefox  125.0.1   4198  260MB   mozilla    -\n"
	updates, err := parseSnapRefreshList(refreshOut, installed)
	if err != nil {
		t.Fatalf("parseSnapRefreshList failed: %v", err)
	}
	if len(updates) != 1 || updates[0].Version != "125.0.1-rev.4173" || updates[0].AvailableVersion != "125.0.1-rev.4198" {
		t.Fatalf("expected revision update 4173 -> 4198, got: %+v", updates)
	}
}

func TestSnapManager_Version(t *testing.T) {
	mgr := NewSnapManager()
	mgr.exePath = "/usr/bin/snap"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte("snap    2.63\nsnapd   2.63\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "snap    2.63" {
		t.Fatalf("expected snap    2.63, got %q, %v", ver, err)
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

func TestSnapManager_OfflineMode(t *testing.T) {
	called := false
	mgr := NewSnapManager()
	mgr.exePath = "/usr/bin/snap"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			called = true
			return nil
		},
	}
	mgr.SetOffline(true)
	if !mgr.RequiresNetwork() {
		t.Errorf("expected RequiresNetwork() == true")
	}
	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil || len(updates) != 0 || called {
		t.Fatalf("expected 0 updates and 0 runner calls, got %+v, %v, called=%v", updates, err, called)
	}
}
