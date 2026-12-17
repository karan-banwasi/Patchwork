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

func runUpdateManifestsScript(t *testing.T, bashPath string, args ...string) (string, error) {
	t.Helper()
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("failed to locate repository root: %v", err)
	}
	scriptPath := filepath.ToSlash(filepath.Join(repoRoot, "scripts", "update-manifests.sh"))
	cmdArgs := append([]string{scriptPath}, args...)
	c := exec.CommandContext(t.Context(), bashPath, cmdArgs...)
	out, err := c.CombinedOutput()
	return string(out), err
}

func copyManifestFixtures(t *testing.T) string {
	t.Helper()
	tmpRoot := t.TempDir()
	relFiles := []string{
		filepath.Join("Formula", "pw.rb"),
		filepath.Join("bucket", "pw.json"),
		filepath.Join("winget", "KaranBanwasi.Patchwork.yaml"),
		filepath.Join("winget", "KaranBanwasi.Patchwork.installer.yaml"),
		filepath.Join("winget", "KaranBanwasi.Patchwork.locale.en-US.yaml"),
		"flake.nix",
	}
	for _, rel := range relFiles {
		src := filepath.Join("..", rel)
		data, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("failed to read %s: %v", src, err)
		}
		dst := filepath.Join(tmpRoot, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			t.Fatalf("failed to create directory for %s: %v", dst, err)
		}
		if err := os.WriteFile(dst, data, 0644); err != nil {
			t.Fatalf("failed to write %s: %v", dst, err)
		}
	}
	return tmpRoot
}

func assertUpdatedFormula(t *testing.T, tmpRoot, version, tag, shaDarwinArm64, shaDarwinAmd64, shaLinuxArm64, shaLinuxAmd64 string) {
	t.Helper()
	formulaBytes, err := os.ReadFile(filepath.Join(tmpRoot, "Formula", "pw.rb"))
	if err != nil {
		t.Fatalf("failed to read updated Formula/pw.rb: %v", err)
	}
	if bytes.HasPrefix(formulaBytes, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("Formula/pw.rb unexpectedly has a UTF-8 BOM")
	}
	if bytes.Contains(formulaBytes, []byte("\r\n")) {
		t.Fatalf("Formula/pw.rb unexpectedly contains CRLF line endings")
	}
	formulaText := string(formulaBytes)
	wantFragments := []string{
		`version "` + version + `"`,
		`url "https://github.com/karan-banwasi/Patchwork/releases/download/` + tag + `/pw-darwin-arm64", using: :nounzip`,
		`sha256 "` + strings.ToLower(shaDarwinArm64) + `"`,
		`url "https://github.com/karan-banwasi/Patchwork/releases/download/` + tag + `/pw-darwin-amd64", using: :nounzip`,
		`sha256 "` + strings.ToLower(shaDarwinAmd64) + `"`,
		`url "https://github.com/karan-banwasi/Patchwork/releases/download/` + tag + `/pw-linux-arm64", using: :nounzip`,
		`sha256 "` + strings.ToLower(shaLinuxArm64) + `"`,
		`url "https://github.com/karan-banwasi/Patchwork/releases/download/` + tag + `/pw-linux-amd64", using: :nounzip`,
		`sha256 "` + strings.ToLower(shaLinuxAmd64) + `"`,
		`url "https://github.com/karan-banwasi/Patchwork.git", branch: "main"`,
		`chmod 0755, bin/"pw"`,
	}
	for _, want := range wantFragments {
		if !strings.Contains(formulaText, want) {
			t.Fatalf("Formula/pw.rb missing expected fragment %q, got:\n%s", want, formulaText)
		}
	}
}

