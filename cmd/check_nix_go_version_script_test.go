package cmd

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runCheckNixGoVersionScript(t *testing.T, bashPath string, extraEnv map[string]string, args ...string) (string, error) {
	t.Helper()
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("failed to locate repository root: %v", err)
	}
	scriptPath := filepath.ToSlash(filepath.Join(repoRoot, "scripts", "check-nix-go-version.sh"))
	cmdArgs := append([]string{scriptPath}, args...)
	c := exec.CommandContext(t.Context(), bashPath, cmdArgs...)

	stripped := map[string]bool{
		"GITHUB_OUTPUT":       true,
		"GITHUB_STEP_SUMMARY": true,
		"GITHUB_ACTIONS":      true,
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

func writeCheckNixGoFixture(t *testing.T, goVersion, nixVersion, channel string) (rootDir, nixExprPath string) {
	t.Helper()
	rootDir = t.TempDir()

	goMod := "module example.com/test\n\ngo " + goVersion + "\n"
	if err := os.WriteFile(filepath.Join(rootDir, "go.mod"), []byte(goMod), 0644); err != nil {
		t.Fatalf("failed to write test go.mod: %v", err)
	}

	flake := "{\n  inputs.nixpkgs.url = \"github:NixOS/nixpkgs/" + channel + "\";\n}\n"
	if err := os.WriteFile(filepath.Join(rootDir, "flake.nix"), []byte(flake), 0644); err != nil {
		t.Fatalf("failed to write test flake.nix: %v", err)
	}

	nixExprPath = filepath.Join(rootDir, "1.27.nix")
	nixExpr := "{\n  mkGoDerivation = x: x;\n}:\nmkGoDerivation {\n  version = \"" + nixVersion + "\";\n}\n"
	if err := os.WriteFile(nixExprPath, []byte(nixExpr), 0644); err != nil {
		t.Fatalf("failed to write test nix expr: %v", err)
	}

	return rootDir, nixExprPath
}

func TestCheckNixGoVersionScript(t *testing.T) {
	bashPath := findWorkingBash(t)

	t.Run("rejects unknown flag, missing nix-expr, invalid channel, and missing go.mod", func(t *testing.T) {
		rootDir, nixExprPath := writeCheckNixGoFixture(t, "1.27.4", "1.27.4", "nixos-unstable")

		if out, err := runCheckNixGoVersionScript(t, bashPath, nil, "--bogus-flag"); err == nil {
			t.Fatalf("expected non-zero exit for unknown flag, got:\n%s", out)
		}

		missingExpr := filepath.Join(rootDir, "missing.nix")
		if out, err := runCheckNixGoVersionScript(t, bashPath, nil,
			"--root", filepath.ToSlash(rootDir),
			"--nix-expr", filepath.ToSlash(missingExpr),
		); err == nil {
			t.Fatalf("expected non-zero exit for missing --nix-expr, got:\n%s", out)
		}

		if out, err := runCheckNixGoVersionScript(t, bashPath, nil,
			"--root", filepath.ToSlash(rootDir),
			"--channel", "../bad",
			"--nix-expr", filepath.ToSlash(nixExprPath),
		); err == nil {
			t.Fatalf("expected non-zero exit for invalid --channel, got:\n%s", out)
		}

		emptyDir := t.TempDir()
		if out, err := runCheckNixGoVersionScript(t, bashPath, nil,
			"--root", filepath.ToSlash(emptyDir),
			"--nix-expr", filepath.ToSlash(nixExprPath),
		); err == nil || !strings.Contains(out, "go.mod") {
			t.Fatalf("expected missing go.mod error, got err=%v:\n%s", err, out)
		}
	})

	t.Run("reports up to date when versions match and exits 0 in check mode", func(t *testing.T) {
		rootDir, nixExprPath := writeCheckNixGoFixture(t, "1.27.4", "1.27.4", "nixos-unstable")
		outFile := filepath.Join(rootDir, "github.out")
		summaryFile := filepath.Join(rootDir, "summary.md")

		out, err := runCheckNixGoVersionScript(t, bashPath, map[string]string{
			"GITHUB_OUTPUT":       filepath.ToSlash(outFile),
			"GITHUB_STEP_SUMMARY": filepath.ToSlash(summaryFile),
		},
			"--root", filepath.ToSlash(rootDir),
			"--nix-expr", filepath.ToSlash(nixExprPath),
			"--github-output",
			"--summary",
			"--check",
		)
		if err != nil {
			t.Fatalf("expected matching versions to exit 0, got %v:\n%s", err, out)
		}
		if !strings.Contains(out, "up to date") {
			t.Fatalf("expected 'up to date' in output, got:\n%s", out)
		}

		ghOutBytes, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatalf("failed to read GITHUB_OUTPUT: %v", err)
		}
		ghOut := string(ghOutBytes)
		for _, want := range []string{
			"current_version=1.27.4",
			"nix_version=1.27.4",
			"go_series=1.27",
			"nixpkgs_channel=nixos-unstable",
			"update_available=false",
		} {
			if !strings.Contains(ghOut, want) {
				t.Fatalf("GITHUB_OUTPUT missing %q:\n%s", want, ghOut)
			}
		}

		summaryBytes, err := os.ReadFile(summaryFile)
		if err != nil {
			t.Fatalf("failed to read GITHUB_STEP_SUMMARY: %v", err)
		}
		summary := string(summaryBytes)
		for _, want := range []string{
			"### Nixpkgs Go Version Check",
			"| `go.mod` version | `1.27.4` |",
			"| Nixpkgs version | `1.27.4` |",
			"| Status | up to date |",
		} {
			if !strings.Contains(summary, want) {
				t.Fatalf("summary missing %q:\n%s", want, summary)
			}
		}
	})

	t.Run("detects available update including multi-digit patch versions", func(t *testing.T) {
		cases := []struct {
			name       string
			goVersion  string
			nixVersion string
		}{
			{name: "1.27.4 to 1.27.5", goVersion: "1.27.4", nixVersion: "1.27.5"},
			{name: "1.27.9 to 1.27.10", goVersion: "1.27.9", nixVersion: "1.27.10"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rootDir, nixExprPath := writeCheckNixGoFixture(t, tc.goVersion, tc.nixVersion, "nixos-unstable")
				outFile := filepath.Join(rootDir, "github.out")
				summaryFile := filepath.Join(rootDir, "summary.md")

				out, err := runCheckNixGoVersionScript(t, bashPath, map[string]string{
					"GITHUB_OUTPUT":       filepath.ToSlash(outFile),
					"GITHUB_STEP_SUMMARY": filepath.ToSlash(summaryFile),
				},
					"--root", filepath.ToSlash(rootDir),
					"--nix-expr", filepath.ToSlash(nixExprPath),
					"--github-output",
					"--summary",
				)
				if err != nil {
					t.Fatalf("expected non-check mode to exit 0, got %v:\n%s", err, out)
				}
				if !strings.Contains(out, "update available") {
					t.Fatalf("expected 'update available' in output, got:\n%s", out)
				}

				ghOutBytes, err := os.ReadFile(outFile)
				if err != nil {
					t.Fatalf("failed to read GITHUB_OUTPUT: %v", err)
				}
				ghOut := string(ghOutBytes)
				for _, want := range []string{
					"current_version=" + tc.goVersion,
					"nix_version=" + tc.nixVersion,
					"update_available=true",
				} {
					if !strings.Contains(ghOut, want) {
						t.Fatalf("GITHUB_OUTPUT missing %q:\n%s", want, ghOut)
					}
				}

				summaryBytes, err := os.ReadFile(summaryFile)
				if err != nil {
					t.Fatalf("failed to read GITHUB_STEP_SUMMARY: %v", err)
				}
				if !strings.Contains(string(summaryBytes), "| Status | update available |") {
					t.Fatalf("summary missing update available status:\n%s", string(summaryBytes))
				}

				checkOut, checkErr := runCheckNixGoVersionScript(t, bashPath, nil,
					"--root", filepath.ToSlash(rootDir),
					"--nix-expr", filepath.ToSlash(nixExprPath),
					"--check",
				)
				if checkErr == nil {
					t.Fatalf("expected --check to exit non-zero when update available, got:\n%s", checkOut)
				}
			})
		}
	})

	t.Run("reports nixpkgs behind go.mod and exits 0 in check mode", func(t *testing.T) {
		rootDir, nixExprPath := writeCheckNixGoFixture(t, "1.27.5", "1.27.4", "nixos-unstable")
		outFile := filepath.Join(rootDir, "github.out")

		out, err := runCheckNixGoVersionScript(t, bashPath, map[string]string{
			"GITHUB_OUTPUT": filepath.ToSlash(outFile),
		},
			"--root", filepath.ToSlash(rootDir),
			"--nix-expr", filepath.ToSlash(nixExprPath),
			"--github-output",
			"--check",
		)
		if err != nil {
			t.Fatalf("expected behind status to exit 0 in --check mode, got %v:\n%s", err, out)
		}
		if !strings.Contains(out, "nixpkgs behind go.mod") {
			t.Fatalf("expected 'nixpkgs behind go.mod' in output, got:\n%s", out)
		}

		ghOutBytes, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatalf("failed to read GITHUB_OUTPUT: %v", err)
		}
		if !strings.Contains(string(ghOutBytes), "update_available=false") {
			t.Fatalf("expected update_available=false in GITHUB_OUTPUT, got:\n%s", string(ghOutBytes))
		}
	})

	t.Run("parses real repository go.mod and flake.nix", func(t *testing.T) {
		tmpDir := t.TempDir()
		nixExprPath := filepath.Join(tmpDir, "go.nix")
		if err := os.WriteFile(nixExprPath, []byte("mkGo {\n  version = \"1.27.99\";\n}\n"), 0644); err != nil {
			t.Fatalf("failed to write test nix expr: %v", err)
		}
		outFile := filepath.Join(tmpDir, "github.out")

		out, err := runCheckNixGoVersionScript(t, bashPath, map[string]string{
			"GITHUB_OUTPUT": filepath.ToSlash(outFile),
		},
			"--root", "..",
			"--nix-expr", filepath.ToSlash(nixExprPath),
			"--github-output",
		)
		if err != nil {
			t.Fatalf("expected real repo parse to succeed, got %v:\n%s", err, out)
		}

		ghOutBytes, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatalf("failed to read GITHUB_OUTPUT: %v", err)
		}
		ghOut := string(ghOutBytes)
		for _, want := range []string{
			"nixpkgs_channel=nixos-unstable",
			"nix_version=1.27.99",
			"update_available=true",
		} {
			if !strings.Contains(ghOut, want) {
				t.Fatalf("GITHUB_OUTPUT missing %q:\n%s", want, ghOut)
			}
		}
	})
}
