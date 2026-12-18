package asdf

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

func TestAsdfManager_BasicInfo(t *testing.T) {
	mgr := NewAsdfManager()
	if mgr.Name() != "asdf" {
		t.Errorf("expected name asdf, got %s", mgr.Name())
	}
	if len(mgr.Aliases()) != 0 {
		t.Errorf("expected no aliases, got: %v", mgr.Aliases())
	}
	if err := mgr.ValidateID("nodejs"); err != nil {
		t.Errorf("expected nodejs to be valid ID, got: %v", err)
	}
	if err := mgr.ValidateID("-nodejs"); err == nil {
		t.Errorf("expected -nodejs to be invalid ID")
	}
}

func TestAsdfManager_Upgrade(t *testing.T) {
	var allCalls []string
	mgr := NewAsdfManager()
	mgr.exePath = "asdf"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			allCalls = append(allCalls, strings.Join(args, " "))
			if len(args) >= 2 && args[0] == "latest" {
				_, _ = stdout.Write([]byte("22.1.0\n"))
			}
			return nil
		},
	}

	err := mgr.UpgradePackage(context.Background(), "nodejs")
	if err != nil {
		t.Fatalf("unexpected upgrade error: %v", err)
	}
	joined := strings.Join(allCalls, " | ")
	if !strings.Contains(joined, "install nodejs 22.1.0") || !strings.Contains(joined, "set -u nodejs 22.1.0") {
		t.Errorf("expected install and set -u for nodejs 22.1.0, got %v", allCalls)
	}
}

func TestAsdfManager_Refresh(t *testing.T) {
	var capturedArgs []string
	var sawNilStdin bool
	var outBuf, errBuf bytes.Buffer
	mgr := NewAsdfManager()
	mgr.exePath = "asdf"
	mgr.SetIO(strings.NewReader("ignored"), &outBuf, &errBuf)
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			capturedArgs = args
			sawNilStdin = stdin == nil
			_, _ = stdout.Write([]byte("Updating plugins...\n"))
			return nil
		},
	}

	if err := mgr.Refresh(context.Background()); err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "plugin update --all") {
		t.Errorf("expected plugin update --all, got %v", capturedArgs)
	}
	if !sawNilStdin {
		t.Errorf("expected nil stdin on Refresh")
	}
	if outBuf.Len() != 0 {
		t.Errorf("expected Refresh not to write to mgr.stdout, got %q", outBuf.String())
	}

	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stderr.Write([]byte("plugin update network error"))
			return errors.New("exit status 1")
		},
	}
	if err := mgr.Refresh(context.Background()); err == nil || !strings.Contains(err.Error(), "plugin update network error") {
		t.Errorf("expected Refresh error to include stderr, got: %v", err)
	}
}

func TestAsdfManager_GetAvailableUpdates_Success(t *testing.T) {
	sampleOutput := "nodejs 20.9.0 /home/user/.tool-versions\n"
	mgr := NewAsdfManager()
	mgr.exePath = "asdf"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			if len(args) > 0 && args[0] == "current" {
				stdout.Write([]byte(sampleOutput))
				return nil
			}
			if len(args) > 0 && args[0] == "latest" {
				stdout.Write([]byte("20.10.0\n"))
				return nil
			}
			return nil
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "nodejs" {
		t.Fatalf("expected 1 update for nodejs, got: %+v", updates)
	}
	if updates[0].Version != "20.9.0" || updates[0].AvailableVersion != "20.10.0" {
		t.Errorf("unexpected version: %+v", updates[0])
	}
}

func TestAsdfManager_GetAvailableUpdates_Error(t *testing.T) {
	mgr := NewAsdfManager()
	mgr.exePath = "asdf"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stderr.Write([]byte("asdf not configured"))
			return errors.New("exit status 1")
		},
	}

	_, err := mgr.GetAvailableUpdates(context.Background())
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "asdf not configured") {
		t.Errorf("expected error to contain stderr, got: %v", err)
	}
}

