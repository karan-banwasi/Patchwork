package pnpm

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

func TestPnpmManager_BasicInfo(t *testing.T) {
	mgr := NewPnpmManager()
	if mgr.Name() != "pnpm" {
		t.Errorf("expected name pnpm, got %s", mgr.Name())
	}
	aliases := mgr.Aliases()
	if len(aliases) != 1 || aliases[0] != "pnpm-global" {
		t.Errorf("unexpected aliases: %v", aliases)
	}
	if err := mgr.ValidateID("typescript"); err != nil {
		t.Errorf("expected typescript to be valid ID, got: %v", err)
	}
	if err := mgr.ValidateID("@scope/pkg"); err != nil {
		t.Errorf("expected @scope/pkg to be valid ID, got: %v", err)
	}
}

func TestPnpmManager_Upgrade(t *testing.T) {
	var capturedArgs []string
	mgr := NewPnpmManager()
	mgr.exePath = "pnpm"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			capturedArgs = args
			return nil
		},
	}

	err := mgr.UpgradePackages(context.Background(), []string{"typescript", "prettier"})
	if err != nil {
		t.Fatalf("unexpected upgrade error: %v", err)
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "update -g --latest typescript prettier") {
		t.Errorf("expected update -g --latest args, got %v", capturedArgs)
	}
}

func TestPnpmManager_Cleanup(t *testing.T) {
	var capturedArgs []string
	mgr := NewPnpmManager()
	mgr.exePath = "pnpm"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			capturedArgs = args
			return nil
		},
	}

	var buf bytes.Buffer
	if err := mgr.Cleanup(context.Background(), &buf, &buf); err != nil {
		t.Fatalf("cleanup failed: %v", err)
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "store prune") {
		t.Errorf("expected store prune, got %v", capturedArgs)
	}
}

func TestPnpmManager_GetAvailableUpdates_ExitCode1(t *testing.T) {
	sampleJSON := `{"prettier": {"current": "3.0.3", "latest": "3.1.0", "wanted": "3.0.3"}}`
	mgr := NewPnpmManager()
	mgr.exePath = "pnpm"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stdout.Write([]byte(sampleJSON))
			// Non-zero exit code when outdated packages are present
			return errors.New("exit status 1")
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("unexpected error on exit code 1 with stdout: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "prettier" {
		t.Fatalf("expected 1 update for prettier, got: %+v", updates)
	}
	if updates[0].Version != "3.0.3" || updates[0].AvailableVersion != "3.1.0" {
		t.Errorf("unexpected version: %+v", updates[0])
	}
}

func TestPnpmManager_OfflineEmptyManifestAndWantedFallback(t *testing.T) {
	// 1. Offline mode skips runner
	mgrOff := NewPnpmManager()
	mgrOff.exePath = "pnpm"
	mgrOff.SetOffline(true)
	called := false
	mgrOff.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			called = true
			return nil
		},
	}
	if updates, err := mgrOff.GetAvailableUpdates(context.Background()); err != nil || len(updates) != 0 || called {
		t.Errorf("expected offline skip without running pnpm, got updates=%v err=%v called=%v", updates, err, called)
	}

	// 2. ERR_PNPM_NO_PKG_MANIFEST returns empty slice without error
	mgrEmpty := NewPnpmManager()
	mgrEmpty.exePath = "pnpm"
	mgrEmpty.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stderr.Write([]byte("ERR_PNPM_NO_PKG_MANIFEST No global package.json found"))
			return errors.New("exit status 1")
		},
	}
	if updates, err := mgrEmpty.GetAvailableUpdates(context.Background()); err != nil || len(updates) != 0 {
		t.Errorf("expected empty updates for ERR_PNPM_NO_PKG_MANIFEST, got updates=%v err=%v", updates, err)
	}

	// 3. Wanted fallback when latest is omitted, and error JSON detection
	updates, err := parsePnpmOutdatedJSON(`{"foo": {"current": "1.0.0", "wanted": "1.2.0"}}`)
	if err != nil || len(updates) != 1 || updates[0].AvailableVersion != "1.2.0" {
		t.Errorf("expected Wanted fallback 1.2.0, got updates=%+v err=%v", updates, err)
	}
	if _, err := parsePnpmOutdatedJSON(`{"code": "ERR_PNPM_FETCH_404"}`); err == nil {
		t.Errorf("expected error for pnpm error JSON")
	}
}

func TestPnpmManager_Version(t *testing.T) {
	mgr := NewPnpmManager()
	mgr.exePath = "pnpm"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte("9.7.0\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "9.7.0" {
		t.Fatalf("expected 9.7.0, got %q, %v", ver, err)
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

func TestPnpmManager_OfflineMode(t *testing.T) {
	var ran [][]string
	mgr := NewPnpmManager()
	mgr.exePath = "pnpm"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			ran = append(ran, args)
			return nil
		},
	}
	mgr.SetOffline(true)
	if !mgr.RequiresNetwork() {
		t.Errorf("expected RequiresNetwork() == true")
	}
	if updates, err := mgr.GetAvailableUpdates(context.Background()); err != nil || len(updates) != 0 {
		t.Fatalf("expected empty updates, got %+v, %v", updates, err)
	}
	if len(ran) != 0 {
		t.Errorf("expected 0 runner calls in offline GetAvailableUpdates, got: %v", ran)
	}
	if err := mgr.UpgradePackages(context.Background(), []string{"prettier"}); err != nil {
		t.Fatalf("offline UpgradePackages failed: %v", err)
	}
	if len(ran) != 1 || !strings.Contains(strings.Join(ran[0], " "), "--offline") {
		t.Errorf("expected --offline flag in pnpm upgrade, got: %v", ran)
	}
}
