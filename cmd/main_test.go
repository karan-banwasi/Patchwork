package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestMain isolates the cmd package test suite from host user configuration,
// cache, and history files so tests remain hermetic and reproducible.
func TestMain(m *testing.M) {
	tmpDir, err := os.MkdirTemp("", "patchwork-cmd-test-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create temp dir for cmd tests: %v\n", err)
		os.Exit(1)
	}

	defaults := map[string]string{
		"PATCHWORK_CONFIG":           filepath.Join(tmpDir, "config.json"),
		"PATCHWORK_CACHE":            filepath.Join(tmpDir, "updates-cache.json"),
		"PATCHWORK_HISTORY":          filepath.Join(tmpDir, "history.jsonl"),
		"PATCHWORK_SELFUPDATE_CACHE": filepath.Join(tmpDir, "selfupdate-cache.json"),
		"PATCHWORK_NO_UPDATE_CHECK":  "1",
	}
	for k, v := range defaults {
		if _, set := os.LookupEnv(k); !set {
			_ = os.Setenv(k, v)
		}
	}

	code := m.Run()
	_ = os.RemoveAll(tmpDir)
	os.Exit(code)
}
