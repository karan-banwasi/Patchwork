package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runReleaseDownloadsScript(t *testing.T, bashPath string, args ...string) (string, error) {
	t.Helper()
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("failed to locate repository root: %v", err)
	}
	scriptPath := filepath.ToSlash(filepath.Join(repoRoot, "scripts", "release-downloads.sh"))
	cmdArgs := append([]string{scriptPath}, args...)
	c := exec.CommandContext(t.Context(), bashPath, cmdArgs...)
	out, err := c.CombinedOutput()
	return string(out), err
}

func TestReleaseDownloadsScript(t *testing.T) {
	bashPath := findWorkingBash(t)

	t.Run("rejects unknown flag, invalid format, and missing input file", func(t *testing.T) {
		if out, err := runReleaseDownloadsScript(t, bashPath, "--bogus-flag"); err == nil {
			t.Fatalf("expected non-zero exit for unknown flag, got:\n%s", out)
		}
		if out, err := runReleaseDownloadsScript(t, bashPath, "--format", "xml"); err == nil {
			t.Fatalf("expected non-zero exit for invalid format, got:\n%s", out)
		}
		missing := filepath.ToSlash(filepath.Join(t.TempDir(), "missing.json"))
		if out, err := runReleaseDownloadsScript(t, bashPath, "--input", missing); err == nil {
			t.Fatalf("expected non-zero exit for missing input file, got:\n%s", out)
		}
	})

	t.Run("aggregates paginated releases, legacy asset names, and ignores auxiliary files", func(t *testing.T) {
		tmpDir := t.TempDir()
		fixturePath := filepath.Join(tmpDir, "releases.json")
		// Simulate gh api --paginate --slurp nested array structure
		fixture := `[
  [
    {
      "tag_name": "v0.4.0",
      "published_at": "2026-04-01T10:00:00Z",
      "prerelease": false,
      "draft": false,
      "assets": [
        {"name": "pw.exe", "download_count": 40},
        {"name": "pw.exe.sigstore.json", "download_count": 99},
        {"name": "pw-arm64.exe", "download_count": 5},
        {"name": "pw-darwin-arm64", "download_count": 30},
        {"name": "pw-darwin-amd64", "download_count": 10},
        {"name": "pw-linux-amd64", "download_count": 20},
        {"name": "pw-linux-arm64", "download_count": 4},
        {"name": "SHA256SUMS", "download_count": 200},
        {"name": "KaranBanwasi.Patchwork.yaml", "download_count": 50},
        {"name": "patchwork.spdx.json", "download_count": 12}
      ]
    },
    {
      "tag_name": "v0.5.0-rc.1",
      "published_at": "2026-04-15T12:00:00Z",
      "prerelease": true,
      "draft": false,
      "assets": [
        {"name": "pw.exe", "download_count": 3},
        {"name": "pw-linux-amd64", "download_count": 2}
      ]
    }
  ],
  [
    {
      "tag_name": "v0.1.0",
      "published_at": "2026-01-10T08:00:00Z",
      "prerelease": false,
      "draft": false,
      "assets": [
        {"name": "pw-windows-amd64.exe", "download_count": 15},
        {"name": "pw-windows-arm64.exe", "download_count": 1},
        {"name": "pw-darwin-arm64", "download_count": 6}
      ]
    },
    {
      "tag_name": "v0.0.1-draft",
      "published_at": "2026-01-01T00:00:00Z",
      "prerelease": false,
      "draft": true,
      "assets": [
        {"name": "pw.exe", "download_count": 999}
      ]
    }
  ]
]`
		if err := os.WriteFile(fixturePath, []byte(fixture), 0644); err != nil {
			t.Fatalf("failed to write fixture JSON: %v", err)
		}

		outJSONPath := filepath.Join(tmpDir, "out", "stats.json")
		outMDPath := filepath.Join(tmpDir, "out", "stats.md")

		stdout, err := runReleaseDownloadsScript(
			t,
			bashPath,
			"--repo", "karan-banwasi/Patchwork",
			"--input", filepath.ToSlash(fixturePath),
			"--format", "json",
			"--out-json", filepath.ToSlash(outJSONPath),
			"--out-markdown", filepath.ToSlash(outMDPath),
		)
		if err != nil {
			t.Fatalf("release-downloads.sh failed: %v\n%s", err, stdout)
		}

		type summaryReport struct {
			GeneratedAt          string         `json:"generated_at"`
			Repo                 string         `json:"repo"`
			TotalBinaryDownloads int            `json:"total_binary_downloads"`
			ByOS                 map[string]int `json:"by_os"`
			ByPlatform           map[string]int `json:"by_platform"`
			Releases             []struct {
				Tag            string         `json:"tag"`
				PublishedAt    string         `json:"published_at"`
				Prerelease     bool           `json:"prerelease"`
				TotalDownloads int            `json:"total_downloads"`
				Platforms      map[string]int `json:"platforms"`
			} `json:"releases"`
		}

		var got summaryReport
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("failed to parse JSON stdout: %v\n%s", err, stdout)
		}
		if got.Repo != "karan-banwasi/Patchwork" {
			t.Fatalf("unexpected repo %q", got.Repo)
		}
		if got.GeneratedAt == "" {
			t.Fatal("expected non-empty generated_at timestamp")
		}
		// Total = (40+5+30+10+20+4) + (3+2) + (15+1+6) = 109 + 5 + 22 = 136
		if got.TotalBinaryDownloads != 136 {
			t.Fatalf("expected total_binary_downloads=136, got %d", got.TotalBinaryDownloads)
		}
		if got.ByOS["windows"] != 64 || got.ByOS["darwin"] != 46 || got.ByOS["linux"] != 26 {
			t.Fatalf("unexpected by_os counts: %+v", got.ByOS)
		}
		if got.ByPlatform["windows/amd64"] != 58 ||
			got.ByPlatform["windows/arm64"] != 6 ||
			got.ByPlatform["darwin/arm64"] != 36 ||
			got.ByPlatform["darwin/amd64"] != 10 ||
			got.ByPlatform["linux/amd64"] != 22 ||
			got.ByPlatform["linux/arm64"] != 4 {
			t.Fatalf("unexpected by_platform counts: %+v", got.ByPlatform)
		}
		if len(got.Releases) != 3 {
			t.Fatalf("expected 3 non-draft releases, got %d", len(got.Releases))
		}
		if got.Releases[0].Tag != "v0.4.0" || got.Releases[0].TotalDownloads != 109 || got.Releases[0].Prerelease {
			t.Fatalf("unexpected first release: %+v", got.Releases[0])
		}
		if got.Releases[1].Tag != "v0.5.0-rc.1" || got.Releases[1].TotalDownloads != 5 || !got.Releases[1].Prerelease {
			t.Fatalf("unexpected second release: %+v", got.Releases[1])
		}
		if got.Releases[2].Tag != "v0.1.0" || got.Releases[2].TotalDownloads != 22 || got.Releases[2].Platforms["windows/amd64"] != 15 {
			t.Fatalf("unexpected third release: %+v", got.Releases[2])
		}

		// Verify --out-json file matches stdout JSON and uses LF
		fileJSON, err := os.ReadFile(outJSONPath)
		if err != nil {
			t.Fatalf("failed to read --out-json file: %v", err)
		}
		if bytes.Contains(fileJSON, []byte("\r\n")) {
			t.Fatalf("--out-json file unexpectedly contains CRLF")
		}
		var fromFile summaryReport
		if err := json.Unmarshal(fileJSON, &fromFile); err != nil {
			t.Fatalf("failed to parse --out-json file: %v", err)
		}
		if fromFile.TotalBinaryDownloads != 136 {
			t.Fatalf("expected --out-json total 136, got %d", fromFile.TotalBinaryDownloads)
		}

		// Verify --out-markdown file
		fileMD, err := os.ReadFile(outMDPath)
		if err != nil {
			t.Fatalf("failed to read --out-markdown file: %v", err)
		}
		if bytes.Contains(fileMD, []byte("\r\n")) {
			t.Fatalf("--out-markdown file unexpectedly contains CRLF")
		}
		mdText := string(fileMD)
		for _, want := range []string{
			"# Patchwork Release Binary Downloads",
			"- **Total Binary Downloads:** 136",
			"| Windows | 64 |",
			"| macOS | 46 |",
			"| Linux | 26 |",
			"| `v0.4.0` | 2026-04-01 | stable | 109 |",
			"| `v0.5.0-rc.1` | 2026-04-15 | prerelease | 5 |",
			"| `v0.1.0` | 2026-01-10 | stable | 22 |",
		} {
			if !strings.Contains(mdText, want) {
				t.Fatalf("markdown report missing %q, got:\n%s", want, mdText)
			}
		}

		// Also verify table format renders cleanly
		tableOut, err := runReleaseDownloadsScript(
			t,
			bashPath,
			"--repo", "karan-banwasi/Patchwork",
			"--input", filepath.ToSlash(fixturePath),
			"--format", "table",
		)
		if err != nil {
			t.Fatalf("release-downloads.sh --format table failed: %v\n%s", err, tableOut)
		}
		if !strings.Contains(tableOut, "Total Binary Downloads: 136") || !strings.Contains(tableOut, "v0.4.0") {
			t.Fatalf("unexpected table output:\n%s", tableOut)
		}
	})
}
