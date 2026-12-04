package cmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

type mockCleanManager struct {
	name      string
	available bool
	cleanErr  error
	cleaned   bool
}

func (m *mockCleanManager) Name() string                     { return m.name }
func (m *mockCleanManager) Aliases() []string                { return nil }
func (m *mockCleanManager) IsAvailable(context.Context) bool { return m.available }
func (m *mockCleanManager) GetAvailableUpdates(context.Context) ([]pm.PackageUpdate, error) {
	return nil, nil
}
func (m *mockCleanManager) UpgradePackage(context.Context, string) error { return nil }
func (m *mockCleanManager) ValidateID(string) error                      { return nil }
func (m *mockCleanManager) Cleanup(ctx context.Context, stdout, stderr io.Writer) error {
	m.cleaned = true
	return m.cleanErr
}

func TestCleanupCmd_ValidatesManagerBeforeCacheDeleteAndPropagatesErrors(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("PATCHWORK_CONFIG", filepath.Join(tmpDir, "config.json"))
	cacheFile := filepath.Join(tmpDir, "updates-cache.json")
	t.Setenv("PATCHWORK_CACHE", cacheFile)

	if err := os.WriteFile(cacheFile, []byte(`{}`), 0600); err != nil {
		t.Fatalf("write cache file: %v", err)
	}

	// 1. Unknown -m manager must not delete updates cache
	cmdBad := NewRootCmd()
	cmdBad.SetArgs([]string{"cleanup", "-m", "nonexistent-mgr"})
	if err := cmdBad.Execute(); err == nil {
		t.Fatalf("expected error for unknown manager")
	}
	if _, err := os.Stat(cacheFile); err != nil {
		t.Fatalf("expected updates cache to remain untouched on invalid -m, stat err: %v", err)
	}

	// 2. Cleaner failure propagates non-nil error
	failMgr := &mockCleanManager{
		name:      "scoop",
		available: true,
		cleanErr:  errors.New("disk full"),
	}
	registryOverride = pm.NewRegistry(failMgr)
	t.Cleanup(func() { registryOverride = nil })

	var outBuf, errBuf bytes.Buffer
	cmdFail := NewRootCmd()
	cmdFail.SetOut(&outBuf)
	cmdFail.SetErr(&errBuf)
	cmdFail.SetArgs([]string{"cleanup"})
	err := cmdFail.Execute()
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("expected cleanup error 'disk full' to propagate, got: %v", err)
	}
	if !failMgr.cleaned {
		t.Errorf("expected failMgr.Cleanup to be called")
	}
}