func TestUpdateManifestsScript(t *testing.T) {
	bashPath := findWorkingBash(t)

	const (
		shaX64         = "AaBbCcDdEeFf00112233445566778899AaBbCcDdEeFf00112233445566778899"
		shaArm64       = "11223344556677889900aabbccddeeff11223344556677889900AABBCCDDEEFF"
		shaDarwinArm64 = "ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789"
		shaDarwinAmd64 = "0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF"
		shaLinuxArm64  = "FEDCBA9876543210FEDCBA9876543210FEDCBA9876543210FEDCBA9876543210"
		shaLinuxAmd64  = "99887766554433221100FFEEDDCCBBAA99887766554433221100FFEEDDCCBBAA"
	)

	t.Run("rejects missing required arguments", func(t *testing.T) {
		out, err := runUpdateManifestsScript(t, bashPath)
		if err == nil {
			t.Fatalf("expected non-zero exit when required arguments are missing, got output:\n%s", out)
		}
	})

	t.Run("rejects missing platform sha256", func(t *testing.T) {
		out, err := runUpdateManifestsScript(
			t,
			bashPath,
			"--version", "9.8.7",
			"--sha-x64", shaX64,
			"--sha-arm64", shaArm64,
		)
		if err == nil {
			t.Fatalf("expected non-zero exit when darwin/linux sha256 flags are omitted, got output:\n%s", out)
		}
		if !strings.Contains(strings.ToLower(out), "sha") {
			t.Fatalf("expected sha validation error, got:\n%s", out)
		}
	})

	t.Run("rejects invalid sha256 checksum", func(t *testing.T) {
		out, err := runUpdateManifestsScript(
			t,
			bashPath,
			"--version", "9.8.7",
			"--sha-x64", "not-a-sha",
			"--sha-arm64", shaArm64,
			"--sha-darwin-arm64", shaDarwinArm64,
			"--sha-darwin-amd64", shaDarwinAmd64,
			"--sha-linux-arm64", shaLinuxArm64,
			"--sha-linux-amd64", shaLinuxAmd64,
		)
		if err == nil {
			t.Fatalf("expected non-zero exit for invalid sha256 checksum, got output:\n%s", out)
		}
		if !strings.Contains(strings.ToLower(out), "sha") {
			t.Fatalf("expected sha validation error, got:\n%s", out)
		}
	})

	t.Run("updates Formula, Scoop bucket, Winget manifests, and Nix flake cleanly", func(t *testing.T) {
		tmpRoot := copyManifestFixtures(t)

		out, err := runUpdateManifestsScript(
			t,
			bashPath,
			"--version", "9.8.7",
			"--tag", "v9.8.7",
			"--sha-x64", shaX64,
			"--sha-arm64", shaArm64,
			"--sha-darwin-arm64", shaDarwinArm64,
			"--sha-darwin-amd64", shaDarwinAmd64,
			"--sha-linux-arm64", shaLinuxArm64,
			"--sha-linux-amd64", shaLinuxAmd64,
			"--repo", "karan-banwasi/Patchwork",
			"--root", filepath.ToSlash(tmpRoot),
		)
		if err != nil {
			t.Fatalf("expected update-manifests.sh to succeed, got %v:\n%s", err, out)
		}

		assertUpdatedFormula(t, tmpRoot, "9.8.7", "v9.8.7", shaDarwinArm64, shaDarwinAmd64, shaLinuxArm64, shaLinuxAmd64)

		scoopBytes, err := os.ReadFile(filepath.Join(tmpRoot, "bucket", "pw.json"))
		if err != nil {
			t.Fatalf("failed to read updated bucket/pw.json: %v", err)
		}
		type scoopArch struct {
			URL  string `json:"url"`
			Hash string `json:"hash"`
			Bin  any    `json:"bin"`
		}
		type scoopManifest struct {
			Version      string               `json:"version"`
			Bin          any                  `json:"bin"`
			Architecture map[string]scoopArch `json:"architecture"`
		}
		var scoop scoopManifest
		if err := json.Unmarshal(scoopBytes, &scoop); err != nil {
			t.Fatalf("failed to unmarshal bucket/pw.json: %v\n%s", err, string(scoopBytes))
		}
		if scoop.Version != "9.8.7" {
			t.Fatalf("expected Scoop version 9.8.7, got %q", scoop.Version)
		}
		if scoop.Bin != nil {
			t.Fatalf("expected no top-level Scoop bin (breaks arm64), got %#v", scoop.Bin)
		}
		if got := scoop.Architecture["64bit"]; got.URL != "https://github.com/karan-banwasi/Patchwork/releases/download/v9.8.7/pw.exe" || got.Hash != strings.ToLower(shaX64) || got.Bin != "pw.exe" {
			t.Fatalf("unexpected Scoop 64bit architecture entry: %+v", got)
		}
		gotArm64 := scoop.Architecture["arm64"]
		if gotArm64.URL != "https://github.com/karan-banwasi/Patchwork/releases/download/v9.8.7/pw-arm64.exe" || gotArm64.Hash != strings.ToLower(shaArm64) {
			t.Fatalf("unexpected Scoop arm64 architecture entry: %+v", gotArm64)
		}
		arm64BinBytes, err := json.Marshal(gotArm64.Bin)
		if err != nil || string(arm64BinBytes) != `[["pw-arm64.exe","pw"]]` {
			t.Fatalf("expected Scoop arm64 bin [[\"pw-arm64.exe\",\"pw\"]], got %s (err=%v)", string(arm64BinBytes), err)
		}

		wingetFiles := []string{
			"KaranBanwasi.Patchwork.yaml",
			"KaranBanwasi.Patchwork.locale.en-US.yaml",
			"KaranBanwasi.Patchwork.installer.yaml",
		}
		wingetContents := make(map[string]string, len(wingetFiles))
		for _, name := range wingetFiles {
			b, err := os.ReadFile(filepath.Join(tmpRoot, "winget", name))
			if err != nil {
				t.Fatalf("failed to read updated winget/%s: %v", name, err)
			}
			if bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
				t.Fatalf("winget/%s unexpectedly has a UTF-8 BOM", name)
			}
			if bytes.Contains(b, []byte("\r\n")) {
				t.Fatalf("winget/%s unexpectedly contains CRLF line endings", name)
			}
			text := string(b)
			if !strings.Contains(text, "PackageVersion: 9.8.7") {
				t.Fatalf("winget/%s missing PackageVersion: 9.8.7, got:\n%s", name, text)
			}
			wingetContents[name] = text
		}

		localeText := wingetContents["KaranBanwasi.Patchwork.locale.en-US.yaml"]
		if !strings.Contains(localeText, "ReleaseNotesUrl: https://github.com/karan-banwasi/Patchwork/releases/tag/v9.8.7") {
			t.Fatalf("locale manifest missing updated ReleaseNotesUrl, got:\n%s", localeText)
		}

		installerText := wingetContents["KaranBanwasi.Patchwork.installer.yaml"]
		wantInstallerFragments := []string{
			"InstallerUrl: https://github.com/karan-banwasi/Patchwork/releases/download/v9.8.7/pw.exe",
			"InstallerSha256: " + strings.ToUpper(shaX64),
			"InstallerUrl: https://github.com/karan-banwasi/Patchwork/releases/download/v9.8.7/pw-arm64.exe",
			"InstallerSha256: " + strings.ToUpper(shaArm64),
		}
		for _, want := range wantInstallerFragments {
			if !strings.Contains(installerText, want) {
				t.Fatalf("installer manifest missing %q, got:\n%s", want, installerText)
			}
		}

		flakeBytes, err := os.ReadFile(filepath.Join(tmpRoot, "flake.nix"))
		if err != nil {
			t.Fatalf("failed to read updated flake.nix: %v", err)
		}
		if bytes.HasPrefix(flakeBytes, []byte{0xEF, 0xBB, 0xBF}) {
			t.Fatalf("flake.nix unexpectedly has a UTF-8 BOM")
		}
		if bytes.Contains(flakeBytes, []byte("\r\n")) {
			t.Fatalf("flake.nix unexpectedly contains CRLF line endings")
		}
		flakeText := string(flakeBytes)
		if !strings.Contains(flakeText, `version = "9.8.7";`) {
			t.Fatalf("flake.nix missing updated package version = \"9.8.7\";, got:\n%s", flakeText)
		}
		if strings.Contains(flakeText, `version = "0.3.3";`) {
			t.Fatalf("flake.nix still contains old version = \"0.3.3\";, got:\n%s", flakeText)
		}
	})

	t.Run("populates all 6 platform shas from --sha256sums with explicit override precedence", func(t *testing.T) {
		tmpRoot := copyManifestFixtures(t)
		sumsFile := filepath.Join(t.TempDir(), "SHA256SUMS")
		sumsContent := strings.Join([]string{
			"# Release checksums",
			shaX64 + " *./pw.exe",
			shaArm64 + "  pw-arm64.exe",
			shaDarwinArm64 + "  pw-darwin-arm64",
			shaDarwinAmd64 + "  pw-darwin-amd64",
			shaLinuxArm64 + "  pw-linux-arm64",
			"0000000000000000000000000000000000000000000000000000000000000000  pw-linux-amd64",
		}, "\n") + "\n"
		if err := os.WriteFile(sumsFile, []byte(sumsContent), 0644); err != nil {
			t.Fatalf("failed to write SHA256SUMS: %v", err)
		}

		out, err := runUpdateManifestsScript(
			t,
			bashPath,
			"--version", "9.8.8",
			"--sha256sums", filepath.ToSlash(sumsFile),
			"--sha-linux-amd64", shaLinuxAmd64,
			"--repo", "karan-banwasi/Patchwork",
			"--root", filepath.ToSlash(tmpRoot),
		)
		if err != nil {
			t.Fatalf("expected update-manifests.sh with --sha256sums to succeed, got %v:\n%s", err, out)
		}

		assertUpdatedFormula(t, tmpRoot, "9.8.8", "v9.8.8", shaDarwinArm64, shaDarwinAmd64, shaLinuxArm64, shaLinuxAmd64)
	})
}
