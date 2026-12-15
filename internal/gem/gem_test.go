package gem

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestGemManager_BasicInfo(t *testing.T) {
	mgr := NewGemManager()
	if mgr.Name() != "gem" {
		t.Errorf("expected name gem, got %s", mgr.Name())
	}
	aliases := mgr.Aliases()
	if len(aliases) != 2 || aliases[0] != "rubygems" {
		t.Errorf("unexpected aliases: %v", aliases)
	}
	if err := mgr.ValidateID("rails"); err != nil {
		t.Errorf("expected rails to be valid ID, got: %v", err)
	}
	if err := mgr.ValidateID("-rails"); err == nil {
		t.Errorf("expected -rails to be invalid ID")
	}
}

func TestGemManager_Upgrade(t *testing.T) {
	var capturedArgs []string
	mgr := NewGemManager()
	mgr.exePath = "gem"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			capturedArgs = args
			return nil
		},
	}

	err := mgr.UpgradePackages(context.Background(), []string{"rails", "bundler"})
	if err != nil {
		t.Fatalf("unexpected upgrade error: %v", err)
	}
	joined := strings.Join(capturedArgs, " ")
	if !strings.Contains(joined, "update rails bundler") {
		t.Errorf("expected gem update args, got %v", capturedArgs)
	}
}

func TestGemManager_Cleanup(t *testing.T) {
	var capturedArgs []string
	mgr := NewGemManager()
	mgr.exePath = "gem"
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
	if !strings.Contains(joined, "cleanup") {
		t.Errorf("expected cleanup, got %v", capturedArgs)
	}
}

func TestGemManager_GetAvailableUpdates_Success(t *testing.T) {
	mgr := NewGemManager()
	mgr.exePath = "gem"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stdout.Write([]byte("rails (7.0.8 < 7.1.2)\n"))
			return nil
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "rails" {
		t.Fatalf("expected 1 update for rails, got: %+v", updates)
	}
	if updates[0].Version != "7.0.8" || updates[0].AvailableVersion != "7.1.2" {
		t.Errorf("expected version 7.0.8 -> 7.1.2, got: %+v", updates[0])
	}
}

func TestGemManager_GetAvailableUpdates_Error(t *testing.T) {
	mgr := NewGemManager()
	mgr.exePath = "gem"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			stderr.Write([]byte("gem source unreachable"))
			return errors.New("exit status 1")
		},
	}

	_, err := mgr.GetAvailableUpdates(context.Background())
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "gem source unreachable") {
		t.Errorf("expected error to contain stderr, got: %v", err)
	}
}

