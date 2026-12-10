package cmd

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func runSyncNixVendorHashScript(t *testing.T, bashPath string, extraEnv map[string]string, args ...string) (string, error) {
	t.Helper()
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("failed to locate repository root: %v", err)
	}
	scriptPath := filepath.ToSlash(filepath.Join(repoRoot, "scripts", "sync-nix-vendor-hash.sh"))
	cmdArgs := append([]string{scriptPath}, args...)
	c := exec.CommandContext(t.Context(), bashPath, cmdArgs...)

	stripped := map[string]bool{
		"NIX_CMD":             true,
		"GITHUB_STEP_SUMMARY": true,
		"GITHUB_OUTPUT":       true,
		"GITHUB_ACTIONS":      true,
		"PR_NUMBER":           true,
	}
	baseEnv := make([]string, 0, len(os.Environ())+len(extraEnv))
	for _, entry := range os.Environ() {
		k, _, ok := strings.Cut(entry, "=")
		if !ok || stripped[strings.ToUpper(k)] {
			continue
		}
		baseEnv = append(baseEnv, entry)
	}
	for k, v := range extraEnv {
		baseEnv = append(baseEnv, k+"="+v)
	}
	c.Env = baseEnv

	out, err := c.CombinedOutput()
	return string(out), err
}

func copyRepoFlakeForTest(t *testing.T) (rootDir string, origBytes []byte, currentHash string) {
	t.Helper()
	rootDir = t.TempDir()
	srcBytes, err := os.ReadFile(filepath.Join("..", "flake.nix"))
	if err != nil {
		t.Fatalf("failed to read repository flake.nix: %v", err)
	}
	srcBytes = bytes.ReplaceAll(srcBytes, []byte("\r\n"), []byte("\n"))
	dstPath := filepath.Join(rootDir, "flake.nix")
	if err := os.WriteFile(dstPath, srcBytes, 0644); err != nil {
		t.Fatalf("failed to write test flake.nix: %v", err)
	}
	re := regexp.MustCompile(`(?m)^\s*vendorHash\s*=\s*"([^"]*)";\s*$`)
	matches := re.FindSubmatch(srcBytes)
	if len(matches) != 2 {
		t.Fatalf("failed to parse vendorHash from repository flake.nix")
	}
	return rootDir, srcBytes, string(matches[1])
}

