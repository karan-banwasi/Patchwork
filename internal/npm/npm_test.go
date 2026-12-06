package npm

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

func TestParseNpmOutdatedJSON(t *testing.T) {
	sample := `{
  "typescript": {
    "current": "5.4.2",
    "wanted": "5.5.4",
    "latest": "5.5.4",
    "dependent": "global"
  },
  "downgrade-pkg": {
    "current": "2.0.0",
    "wanted": "1.9.0",
    "latest": "1.9.0",
    "dependent": "global"
  },
  "alpha-pkg": {
    "current": "1.0.0",
    "wanted": "1.1.0",
    "latest": "1.1.0",
    "dependent": "global"
  },
  "@angular/cli": {
    "current": "17.0.0",
    "wanted": "17.3.0",
    "latest": "18.1.0",
    "dependent": "global"
  }
}`
	updates, err := parseNpmOutdatedJSON(sample)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(updates) != 3 {
		t.Fatalf("expected 3 updates (downgrade excluded), got %d: %+v", len(updates), updates)
	}
	if updates[0].Id != "@angular/cli" || updates[1].Id != "alpha-pkg" || updates[2].Id != "typescript" {
		t.Errorf("expected sorted order (@angular/cli, alpha-pkg, typescript), got: %+v", updates)
	}

	if _, err := parseNpmOutdatedJSON(`{"error":{"summary":"network failure"}}`); err == nil {
		t.Errorf("expected error for npm error JSON payload")
	}
	if _, err := parseNpmOutdatedJSON(`not-json`); err == nil {
		t.Errorf("expected error for invalid JSON payload")
	}
}

func TestNpmManager_GetAvailableUpdates_ErrorSurfaced(t *testing.T) {
	mgr := NewNpmManager()
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stderr.Write([]byte("npm ERR! EACCES"))
			return errors.New("exit status 1")
		},
	}

	_, err := mgr.GetAvailableUpdates(context.Background())
	if err == nil || !strings.Contains(err.Error(), "npm outdated failed") {
		t.Fatalf("expected npm outdated failure error, got: %v", err)
	}
}

func TestParseNpmOutdatedJSON_SkipsSentinelVersions(t *testing.T) {
	raw := `{
  "local-link": {"current": "linked", "wanted": "1.0.0", "latest": "1.0.0"},
  "missing-pkg": {"current": "MISSING", "wanted": "1.0.0", "latest": "2.0.0"},
  "git-dep": {"current": "git+https://example.com/repo.git", "wanted": "1.0.0", "latest": "1.0.0"},
  "valid-pkg": {"current": "1.0.0", "wanted": "1.0.0", "latest": "1.1.0"}
}`
	updates, err := parseNpmOutdatedJSON(raw)
	if err != nil {
		t.Fatalf("parseNpmOutdatedJSON failed: %v", err)
	}
	if len(updates) != 1 || updates[0].Id != "valid-pkg" {
		t.Errorf("expected only valid-pkg after skipping sentinel versions, got %+v", updates)
	}
}

func TestNpmManager_Version(t *testing.T) {
	mgr := NewNpmManager()
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			_, _ = stdout.Write([]byte("10.8.2\n"))
			return nil
		},
	}
	ver, err := mgr.Version(context.Background())
	if err != nil || ver != "10.8.2" {
		t.Fatalf("expected 10.8.2, got %q, %v", ver, err)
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

func TestNpmManager_OfflineMode(t *testing.T) {
	var ran [][]string
	mgr := NewNpmManager()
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
	updates, err := mgr.GetAvailableUpdates(context.Background())
	if err != nil || len(updates) != 0 {
		t.Fatalf("expected empty updates without error, got %+v, %v", updates, err)
	}
	if len(ran) != 0 {
		t.Errorf("expected 0 runner calls for GetAvailableUpdates in offline mode, got: %v", ran)
	}
	if err := mgr.UpgradePackage(context.Background(), "typescript"); err != nil {
		t.Fatalf("offline UpgradePackage failed: %v", err)
	}
	if len(ran) != 1 || !strings.Contains(strings.Join(ran[0], " "), "--offline") {
		t.Errorf("expected --offline flag in npm upgrade, got: %v", ran)
	}
}

func TestNpmManager_BulkAndDetailed(t *testing.T) {
	var ran [][]string
	mgr := NewNpmManager()
	mgr.runner = &mockRunner{
		runFunc: func(ctx context.Context, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
			ran = append(ran, append([]string(nil), args...))
			// args: install -g -- pkg1@latest pkg2@latest ...
			if len(args) > 4 {
				return errors.New("bulk failed")
			}
			if len(args) == 4 && strings.HasPrefix(args[3], "bad@") {
				return errors.New("bad failed")
			}
			return nil
		},
	}

	results, err := mgr.UpgradePackagesDetailed(context.Background(), []string{"good", "bad"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 2 || !results[0].Succeeded || results[1].Succeeded || results[1].Error == nil {
		t.Fatalf("unexpected detailed results: %+v", results)
	}
	if len(ran) != 3 {
		t.Errorf("expected 1 bulk + 2 single calls, got %v", ran)
	}
}