func TestGemManager_Version(t *testing.T) {
	mgr := NewGemManager()
	mgr.exePath = "gem"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte("3.5.11\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "3.5.11" {
		t.Fatalf("expected 3.5.11, got %q, %v", ver, err)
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

func TestGemManager_OfflineMode(t *testing.T) {
	called := false
	mgr := NewGemManager()
	mgr.exePath = "gem"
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

type fakeFileInfo struct {
	name  string
	mode  os.FileMode
	isDir bool
}

func (f fakeFileInfo) Name() string       { return f.name }
func (f fakeFileInfo) Size() int64        { return 0 }
func (f fakeFileInfo) Mode() os.FileMode  { return f.mode }
func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeFileInfo) IsDir() bool        { return f.isDir }
func (f fakeFileInfo) Sys() any           { return nil }

func TestIsMacOSSystemGemPath(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"", false},
		{"   ", false},
		{"/usr/bin/gem", true},
		{"/usr/bin/../bin/gem", true},
		{"/System/Library/Frameworks/Ruby.framework/Versions/2.6/usr/bin/gem", true},
		{"/System/Library/Frameworks/Ruby.framework/Current/usr/bin/gem", true},
		{"/opt/homebrew/opt/ruby/bin/gem", false},
		{"/usr/local/bin/gem", false},
		{"/Users/dev/.rbenv/shims/gem", false},
	}
	for _, tc := range tests {
		if got := isMacOSSystemGemPath(tc.path); got != tc.want {
			t.Errorf("isMacOSSystemGemPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestFindDarwinGemPath(t *testing.T) {
	sep := string(os.PathListSeparator)

	t.Run("skips /usr/bin/gem when it is the only gem", func(t *testing.T) {
		files := map[string]fakeFileInfo{
			"/usr/bin/gem": {name: "gem", mode: 0o755},
		}
		statFn := func(p string) (os.FileInfo, error) {
			if fi, ok := files[filepath.ToSlash(p)]; ok {
				return fi, nil
			}
			return nil, os.ErrNotExist
		}
		_, err := findDarwinGemPath(strings.Join([]string{"/usr/bin", "/opt/homebrew/bin"}, sep), statFn, nil)
		if err == nil {
			t.Fatal("expected error when only /usr/bin/gem exists")
		}
	})

	t.Run("skips Ruby.framework gem", func(t *testing.T) {
		frameworkDir := "/System/Library/Frameworks/Ruby.framework/Versions/2.6/usr/bin"
		files := map[string]fakeFileInfo{
			frameworkDir + "/gem": {name: "gem", mode: 0o755},
		}
		statFn := func(p string) (os.FileInfo, error) {
			if fi, ok := files[filepath.ToSlash(p)]; ok {
				return fi, nil
			}
			return nil, os.ErrNotExist
		}
		_, err := findDarwinGemPath(frameworkDir, statFn, nil)
		if err == nil {
			t.Fatal("expected error when only Ruby.framework gem exists")
		}
	})

	t.Run("skips symlink resolving to system gem", func(t *testing.T) {
		files := map[string]fakeFileInfo{
			"/usr/local/bin/gem": {name: "gem", mode: 0o755},
			"/tmp/evil/gem":      {name: "gem", mode: 0o755},
		}
		symlinks := map[string]string{
			"/usr/local/bin/gem": "/usr/bin/gem",
			"/tmp/evil/gem":      "/System/Library/Frameworks/Ruby.framework/Versions/2.6/usr/bin/gem",
		}
		statFn := func(p string) (os.FileInfo, error) {
			if fi, ok := files[filepath.ToSlash(p)]; ok {
				return fi, nil
			}
			return nil, os.ErrNotExist
		}
		evalFn := func(p string) (string, error) {
			if target, ok := symlinks[filepath.ToSlash(p)]; ok {
				return target, nil
			}
			return p, nil
		}
		_, err := findDarwinGemPath(strings.Join([]string{"/usr/local/bin", "/tmp/evil"}, sep), statFn, evalFn)
		if err == nil {
			t.Fatal("expected error when symlinks resolve to macOS system gems")
		}
	})

	t.Run("skips /usr/bin ahead of homebrew ruby", func(t *testing.T) {
		files := map[string]fakeFileInfo{
			"/usr/bin/gem":                   {name: "gem", mode: 0o755},
			"/opt/homebrew/opt/ruby/bin/gem": {name: "gem", mode: 0o755},
		}
		statFn := func(p string) (os.FileInfo, error) {
			if fi, ok := files[filepath.ToSlash(p)]; ok {
				return fi, nil
			}
			return nil, os.ErrNotExist
		}
		evalFn := func(p string) (string, error) {
			return p, nil
		}
		got, err := findDarwinGemPath(strings.Join([]string{"/usr/bin", "/opt/homebrew/opt/ruby/bin"}, sep), statFn, evalFn)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if filepath.ToSlash(got) != "/opt/homebrew/opt/ruby/bin/gem" {
			t.Errorf("got %q, want /opt/homebrew/opt/ruby/bin/gem", filepath.ToSlash(got))
		}
	})

	t.Run("skips directories and non-executable files", func(t *testing.T) {
		files := map[string]fakeFileInfo{
			"/dir/gem":                    {name: "gem", mode: os.ModeDir | 0o755, isDir: true},
			"/nonexec/gem":                {name: "gem", mode: 0o644},
			"/Users/dev/.rbenv/shims/gem": {name: "gem", mode: 0o755},
		}
		statFn := func(p string) (os.FileInfo, error) {
			if fi, ok := files[filepath.ToSlash(p)]; ok {
				return fi, nil
			}
			return nil, os.ErrNotExist
		}
		evalFn := func(p string) (string, error) {
			return p, nil
		}
		got, err := findDarwinGemPath(strings.Join([]string{"", "/dir", "/nonexec", "/Users/dev/.rbenv/shims"}, sep), statFn, evalFn)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if filepath.ToSlash(got) != "/Users/dev/.rbenv/shims/gem" {
			t.Errorf("got %q, want /Users/dev/.rbenv/shims/gem", filepath.ToSlash(got))
		}
	})
}

func TestGemManager_GetAvailableUpdates_FiltersDefaultOnly(t *testing.T) {
	mgr := NewGemManager()
	mgr.exePath = "gem"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			switch args[0] {
			case "outdated":
				_, _ = stdout.Write([]byte("bigdecimal (1.4.1 < 4.1.4)\nbundler (1.17.2 < 4.1.2)\nio-console (0.4.7 < 0.9.6)\nrails (7.0.8 < 7.1.2)\n"))
			case "list":
				_, _ = stdout.Write([]byte("\n*** LOCAL GEMS ***\n\nbigdecimal (default: 1.4.1)\nbundler (2.5.10, default: 1.17.2)\nio-console (default: 0.4.7 arm64-darwin)\nrails (7.0.8)\n"))
			}
			return nil
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(updates) != 2 {
		t.Fatalf("expected 2 non-default updates, got %d: %+v", len(updates), updates)
	}
	if updates[0].Id != "bundler" || updates[1].Id != "rails" {
		t.Errorf("unexpected filtered updates: %+v", updates)
	}
}

func TestGemManager_GetAvailableUpdates_AllDefaultOnly(t *testing.T) {
	mgr := NewGemManager()
	mgr.exePath = "gem"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			switch args[0] {
			case "outdated":
				_, _ = stdout.Write([]byte("bigdecimal (1.4.1 < 4.1.4)\njson (2.1.0 < 3.3.0)\n"))
			case "list":
				_, _ = stdout.Write([]byte("\n*** LOCAL GEMS ***\n\nbigdecimal (default: 1.4.1)\njson (default: 2.1.0)\n"))
			}
			return nil
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(updates) != 0 {
		t.Fatalf("expected 0 updates when all are default-only, got %+v", updates)
	}
}

func TestGemManager_GetAvailableUpdates_EmptySkipsListLocal(t *testing.T) {
	var invoked [][]string
	mgr := NewGemManager()
	mgr.exePath = "gem"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			invoked = append(invoked, append([]string(nil), args...))
			return nil
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(updates) != 0 {
		t.Fatalf("expected 0 updates, got %+v", updates)
	}
	if len(invoked) != 1 || invoked[0][0] != "outdated" {
		t.Fatalf("expected only gem outdated to run when output is empty, got %v", invoked)
	}
}

func TestGemManager_GetAvailableUpdates_ListErrorFailsOpen(t *testing.T) {
	mgr := NewGemManager()
	mgr.exePath = "gem"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			if args[0] == "outdated" {
				_, _ = stdout.Write([]byte("rails (7.0.8 < 7.1.2)\n"))
				return nil
			}
			return errors.New("exit status 1")
		},
	}

	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil {
		t.Fatalf("expected fail-open nil error when gem list fails, got %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "rails" {
		t.Fatalf("expected 1 update for rails on fail-open, got %+v", updates)
	}
}

func TestGemManager_GetAvailableUpdates_ListCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mgr := NewGemManager()
	mgr.exePath = "gem"
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			if args[0] == "outdated" {
				_, _ = stdout.Write([]byte("rails (7.0.8 < 7.1.2)\n"))
				return nil
			}
			cancel()
			return context.Canceled
		},
	}

	_, err := mgr.GetAvailableUpdates(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled error, got %v", err)
	}
}
