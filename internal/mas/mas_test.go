package mas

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

func TestMasManager_BasicInfo(t *testing.T) {
	mgr := NewMasManager()
	if mgr.Name() != "mas" {
		t.Errorf("expected name mas, got %s", mgr.Name())
	}
	aliases := mgr.Aliases()
	if len(aliases) != 2 || aliases[0] != "macappstore" {
		t.Errorf("unexpected aliases: %v", aliases)
	}
	if err := mgr.ValidateID("497799835"); err != nil {
		t.Errorf("expected 497799835 to be valid ID, got: %v", err)
	}
	if err := mgr.ValidateID("xcode"); err == nil {
		t.Errorf("expected non-numeric ID to be invalid")
	}
}

func TestMasManager_Upgrade(t *testing.T) {
	var capturedArgs []string
	mgr := NewMasManager()
	mgr.exePath = "/usr/local/bin/mas"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			capturedArgs = args
			return nil
		},
	}

	err := mgr.UpgradePackages(context.Background(), []string{"497799835", "1295203466"})
	if err != nil {
		t.Fatalf("unexpected upgrade error: %v", err)
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "upgrade 497799835 1295203466") {
		t.Errorf("expected mas upgrade args, got %v", capturedArgs)
	}
}

func TestMasManager_GetAvailableUpdates_Success(t *testing.T) {
	mgr := NewMasManager()
	mgr.exePath = "/usr/local/bin/mas"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stdout.Write([]byte("497799835 Xcode (15.0 -> 15.1)\n"))
			return nil
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "497799835" {
		t.Fatalf("expected 1 update, got: %+v", updates)
	}
	if updates[0].Version != "15.0" || updates[0].AvailableVersion != "15.1" {
		t.Errorf("expected version 15.0 -> 15.1, got: %+v", updates[0])
	}
}

func TestMasManager_GetAvailableUpdates_Error(t *testing.T) {
	mgr := NewMasManager()
	mgr.exePath = "/usr/local/bin/mas"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stderr.Write([]byte("Not signed in"))
			return errors.New("exit status 1")
		},
	}

	_, err := mgr.GetAvailableUpdates(context.Background())
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "Not signed in") {
		t.Errorf("expected error to contain stderr, got: %v", err)
	}
}

func TestParseMasOutdated_AppNamesWithParentheses(t *testing.T) {
	out := "123456 GoodNotes (Legacy) (5.9.1 -> 6.0.0)\n"
	updates, err := parseMasOutdated(out)
	if err != nil {
		t.Fatalf("parseMasOutdated failed: %v", err)
	}
	if len(updates) != 1 || updates[0].Name != "GoodNotes (Legacy)" || updates[0].Version != "5.9.1" || updates[0].AvailableVersion != "6.0.0" {
		t.Fatalf("unexpected parse result: %+v", updates)
	}
}

func TestMasManager_Version(t *testing.T) {
	mgr := NewMasManager()
	mgr.exePath = "/usr/local/bin/mas"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			if len(args) != 1 || args[0] != "version" {
				t.Fatalf("unexpected args: %v", args)
			}
			_, _ = stdout.Write([]byte("1.8.6\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "1.8.6" {
		t.Fatalf("expected 1.8.6, got %q, %v", ver, err)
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

func TestMasManager_OfflineMode(t *testing.T) {
	called := false
	mgr := NewMasManager()
	mgr.exePath = "/usr/local/bin/mas"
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