func TestSyncNixVendorHashScript(t *testing.T) {
	bashPath := findWorkingBash(t)
	const newHash = "sha256-AsKLdp/KNc8/kXHMZ8ETqweQpGcGTqFYPniigcGcgHM="
	const placeholderHash = "sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

	t.Run("rejects missing flake.nix", func(t *testing.T) {
		emptyDir := t.TempDir()
		mockNix := filepath.Join(emptyDir, "mock-nix.sh")
		if err := os.WriteFile(mockNix, []byte("#!/usr/bin/env bash\nexit 1\n"), 0755); err != nil {
			t.Fatalf("failed to write mock nix script: %v", err)
		}

		out, err := runSyncNixVendorHashScript(t, bashPath, map[string]string{
			"NIX_CMD": filepath.ToSlash(mockNix),
		}, "--root", filepath.ToSlash(emptyDir))
		if err == nil {
			t.Fatalf("expected non-zero exit when flake.nix is missing, got:\n%s", out)
		}
		if !strings.Contains(out, "flake.nix") {
			t.Fatalf("expected flake.nix error message, got:\n%s", out)
		}
	})

	t.Run("reports up-to-date vendorHash and preserves flake.nix", func(t *testing.T) {
		rootDir, origBytes, currentHash := copyRepoFlakeForTest(t)
		summaryFile := filepath.Join(rootDir, "summary.md")
		outputFile := filepath.Join(rootDir, "github.out")
		mockNix := filepath.Join(rootDir, "mock-nix.sh")

		mockBody := strings.Join([]string{
			"#!/usr/bin/env bash",
			"set -euo pipefail",
			"if grep -q '" + placeholderHash + "' flake.nix; then",
			"  echo \"error: hash mismatch in fixed-output derivation '/nix/store/x-pw-go-modules.drv':\" >&2",
			"  echo \"         specified: " + placeholderHash + "\" >&2",
			"  echo \"            got:    " + currentHash + "\" >&2",
			"  exit 1",
			"fi",
			"exit 0",
			"",
		}, "\n")
		if err := os.WriteFile(mockNix, []byte(mockBody), 0755); err != nil {
			t.Fatalf("failed to write mock nix script: %v", err)
		}

		out, err := runSyncNixVendorHashScript(t, bashPath, map[string]string{
			"NIX_CMD":             filepath.ToSlash(mockNix),
			"GITHUB_ACTIONS":      "true",
			"GITHUB_STEP_SUMMARY": filepath.ToSlash(summaryFile),
			"GITHUB_OUTPUT":       filepath.ToSlash(outputFile),
		}, "--root", filepath.ToSlash(rootDir), "--summary", "--github-output")
		if err != nil {
			t.Fatalf("expected up-to-date check to succeed, got %v:\n%s", err, out)
		}
		if strings.Contains(out, "::notice") {
			t.Fatalf("did not expect ::notice when vendorHash is up to date, got:\n%s", out)
		}

		gotFlake, err := os.ReadFile(filepath.Join(rootDir, "flake.nix"))
		if err != nil {
			t.Fatalf("failed to read flake.nix: %v", err)
		}
		if !bytes.Equal(gotFlake, origBytes) {
			t.Fatalf("expected flake.nix to remain unchanged")
		}

		ghOut, err := os.ReadFile(outputFile)
		if err != nil {
			t.Fatalf("failed to read GITHUB_OUTPUT: %v", err)
		}
		if !strings.Contains(string(ghOut), "changed=false") || !strings.Contains(string(ghOut), "expected_hash="+currentHash) {
			t.Fatalf("unexpected GITHUB_OUTPUT:\n%s", string(ghOut))
		}

		summaryBytes, err := os.ReadFile(summaryFile)
		if err != nil {
			t.Fatalf("failed to read GITHUB_STEP_SUMMARY: %v", err)
		}
		if !strings.Contains(string(summaryBytes), "already up to date") {
			t.Fatalf("expected up-to-date message in summary, got:\n%s", string(summaryBytes))
		}
	})

	t.Run("computes expected hash in summary mode without modifying flake.nix", func(t *testing.T) {
		rootDir, origBytes, currentHash := copyRepoFlakeForTest(t)
		summaryFile := filepath.Join(rootDir, "summary.md")
		outputFile := filepath.Join(rootDir, "github.out")
		mockNix := filepath.Join(rootDir, "mock-nix.sh")

		mockBody := strings.Join([]string{
			"#!/usr/bin/env bash",
			"set -euo pipefail",
			"echo \"error: hash mismatch in fixed-output derivation '/nix/store/x-pw-go-modules.drv':\" >&2",
			"echo \"         specified: " + placeholderHash + "\" >&2",
			"echo \"            got:    " + newHash + "\" >&2",
			"exit 1",
			"",
		}, "\n")
		if err := os.WriteFile(mockNix, []byte(mockBody), 0755); err != nil {
			t.Fatalf("failed to write mock nix script: %v", err)
		}

		out, err := runSyncNixVendorHashScript(t, bashPath, map[string]string{
			"NIX_CMD":             filepath.ToSlash(mockNix),
			"GITHUB_ACTIONS":      "true",
			"PR_NUMBER":           "89",
			"GITHUB_STEP_SUMMARY": filepath.ToSlash(summaryFile),
			"GITHUB_OUTPUT":       filepath.ToSlash(outputFile),
		}, "--root", filepath.ToSlash(rootDir), "--summary", "--github-output")
		if err != nil {
			t.Fatalf("expected summary mode to succeed, got %v:\n%s", err, out)
		}
		wantNotice := `::notice file=flake.nix,title=Nix vendorHash out of date::Update vendorHash in flake.nix to "` + newHash + `"`
		if !strings.Contains(out, wantNotice) {
			t.Fatalf("expected ::notice %q in stdout, got:\n%s", wantNotice, out)
		}

		gotFlake, err := os.ReadFile(filepath.Join(rootDir, "flake.nix"))
		if err != nil {
			t.Fatalf("failed to read flake.nix: %v", err)
		}
		if !bytes.Equal(gotFlake, origBytes) {
			t.Fatalf("expected summary mode to leave flake.nix unmodified")
		}

		summaryBytes, err := os.ReadFile(summaryFile)
		if err != nil {
			t.Fatalf("failed to read GITHUB_STEP_SUMMARY: %v", err)
		}
		summaryText := string(summaryBytes)
		for _, want := range []string{
			currentHash,
			newHash,
			`vendorHash = "` + newHash + `";`,
			`gh workflow run sync-nix-vendor-hash.yml -f pr_number=89`,
		} {
			if !strings.Contains(summaryText, want) {
				t.Fatalf("summary missing %q:\n%s", want, summaryText)
			}
		}

		ghOut, err := os.ReadFile(outputFile)
		if err != nil {
			t.Fatalf("failed to read GITHUB_OUTPUT: %v", err)
		}
		ghOutText := string(ghOut)
		for _, want := range []string{
			"current_hash=" + currentHash,
			"expected_hash=" + newHash,
			"changed=true",
		} {
			if !strings.Contains(ghOutText, want) {
				t.Fatalf("GITHUB_OUTPUT missing %q:\n%s", want, ghOutText)
			}
		}
	})

	t.Run("exits non-zero in check mode when vendorHash is out of date", func(t *testing.T) {
		rootDir, origBytes, _ := copyRepoFlakeForTest(t)
		mockNix := filepath.Join(rootDir, "mock-nix.sh")

		mockBody := strings.Join([]string{
			"#!/usr/bin/env bash",
			"set -euo pipefail",
			"echo \"got: " + newHash + "\" >&2",
			"exit 1",
			"",
		}, "\n")
		if err := os.WriteFile(mockNix, []byte(mockBody), 0755); err != nil {
			t.Fatalf("failed to write mock nix script: %v", err)
		}

		out, err := runSyncNixVendorHashScript(t, bashPath, map[string]string{
			"NIX_CMD": filepath.ToSlash(mockNix),
		}, "--root", filepath.ToSlash(rootDir), "--check")
		if err == nil {
			t.Fatalf("expected --check to fail when vendorHash is out of date, got:\n%s", out)
		}

		gotFlake, err := os.ReadFile(filepath.Join(rootDir, "flake.nix"))
		if err != nil {
			t.Fatalf("failed to read flake.nix: %v", err)
		}
		if !bytes.Equal(gotFlake, origBytes) {
			t.Fatalf("expected --check to leave flake.nix unmodified")
		}
	})

	t.Run("updates and verifies flake.nix in write mode", func(t *testing.T) {
		rootDir, _, _ := copyRepoFlakeForTest(t)
		logFile := filepath.Join(rootDir, "nix-args.log")
		outputFile := filepath.Join(rootDir, "github.out")
		mockNix := filepath.Join(rootDir, "mock-nix.sh")

		mockBody := strings.Join([]string{
			"#!/usr/bin/env bash",
			"set -euo pipefail",
			"printf '%s\\n' \"$*\" >> '" + filepath.ToSlash(logFile) + "'",
			"if grep -q '" + placeholderHash + "' flake.nix; then",
			"  echo \"         specified: " + placeholderHash + "\" >&2",
			"  echo \"            got:    " + newHash + "\" >&2",
			"  exit 1",
			"fi",
			"if grep -q '" + newHash + "' flake.nix; then",
			"  exit 0",
			"fi",
			"echo 'unexpected vendorHash in flake.nix' >&2",
			"exit 1",
			"",
		}, "\n")
		if err := os.WriteFile(mockNix, []byte(mockBody), 0755); err != nil {
			t.Fatalf("failed to write mock nix script: %v", err)
		}

		out, err := runSyncNixVendorHashScript(t, bashPath, map[string]string{
			"NIX_CMD":       filepath.ToSlash(mockNix),
			"GITHUB_OUTPUT": filepath.ToSlash(outputFile),
		}, "--root", filepath.ToSlash(rootDir), "--write", "--verify", "--github-output")
		if err != nil {
			t.Fatalf("expected --write --verify to succeed, got %v:\n%s", err, out)
		}

		gotFlake, err := os.ReadFile(filepath.Join(rootDir, "flake.nix"))
		if err != nil {
			t.Fatalf("failed to read updated flake.nix: %v", err)
		}
		if bytes.HasPrefix(gotFlake, []byte{0xEF, 0xBB, 0xBF}) {
			t.Fatalf("flake.nix unexpectedly has a UTF-8 BOM")
		}
		if bytes.Contains(gotFlake, []byte("\r\n")) {
			t.Fatalf("flake.nix unexpectedly contains CRLF line endings")
		}
		if !strings.Contains(string(gotFlake), `vendorHash = "`+newHash+`";`) {
			t.Fatalf("updated flake.nix missing new vendorHash %q:\n%s", newHash, string(gotFlake))
		}

		loggedBytes, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatalf("failed to read nix invocation log: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(loggedBytes)), "\n")
		if len(lines) != 2 {
			t.Fatalf("expected 2 nix invocations (compute + verify), got %d:\n%s", len(lines), string(loggedBytes))
		}
		for i, line := range lines {
			if line != "build --no-link --no-eval-cache .#default.goModules" {
				t.Fatalf("unexpected nix invocation #%d: %q", i+1, line)
			}
		}

		ghOut, err := os.ReadFile(outputFile)
		if err != nil {
			t.Fatalf("failed to read GITHUB_OUTPUT: %v", err)
		}
		if !strings.Contains(string(ghOut), "changed=true") {
			t.Fatalf("expected changed=true in GITHUB_OUTPUT, got:\n%s", string(ghOut))
		}
	})

	t.Run("rolls back flake.nix if verification fails or nix errors without hash mismatch", func(t *testing.T) {
		t.Run("missing hash mismatch error", func(t *testing.T) {
			rootDir, origBytes, _ := copyRepoFlakeForTest(t)
			mockNix := filepath.Join(rootDir, "mock-nix.sh")
			if err := os.WriteFile(mockNix, []byte("#!/usr/bin/env bash\necho 'network timeout' >&2\nexit 1\n"), 0755); err != nil {
				t.Fatalf("failed to write mock nix script: %v", err)
			}

			out, err := runSyncNixVendorHashScript(t, bashPath, map[string]string{
				"NIX_CMD": filepath.ToSlash(mockNix),
			}, "--root", filepath.ToSlash(rootDir), "--write")
			if err == nil {
				t.Fatalf("expected non-zero exit on nix failure, got:\n%s", out)
			}

			gotFlake, err := os.ReadFile(filepath.Join(rootDir, "flake.nix"))
			if err != nil {
				t.Fatalf("failed to read flake.nix: %v", err)
			}
			if !bytes.Equal(gotFlake, origBytes) {
				t.Fatalf("expected flake.nix to be restored on nix error")
			}
		})

		t.Run("verify failure", func(t *testing.T) {
			rootDir, origBytes, _ := copyRepoFlakeForTest(t)
			mockNix := filepath.Join(rootDir, "mock-nix.sh")
			mockBody := strings.Join([]string{
				"#!/usr/bin/env bash",
				"set -euo pipefail",
				"if grep -q '" + placeholderHash + "' flake.nix; then",
				"  echo \"got: " + newHash + "\" >&2",
				"  exit 1",
				"fi",
				"echo 'verification build failed' >&2",
				"exit 1",
				"",
			}, "\n")
			if err := os.WriteFile(mockNix, []byte(mockBody), 0755); err != nil {
				t.Fatalf("failed to write mock nix script: %v", err)
			}

			out, err := runSyncNixVendorHashScript(t, bashPath, map[string]string{
				"NIX_CMD": filepath.ToSlash(mockNix),
			}, "--root", filepath.ToSlash(rootDir), "--write", "--verify")
			if err == nil {
				t.Fatalf("expected non-zero exit on --verify failure, got:\n%s", out)
			}

			gotFlake, err := os.ReadFile(filepath.Join(rootDir, "flake.nix"))
			if err != nil {
				t.Fatalf("failed to read flake.nix: %v", err)
			}
			if !bytes.Equal(gotFlake, origBytes) {
				t.Fatalf("expected flake.nix to be rolled back after --verify failure")
			}
		})
	})
}
