package rustup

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

func TestRustupManager_BasicInfo(t *testing.T) {
	mgr := NewRustupManager()
	if mgr.Name() != "rustup" {
		t.Errorf("expected name rustup, got %s", mgr.Name())
	}
	aliases := mgr.Aliases()
	if len(aliases) != 1 || aliases[0] != "rust-toolchain" {
		t.Errorf("unexpected aliases: %v", aliases)
	}
	if err := mgr.ValidateID("stable-x86_64-unknown-linux-gnu"); err != nil {
		t.Errorf("expected valid ID, got: %v", err)
	}
	if err := mgr.ValidateID("-stable"); err == nil {
		t.Errorf("expected -stable to be invalid ID")
	}
}

func TestRustupManager_Upgrade(t *testing.T) {
	var capturedArgs []string
	mgr := NewRustupManager()
	mgr.exePath = "rustup"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			capturedArgs = args
			return nil
		},
	}

	err := mgr.UpgradePackages(context.Background(), []string{"stable", "nightly"})
	if err != nil {
		t.Fatalf("unexpected upgrade error: %v", err)
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "update stable nightly") {
		t.Errorf("expected rustup update args, got %v", capturedArgs)
	}
}

func TestRustupManager_GetAvailableUpdates_Success(t *testing.T) {
	sampleOutput := `stable-x86_64-unknown-linux-gnu - Update available : 1.74.0 -> 1.74.1
rustup - Up to date : 1.26.0
`
	mgr := NewRustupManager()
	mgr.exePath = "rustup"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stdout.Write([]byte(sampleOutput))
			return nil
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "stable-x86_64-unknown-linux-gnu" {
		t.Fatalf("expected 1 update, got: %+v", updates)
	}
	if updates[0].Version != "1.74.0" || updates[0].AvailableVersion != "1.74.1" {
		t.Errorf("unexpected version: %+v", updates[0])
	}
}

func TestRustupManager_GetAvailableUpdates_Error(t *testing.T) {
	mgr := NewRustupManager()
	mgr.exePath = "rustup"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stderr.Write([]byte("error checking toolchains"))
			return errors.New("exit status 1")
		},
	}

	_, err := mgr.GetAvailableUpdates(context.Background())
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "error checking toolchains") {
		t.Errorf("expected error to contain stderr, got: %v", err)
	}
}

func TestRustupManager_GetAvailableUpdates_ExitCode100AndRealWorldOutput(t *testing.T) {
	sampleOutput := `stable-x86_64-unknown-linux-gnu - Update available : 1.75.0 (82e1608df 2023-12-21) -> 1.76.0 (07dca489a 2024-02-04)
nightly-x86_64-unknown-linux-gnu - update available: 1.78.0-nightly (aaaaaaaaa 2024-02-01) -> 1.78.0-nightly (bbbbbbbbb 2024-02-15)
rustup - Update available : 1.26.0 -> 1.27.0
`
	mgr := NewRustupManager()
	mgr.exePath = "rustup"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte(sampleOutput))
			return errors.New("exit status 100")
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("expected exit status 100 to succeed, got: %v", err)
	}
	if len(updates) != 3 {
		t.Fatalf("expected 3 updates, got %d: %+v", len(updates), updates)
	}
	if updates[0].Id != "nightly-x86_64-unknown-linux-gnu" || updates[0].Version != "1.78.0-nightly.20240201" || updates[0].AvailableVersion != "1.78.0-nightly.20240215" {
		t.Errorf("unexpected nightly update: %+v", updates[0])
	}
	if updates[1].Id != "rustup" || updates[1].Version != "1.26.0" || updates[1].AvailableVersion != "1.27.0" {
		t.Errorf("unexpected rustup self-update: %+v", updates[1])
	}
	if updates[2].Id != "stable-x86_64-unknown-linux-gnu" || updates[2].Version != "1.75.0" || updates[2].AvailableVersion != "1.76.0" {
		t.Errorf("unexpected stable update: %+v", updates[2])
	}
}

func TestRustupManager_UpgradeRoutesSelfUpdate(t *testing.T) {
	var commands []string
	mgr := NewRustupManager()
	mgr.exePath = "rustup"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			commands = append(commands, strings.Join(args, " "))
			return nil
		},
	}

	if err := mgr.UpgradePackages(context.Background(), []string{"rustup", "stable-x86_64-unknown-linux-gnu"}); err != nil {
		t.Fatalf("UpgradePackages failed: %v", err)
	}
	if len(commands) != 2 {
		t.Fatalf("expected 2 commands (self update + toolchain update), got %v", commands)
	}
	if commands[0] != "self update" {
		t.Errorf("expected first command 'self update', got %q", commands[0])
	}
	if commands[1] != "update stable-x86_64-unknown-linux-gnu" {
		t.Errorf("expected second command 'update stable-x86_64-unknown-linux-gnu', got %q", commands[1])
	}
}

func TestRustupManager_Version(t *testing.T) {
	mgr := NewRustupManager()
	mgr.exePath = "rustup"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte("rustup 1.27.1 (54dd3d00f 2024-04-24)\ninfo: This is the version\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "rustup 1.27.1 (54dd3d00f 2024-04-24)" {
		t.Fatalf("unexpected rustup version: %q, %v", ver, err)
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

func TestRustupManager_OfflineMode(t *testing.T) {
	called := false
	mgr := NewRustupManager()
	mgr.exePath = "rustup"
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
