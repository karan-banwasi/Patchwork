package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runSignReleaseBlobsScript(t *testing.T, bashPath string, extraEnv map[string]string, args ...string) (string, error) {
	t.Helper()
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("failed to locate repository root: %v", err)
	}
	scriptPath := filepath.ToSlash(filepath.Join(repoRoot, "scripts", "sign-release-blobs.sh"))
	cmdArgs := append([]string{scriptPath}, args...)
	c := exec.CommandContext(t.Context(), bashPath, cmdArgs...)

	baseEnv := make([]string, 0, len(os.Environ())+len(extraEnv))
	for _, entry := range os.Environ() {
		k, _, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(k, "COSIGN_CMD") {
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

func TestSignReleaseBlobsScript(t *testing.T) {
	bashPath := findWorkingBash(t)
	tmpDir := t.TempDir()

	dummyBin := filepath.Join(tmpDir, "pw.exe")
	if err := os.WriteFile(dummyBin, []byte("MZ"), 0644); err != nil {
		t.Fatalf("failed to create dummy binary: %v", err)
	}
	dummySums := filepath.Join(tmpDir, "SHA256SUMS")
	if err := os.WriteFile(dummySums, []byte("deadbeef  pw.exe\n"), 0644); err != nil {
		t.Fatalf("failed to create dummy SHA256SUMS: %v", err)
	}

	dummyBinArg := filepath.ToSlash(dummyBin)
	dummySumsArg := filepath.ToSlash(dummySums)

	t.Run("rejects missing arguments", func(t *testing.T) {
		out, err := runSignReleaseBlobsScript(t, bashPath, map[string]string{})
		if err == nil {
			t.Fatalf("expected non-zero exit when no artifacts are provided, got:\n%s", out)
		}
		if !strings.Contains(out, "Usage:") {
			t.Fatalf("expected usage message, got:\n%s", out)
		}
	})

	t.Run("rejects nonexistent artifact", func(t *testing.T) {
		missing := filepath.ToSlash(filepath.Join(tmpDir, "does-not-exist.bin"))
		out, err := runSignReleaseBlobsScript(t, bashPath, map[string]string{}, missing)
		if err == nil {
			t.Fatalf("expected non-zero exit for missing artifact, got:\n%s", out)
		}
		if !strings.Contains(out, "does not exist") {
			t.Fatalf("expected missing artifact error, got:\n%s", out)
		}
	})

	t.Run("fails when cosign binary is unavailable", func(t *testing.T) {
		out, err := runSignReleaseBlobsScript(t, bashPath, map[string]string{
			"COSIGN_CMD": "nonexistent-cosign-binary-for-test",
		}, dummyBinArg)
		if err == nil {
			t.Fatalf("expected non-zero exit when cosign is missing, got:\n%s", out)
		}
		if !strings.Contains(out, "not available") {
			t.Fatalf("expected cosign unavailable error, got:\n%s", out)
		}
	})

	t.Run("signs artifacts into .sigstore.json bundles", func(t *testing.T) {
		logFile := filepath.Join(tmpDir, "cosign-args.txt")
		mockCosign := filepath.Join(tmpDir, "mock-cosign.sh")
		mockBody := strings.Join([]string{
			"#!/usr/bin/env bash",
			"set -euo pipefail",
			"if [ \"$#\" -ne 5 ] || [ \"$1\" != \"sign-blob\" ] || [ \"$2\" != \"--yes\" ] || [ \"$3\" != \"--bundle\" ]; then",
			"  echo \"unexpected args: $*\" >&2",
			"  exit 1",
			"fi",
			"printf '%s\\n' \"$*\" >> '" + filepath.ToSlash(logFile) + "'",
			"printf '%s\\n' '{\"mediaType\":\"application/vnd.dev.sigstore.bundle.v0.3+json\"}' > \"$4\"",
			"",
		}, "\n")
		if err := os.WriteFile(mockCosign, []byte(mockBody), 0755); err != nil {
			t.Fatalf("failed to write mock cosign script: %v", err)
		}

		out, err := runSignReleaseBlobsScript(t, bashPath, map[string]string{
			"COSIGN_CMD": filepath.ToSlash(mockCosign),
		}, dummyBinArg, dummySumsArg)
		if err != nil {
			t.Fatalf("expected mock cosign signing to succeed, got %v:\n%s", err, out)
		}

		for _, artifact := range []string{dummyBin, dummySums} {
			bundlePath := artifact + ".sigstore.json"
			data, err := os.ReadFile(bundlePath)
			if err != nil {
				t.Fatalf("expected bundle %s to exist: %v", bundlePath, err)
			}
			if !strings.Contains(string(data), "application/vnd.dev.sigstore.bundle.v0.3+json") {
				t.Fatalf("unexpected bundle contents in %s: %s", bundlePath, string(data))
			}
		}

		loggedBytes, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatalf("failed to read cosign args log: %v", err)
		}
		logged := string(loggedBytes)
		if !strings.Contains(logged, "sign-blob --yes --bundle "+dummyBinArg+".sigstore.json "+dummyBinArg) {
			t.Fatalf("missing expected cosign invocation for %s in:\n%s", dummyBinArg, logged)
		}
		if !strings.Contains(logged, "sign-blob --yes --bundle "+dummySumsArg+".sigstore.json "+dummySumsArg) {
			t.Fatalf("missing expected cosign invocation for %s in:\n%s", dummySumsArg, logged)
		}
	})

	t.Run("fails when cosign leaves bundle missing or empty", func(t *testing.T) {
		noopCosign := filepath.Join(tmpDir, "noop-cosign.sh")
		if err := os.WriteFile(noopCosign, []byte("#!/usr/bin/env bash\nexit 0\n"), 0755); err != nil {
			t.Fatalf("failed to write noop cosign script: %v", err)
		}

		out, err := runSignReleaseBlobsScript(t, bashPath, map[string]string{
			"COSIGN_CMD": filepath.ToSlash(noopCosign),
		}, dummyBinArg)
		if err == nil {
			t.Fatalf("expected non-zero exit when bundle is not produced, got:\n%s", out)
		}
		if !strings.Contains(out, "non-empty bundle") {
			t.Fatalf("expected non-empty bundle error, got:\n%s", out)
		}
	})
}