func TestAsdfManager_PartialAndTotalLookupWarnings(t *testing.T) {
	sampleOutput := "nodejs 20.9.0 /home/user/.tool-versions\npython 3.11.0 /home/user/.tool-versions\n"

	// Partial failure -> returns updates + 1 warning
	mgr := NewAsdfManager()
	mgr.exePath = "asdf"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			if len(args) > 0 && args[0] == "current" {
				_, _ = stdout.Write([]byte(sampleOutput))
				return nil
			}
			if len(args) >= 2 && args[0] == "latest" {
				if args[1] == "nodejs" {
					_, _ = stdout.Write([]byte("20.10.0\n"))
					return nil
				}
				return errors.New("network timeout")
			}
			return nil
		},
	}

	updates, warnings, err := mgr.GetAvailableUpdatesWithWarnings(context.Background())
	if err != nil {
		t.Fatalf("expected partial lookup failure to succeed with warning, got err: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "nodejs" {
		t.Errorf("expected nodejs update, got: %+v", updates)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0].Error(), "1 of 2 tools could not be checked") {
		t.Errorf("expected partial failure warning, got: %v", warnings)
	}

	// Total failure -> returns fatal error
	mgrAllFail := NewAsdfManager()
	mgrAllFail.exePath = "asdf"
	mgrAllFail.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			if len(args) > 0 && args[0] == "current" {
				_, _ = stdout.Write([]byte(sampleOutput))
				return nil
			}
			return errors.New("network unreachable")
		},
	}

	if _, _, err := mgrAllFail.GetAvailableUpdatesWithWarnings(context.Background()); err == nil || !strings.Contains(err.Error(), "failed to check any asdf tools") {
		t.Errorf("expected fatal error when all lookups fail, got: %v", err)
	}
}

func TestAsdf_ParseCurrentV016AndUnsetRowsAndOffline(t *testing.T) {
	out := `Name            Version         Source                          Installed
nodejs          20.12.0         /home/user/.tool-versions       true
ruby            3.3.0           /home/user/.tool-versions       false
python          ______          No version is set. Run "asdf..."
golang          system          /home/user/.tool-versions
`
	pkgs, err := parseAsdfCurrent(out)
	if err != nil {
		t.Fatalf("parseAsdfCurrent failed: %v", err)
	}
	if len(pkgs) != 1 || pkgs[0].Id != "nodejs" || pkgs[0].Version != "20.12.0" {
		t.Fatalf("expected only installed nodejs 20.12.0, got %+v", pkgs)
	}

	mgr := NewAsdfManager()
	mgr.exePath = "asdf"
	mgr.SetOffline(true)
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte("nodejs 20.12.0 /home/user/.tool-versions true\n"))
			return nil
		},
	}
	updates, warnings, err := mgr.GetAvailableUpdatesWithWarnings(context.Background())
	if err != nil || len(updates) != 0 || len(warnings) != 1 || !strings.Contains(warnings[0].Error(), "offline mode") {
		t.Errorf("expected offline warning and 0 updates, got updates=%v warnings=%v err=%v", updates, warnings, err)
	}
}

func TestAsdfManager_Version(t *testing.T) {
	mgr := NewAsdfManager()
	mgr.exePath = "asdf"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			if len(args) != 1 || args[0] != "version" {
				t.Fatalf("unexpected args: %v", args)
			}
			_, _ = stdout.Write([]byte("v0.16.0\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "v0.16.0" {
		t.Fatalf("expected v0.16.0, got %q, %v", ver, err)
	}

	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			return errors.New("exit status 1")
		},
	}
	ver, err = mgr.Version(context.Background())
	if err == nil || ver != "unknown" {
		t.Errorf("expected unknown + error, got %q, %v", ver, err)
	}
}

func TestAsdfManager_OfflineMode(t *testing.T) {
	called := false
	mgr := NewAsdfManager()
	mgr.exePath = "asdf"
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
	if err := mgr.Refresh(context.Background()); err != nil || called {
		t.Fatalf("expected offline Refresh to skip without error, got err=%v, called=%v", err, called)
	}
	updates, warnings, err := mgr.GetAvailableUpdatesWithWarnings(context.Background())
	if err != nil || len(updates) != 0 || len(warnings) == 0 || called {
		t.Fatalf("expected offline skip warning with 0 calls, got updates=%+v, warnings=%v, err=%v, called=%v", updates, warnings, err, called)
	}
}

func TestAsdf_ParseCurrentWithSpacesInSource(t *testing.T) {
	out := "nodejs          22.1.0          /Users/jane doe/.tool-versions true\npython          3.12.0          /Users/jane doe/.tool-versions false\n"
	pkgs, err := parseAsdfCurrent(out)
	if err != nil {
		t.Fatalf("parseAsdfCurrent failed: %v", err)
	}
	if len(pkgs) != 1 || pkgs[0].Id != "nodejs" || pkgs[0].Version != "22.1.0" {
		t.Fatalf("expected only nodejs installed when source path contains spaces, got %+v", pkgs)
	}
}
