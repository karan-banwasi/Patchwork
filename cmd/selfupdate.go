package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/disk"
	"github.com/karan-banwasi/patchwork/internal/filelock"
	"github.com/karan-banwasi/patchwork/internal/httputil"
	"github.com/karan-banwasi/patchwork/internal/selfupdate"
	"github.com/karan-banwasi/patchwork/internal/upgrade"
	ver "github.com/karan-banwasi/patchwork/internal/version"
	"github.com/spf13/cobra"
)

const (
	githubRepo             = "karan-banwasi/Patchwork"
	defaultGitHubAPI       = "https://api.github.com"
	maxManifestSize        = 1 << 20 // 1 MiB
	metadataTimeout        = 30 * time.Second
	binaryDownloadTime     = 10 * time.Minute
	selfUpdateBackupPrefix = ".pw-selfupdate-backup-"
	selfUpdateBackupMarker = ".patchwork-replaced"

	channelStable     = "stable"
	channelPrerelease = "prerelease"
)

func selfUpdateLockPath(exePath string) (string, error) {
	cleaned := filepath.Clean(exePath)
	sum := sha256.Sum256([]byte(cleaned))
	var base string
	if p := config.CachePath(); p != "" {
		base = filepath.Dir(p)
	} else if cacheDir, err := os.UserCacheDir(); err == nil && cacheDir != "" {
		base = filepath.Join(cacheDir, "patchwork")
	} else {
		return "", errors.New("private cache directory unavailable")
	}
	return filepath.Join(base, "locks", fmt.Sprintf("selfupdate-%x", sum[:8])), nil
}

func replaceWindowsBinary(exePath, tmpPath string, rename func(string, string) error) error {
	exeDir := filepath.Dir(exePath)
	cleanupStaleWindowsBackups(exeDir)
	backupDir, err := os.MkdirTemp(exeDir, selfUpdateBackupPrefix+"*")
	if err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	oldPath := filepath.Join(backupDir, "pw.exe")

	if err := rename(exePath, oldPath); err != nil {
		_ = os.Remove(backupDir)
		_ = os.Remove(tmpPath)
		if errors.Is(err, fs.ErrPermission) || os.IsPermission(err) {
			return fmt.Errorf("cannot replace %s: installed in a protected location; rerun elevated or use the package manager that installed it", exePath)
		}
		return fmt.Errorf("failed to move running binary: %w", err)
	}

	if err := rename(tmpPath, exePath); err != nil {
		_ = os.Remove(tmpPath)
		if restoreErr := rename(oldPath, exePath); restoreErr != nil {
			return fmt.Errorf("replacement failed (%w), recover original from %s: %w", err, oldPath, restoreErr)
		}
		_ = os.Remove(backupDir)
		return fmt.Errorf("failed to replace binary with new version: %w", err)
	}

	// Best-effort cleanup of .old binary (on Windows this may remain until next update)
	if rmErr := os.Remove(oldPath); rmErr == nil || os.IsNotExist(rmErr) {
		_ = os.Remove(backupDir)
	} else {
		// Only completed replacements are safe to collect. Older markers
		// were written before replacement and may identify a recovery copy.
		_ = os.WriteFile(filepath.Join(backupDir, selfUpdateBackupMarker), []byte("pw"), 0600)
	}
	return nil
}

func cleanupStaleWindowsBackups(exeDir string) {
	entries, err := os.ReadDir(exeDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		if !strings.HasPrefix(entry.Name(), selfUpdateBackupPrefix) {
			continue
		}
		dirPath := filepath.Join(exeDir, entry.Name())
		markerPath := filepath.Join(dirPath, selfUpdateBackupMarker)
		if _, err := os.Lstat(markerPath); err != nil {
			continue
		}
		oldPath := filepath.Join(dirPath, "pw.exe")
		if err := os.Remove(oldPath); err != nil && !os.IsNotExist(err) {
			continue
		}
		_ = os.Remove(markerPath)
		_ = os.Remove(dirPath)
	}
}

var (
	selfUpdateAPIBaseURL = defaultGitHubAPI
	selfUpdateHTTPClient *http.Client
)

type selfUpdateOptions struct {
	force              bool
	skipAttestation    bool
	requireAttestation bool
	offline            bool
	check              bool
	prerelease         bool
	channel            string
	json               bool
}

type selfUpdateJSONOutput struct {
	SchemaVersion   string `json:"schema_version"`
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	UpdateAvailable bool   `json:"update_available"`
	Channel         string `json:"channel"`
	ReleaseURL      string `json:"release_url"`
	Updated         *bool  `json:"updated,omitempty"`
}

type ghRelease struct {
	TagName    string    `json:"tag_name"`
	HTMLURL    string    `json:"html_url"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Assets     []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	URL                string `json:"url"`
}

type ghAttestationsResponse struct {
	Attestations []struct {
		Bundle json.RawMessage `json:"bundle"`
	} `json:"attestations"`
}

// isNewerVersion compares two semantic version tags (e.g. "v1.0.5" vs "v1.0.4").
func isNewerVersion(current, latest string) bool {
	return ver.IsUpgrade("selfupdate", current, latest)
}

// extractExpectedSHA256 parses KaranBanwasi.Patchwork.installer.yaml content and returns
// the expected SHA256 hash (uppercase hex) for the given architecture ("x64" or "arm64").
func extractExpectedSHA256(installerYAML, arch string) string {
	lines := strings.Split(installerYAML, "\n")
	inMatchingArch := false
	archPattern := regexp.MustCompile(`(?i)^\s*-?\s*Architecture:\s*(\S+)`)
	shaPattern := regexp.MustCompile(`(?i)^\s*InstallerSha256:\s*([A-Fa-f0-9]{64})`)

	for _, line := range lines {
		if m := archPattern.FindStringSubmatch(line); len(m) == 2 {
			inMatchingArch = strings.EqualFold(m[1], arch)
			continue
		}
		if inMatchingArch {
			if m := shaPattern.FindStringSubmatch(line); len(m) == 2 {
				return strings.ToUpper(m[1])
			}
		}
	}
	return ""
}

// detectManagedInstall checks whether the executable path belongs to a package manager.
func detectManagedInstall(exePath string) error {
	normalized := strings.ReplaceAll(strings.ToLower(exePath), "/", `\`)
	slashLower := strings.ReplaceAll(strings.ToLower(exePath), `\`, "/")
	switch {
	case strings.Contains(normalized, `\microsoft\winget\packages\`) || strings.Contains(normalized, `\microsoft\winget\links\`):
		return fmt.Errorf("patchwork was installed with winget; run: winget upgrade KaranBanwasi.Patchwork (or pass --force to override)")
	case strings.Contains(normalized, `\scoop\apps\`) || strings.Contains(normalized, `\scoop\shims\`):
		return fmt.Errorf("patchwork was installed with Scoop; run: scoop update pw (or pass --force to override)")
	case strings.Contains(normalized, `\chocolatey\bin\`) || strings.Contains(normalized, `\chocolatey\lib\`):
		return fmt.Errorf("patchwork was installed with Chocolatey; run: choco upgrade patchwork (or pass --force to override)")
	case strings.Contains(slashLower, "/cellar/patchwork/") || strings.Contains(slashLower, "/cellar/pw/") || strings.Contains(slashLower, "/opt/homebrew/") || strings.Contains(slashLower, "/home/linuxbrew/") || strings.Contains(slashLower, "/.linuxbrew/"):
		return fmt.Errorf("patchwork was installed with Homebrew; run: brew update && brew upgrade pw (or pass --force to override)")
	case strings.HasPrefix(slashLower, "/snap/") || strings.Contains(slashLower, "/snap/bin/"):
		return fmt.Errorf("patchwork was installed with Snap; run: snap refresh pw (or pass --force to override)")
	case strings.Contains(slashLower, "/nix/store/"):
		return fmt.Errorf("patchwork is running from the read-only Nix store (%s); update via your Nix flake or profile (or pass --force to override)", exePath)
	}
	return nil
}

// resolveBinaryAsset maps GOOS and GOARCH to the expected release binary asset name.
func resolveBinaryAsset(goos, goarch string) (string, error) {
	switch goos {
	case "windows":
		switch goarch {
		case "amd64":
			return "pw.exe", nil
		case "arm64":
			return "pw-arm64.exe", nil
		default:
			return "", fmt.Errorf("unsupported architecture for windows: %s", goarch)
		}
	case "darwin":
		switch goarch {
		case "arm64":
			return "pw-darwin-arm64", nil
		case "amd64":
			return "pw-darwin-amd64", nil
		default:
			return "", fmt.Errorf("unsupported architecture for darwin: %s", goarch)
		}
	case "linux":
		switch goarch {
		case "amd64":
			return "pw-linux-amd64", nil
		case "arm64":
			return "pw-linux-arm64", nil
		default:
			return "", fmt.Errorf("unsupported architecture for linux: %s", goarch)
		}
	default:
		return "", fmt.Errorf("unsupported operating system: %s", goos)
	}
}

// parseSHA256Sums parses standard SHA256SUMS content (lines of "<hash> [*]<filename>")
// and returns a map of filename to uppercase hex SHA256.
func parseSHA256Sums(content string) map[string]string {
	result := make(map[string]string)
	lines := strings.Split(content, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hash := fields[0]
		if len(hash) != 64 {
			continue
		}
		if _, err := hex.DecodeString(hash); err != nil {
			continue
		}
		rest := strings.TrimSpace(line[len(hash):])
		rest = strings.TrimPrefix(rest, "*")
		rest = strings.TrimSpace(rest)
		rest = strings.TrimPrefix(rest, "./")
		rest = strings.TrimPrefix(rest, `.\`)
		rest = strings.ReplaceAll(rest, `\`, "/")
		var filename string
		if idx := strings.LastIndex(rest, "/"); idx != -1 {
			filename = rest[idx+1:]
		} else {
			filename = rest
		}
		if filename != "" {
			result[filename] = strings.ToUpper(hash)
		}
	}
	return result
}

// downloadAssetBytes downloads small metadata or manifest assets (limited to maxManifestSize).
func downloadAssetBytes(ctx context.Context, client *http.Client, asset *ghAsset, token string) ([]byte, error) {
	manCtx, manCancel := context.WithTimeout(ctx, metadataTimeout)
	defer manCancel()

	targetURL := asset.BrowserDownloadURL
	useAPI := token != "" && asset.URL != ""
	if useAPI {
		targetURL = asset.URL
	}

	req, err := http.NewRequestWithContext(manCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to build asset request: %w", err)
	}
	req.Header.Set("User-Agent", "Patchwork-CLI")
	if useAPI {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/octet-stream")
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to download asset: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("asset download returned status %d", resp.StatusCode)
	}

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestSize))
	if err != nil {
		return nil, fmt.Errorf("failed to read asset: %w", err)
	}
	return bodyBytes, nil
}

// Tests replace the verifier with one anchored to their ephemeral trust root.
var verifyAttestationBundle = selfupdate.VerifyBundle

func verifyAttestationGate(ctx context.Context, client *http.Client, apiBaseURL, repo, filePath, actualSHA string, token string) error {
	pinnedWorkflow := fmt.Sprintf("%s/.github/workflows/release.yml", repo)

	if apiBaseURL == defaultGitHubAPI {
		if ghExe, err := exec.LookPath("gh"); err == nil {
			attCtx, attCancel := context.WithTimeout(ctx, metadataTimeout)
			defer attCancel()
			var outBuf bytes.Buffer
			attCmd := exec.CommandContext(attCtx, ghExe, "attestation", "verify", filePath, "--repo", repo, "--signer-workflow", pinnedWorkflow)
			attCmd.Stdout = &outBuf
			attCmd.Stderr = &outBuf
			if err := attCmd.Run(); err != nil {
				errOutput := strings.TrimSpace(outBuf.String())
				lowerOut := strings.ToLower(errOutput)
				isGhEnvFallback := strings.Contains(lowerOut, "not logged") ||
					strings.Contains(lowerOut, "authentication") ||
					strings.Contains(lowerOut, "unknown command") ||
					strings.Contains(lowerOut, "gh auth login") ||
					strings.Contains(lowerOut, "no github token")
				if !isGhEnvFallback {
					if errOutput != "" {
						return fmt.Errorf("GitHub artifact attestation verification failed: %w (%s)", err, errOutput)
					}
					return fmt.Errorf("GitHub artifact attestation verification failed: %w", err)
				}
			} else {
				return nil
			}
		}
	}

	// Fallback when gh CLI is not installed: query GitHub attestations API directly
	attCtx, attCancel := context.WithTimeout(ctx, metadataTimeout)
	defer attCancel()
	url := fmt.Sprintf("%s/repos/%s/attestations/sha256:%s", strings.TrimRight(apiBaseURL, "/"), repo, strings.ToLower(actualSHA))
	req, err := http.NewRequestWithContext(attCtx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("failed to build attestation query request: %w", err)
	}
	req.Header.Set("User-Agent", "Patchwork-CLI")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to query GitHub attestations API: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("no GitHub build provenance attestation found for digest %s; refusing to update without authentic provenance (pass --skip-attestation to bypass)", actualSHA)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub attestations API returned status %d", resp.StatusCode)
	}

	var attResp ghAttestationsResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxManifestSize)).Decode(&attResp); err != nil {
		return fmt.Errorf("failed to decode attestation response: %w", err)
	}
	if len(attResp.Attestations) == 0 {
		return fmt.Errorf("zero attestations found for digest %s; refusing to update without authentic provenance", actualSHA)
	}

	var lastErr error
	verified := false
	for i, att := range attResp.Attestations {
		if len(att.Bundle) == 0 {
			lastErr = fmt.Errorf("attestation bundle [%d] is empty", i)
			continue
		}
		if err := verifyAttestationBundle(att.Bundle, repo, pinnedWorkflow, actualSHA); err != nil {
			lastErr = err
			continue
		}
		verified = true
		break
	}

	if !verified {
		if lastErr != nil {
			return fmt.Errorf("cryptographic verification of build provenance attestation failed: %w", lastErr)
		}
		return fmt.Errorf("zero valid cryptographic attestations found for digest %s", actualSHA)
	}

	return nil
}

func githubTokenFromEnv() string {
	if token := os.Getenv("GH_TOKEN"); token != "" {
		return token
	}
	return os.Getenv("GITHUB_TOKEN")
}

func normalizeChannel(ch string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(ch))
	if norm == "" {
		return "", nil
	}
	if norm != channelStable && norm != channelPrerelease {
		return "", fmt.Errorf("invalid channel %q: must be %q or %q", ch, channelStable, channelPrerelease)
	}
	return norm, nil
}

func resolveChannel(flagChannel string, prerelease bool, cfg *config.Config) (string, error) {
	if flagChannel != "" {
		if _, err := normalizeChannel(flagChannel); err != nil {
			return "", err
		}
	}
	if prerelease {
		return channelPrerelease, nil
	}
	if flagChannel != "" {
		return normalizeChannel(flagChannel)
	}
	if cfg != nil && cfg.Defaults.Channel != "" {
		ch, err := normalizeChannel(cfg.Defaults.Channel)
		if err != nil {
			return "", err
		}
		if ch != "" {
			return ch, nil
		}
	}
	return channelStable, nil
}

func fetchTargetRelease(ctx context.Context, client *http.Client, apiBaseURL, channel, token string) (*ghRelease, error) {
	metaCtx, metaCancel := context.WithTimeout(ctx, metadataTimeout)
	defer metaCancel()

	base := strings.TrimRight(apiBaseURL, "/")
	var apiURL string
	if channel == channelPrerelease {
		apiURL = fmt.Sprintf("%s/repos/%s/releases?per_page=10", base, githubRepo)
	} else {
		apiURL = fmt.Sprintf("%s/repos/%s/releases/latest", base, githubRepo)
	}

	req, err := http.NewRequestWithContext(metaCtx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Patchwork-CLI")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to query GitHub releases: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API returned status %d", resp.StatusCode)
	}

	if channel == channelPrerelease {
		var releases []ghRelease
		if err := json.NewDecoder(io.LimitReader(resp.Body, maxManifestSize)).Decode(&releases); err != nil {
			return nil, fmt.Errorf("failed to decode release info: %w", err)
		}
		var best *ghRelease
		for i := range releases {
			r := &releases[i]
			if r.Draft || r.TagName == "" {
				continue
			}
			if best == nil || isNewerVersion(best.TagName, r.TagName) {
				best = r
			}
		}
		if best == nil {
			return nil, fmt.Errorf("no eligible releases found")
		}
		return best, nil
	}

	var rel ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxManifestSize)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("failed to decode release info: %w", err)
	}
	if rel.TagName == "" {
		return nil, fmt.Errorf("no release tag found")
	}
	if rel.Draft || rel.Prerelease {
		return nil, fmt.Errorf("release %s is a draft or prerelease; refusing to update", rel.TagName)
	}
	return &rel, nil
}

func performSelfUpdate(ctx context.Context, client *http.Client, apiBaseURL, currentVersion, goos, goarch, exePath string, opts selfUpdateOptions, out io.Writer, errOut ...io.Writer) error {
	warnOut := out
	if len(errOut) > 0 && errOut[0] != nil {
		warnOut = errOut[0]
	}
	if opts.skipAttestation && opts.requireAttestation {
		return fmt.Errorf("cannot specify both --skip-attestation and --require-attestation")
	}

	channel, err := resolveChannel(opts.channel, opts.prerelease, nil)
	if err != nil {
		return err
	}

	var exeDir string
	var assetName string
	if !opts.check {
		if !opts.force {
			if err := detectManagedInstall(exePath); err != nil {
				return err
			}
		}

		exeDir = filepath.Dir(exePath)
		assetName, err = resolveBinaryAsset(goos, goarch)
		if err != nil {
			return err
		}
	}

	if !opts.json {
		fmt.Fprintf(out, "Checking for Patchwork updates (current: %s)...\n", currentVersion)
	}

	token := githubTokenFromEnv()
	rel, err := fetchTargetRelease(ctx, client, apiBaseURL, channel, token)
	if err != nil {
		return err
	}

	updateAvailable := isNewerVersion(currentVersion, rel.TagName)

	if opts.check {
		if opts.json {
			return encodeIndentedJSON(out, selfUpdateJSONOutput{
				SchemaVersion:   upgrade.CurrentSchemaVersion,
				CurrentVersion:  currentVersion,
				LatestVersion:   rel.TagName,
				UpdateAvailable: updateAvailable,
				Channel:         channel,
				ReleaseURL:      rel.HTMLURL,
			})
		}
		if updateAvailable {
			fmt.Fprintf(out, "A new version of Patchwork is available: %s -> %s (channel: %s)\n", currentVersion, rel.TagName, channel)
			if rel.HTMLURL != "" {
				fmt.Fprintf(out, "Release URL: %s\n", rel.HTMLURL)
			}
		} else {
			fmt.Fprintf(out, "Patchwork is already up to date (%s).\n", currentVersion)
		}
		return nil
	}

	if !updateAvailable {
		if opts.json {
			updated := false
			return encodeIndentedJSON(out, selfUpdateJSONOutput{
				SchemaVersion:   upgrade.CurrentSchemaVersion,
				CurrentVersion:  currentVersion,
				LatestVersion:   rel.TagName,
				UpdateAvailable: false,
				Channel:         channel,
				ReleaseURL:      rel.HTMLURL,
				Updated:         &updated,
			})
		}
		fmt.Fprintf(out, "Patchwork is already up to date (%s).\n", currentVersion)
		return nil
	}

	lockPath, err := selfUpdateLockPath(exePath)
	if err != nil {
		return fmt.Errorf("cannot lock executable for update: %w", err)
	}
	unlock, err := filelock.Acquire(ctx, lockPath)
	if err != nil {
		return fmt.Errorf("cannot lock executable for update: %w", err)
	}
	defer unlock()

	var targetAsset *ghAsset
	var sha256SumsAsset *ghAsset
	var wingetYamlAsset *ghAsset

	for i := range rel.Assets {
		switch rel.Assets[i].Name {
		case assetName:
			targetAsset = &rel.Assets[i]
		case "SHA256SUMS":
			sha256SumsAsset = &rel.Assets[i]
		case "KaranBanwasi.Patchwork.installer.yaml":
			wingetYamlAsset = &rel.Assets[i]
		}
	}

	// Compatibility fallback for Windows asset names
	if targetAsset == nil && goos == "windows" {
		altName := ""
		if goarch == "amd64" {
			altName = "pw-windows-amd64.exe"
		} else if goarch == "arm64" {
			altName = "pw-windows-arm64.exe"
		}
		if altName != "" {
			for i := range rel.Assets {
				if rel.Assets[i].Name == altName {
					targetAsset = &rel.Assets[i]
					assetName = altName
					break
				}
			}
		}
	}

	if targetAsset == nil {
		return fmt.Errorf("release %s does not contain asset %q", rel.TagName, assetName)
	}

	var expectedSHA string
	if sha256SumsAsset != nil {
		bodyBytes, err := downloadAssetBytes(ctx, client, sha256SumsAsset, token)
		if err != nil {
			return fmt.Errorf("failed to download checksum manifest (SHA256SUMS): %w", err)
		}
		sums := parseSHA256Sums(string(bodyBytes))
		expectedSHA = sums[assetName]
		if expectedSHA == "" {
			return fmt.Errorf("release %s SHA256SUMS does not contain checksum for %s; refusing to update", rel.TagName, assetName)
		}
	} else if goos == "windows" && wingetYamlAsset != nil {
		bodyBytes, err := downloadAssetBytes(ctx, client, wingetYamlAsset, token)
		if err != nil {
			return fmt.Errorf("failed to download checksum manifest: %w", err)
		}
		wingetArch := "x64"
		if goarch == "arm64" {
			wingetArch = "arm64"
		}
		expectedSHA = extractExpectedSHA256(string(bodyBytes), wingetArch)
		if expectedSHA == "" {
			return fmt.Errorf("could not determine expected SHA256 for %s; refusing to update", assetName)
		}
	} else {
		if goos == "windows" {
			return fmt.Errorf("release %s has no checksum manifest (neither SHA256SUMS nor winget installer yaml); refusing to update", rel.TagName)
		}
		return fmt.Errorf("release %s has no SHA256SUMS checksum manifest; refusing to update", rel.TagName)
	}

	if !opts.json {
		fmt.Fprintf(out, "Downloading Patchwork %s (%s)...\n", rel.TagName, assetName)
	}

	dlCtx, dlCancel := context.WithTimeout(ctx, binaryDownloadTime)
	defer dlCancel()

	dlURL := targetAsset.BrowserDownloadURL
	useAPI := token != "" && targetAsset.URL != ""
	if useAPI {
		dlURL = targetAsset.URL
	}
	reqDL, err := http.NewRequestWithContext(dlCtx, http.MethodGet, dlURL, nil)
	if err != nil {
		return err
	}
	reqDL.Header.Set("User-Agent", "Patchwork-CLI")
	if useAPI {
		reqDL.Header.Set("Authorization", "Bearer "+token)
		reqDL.Header.Set("Accept", "application/octet-stream")
	}

	respDL, err := client.Do(reqDL)
	if err != nil {
		return fmt.Errorf("failed to download release asset: %w", err)
	}
	defer respDL.Body.Close()

	if respDL.StatusCode != http.StatusOK {
		return fmt.Errorf("asset download returned status %d", respDL.StatusCode)
	}

	if respDL.ContentLength > selfupdate.MaxBinarySize {
		return fmt.Errorf("update exceeds 256 MiB")
	}
	if respDL.ContentLength > 0 {
		if err := disk.Require(exeDir, uint64(respDL.ContentLength)); err != nil {
			return err
		}
	}
	tempPattern := "pw-update-*"
	if goos == "windows" {
		tempPattern = "pw-update-*.exe"
	}

	tmpFile, err := os.CreateTemp(exeDir, tempPattern)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) || os.IsPermission(err) {
			return fmt.Errorf("cannot write to %s: installed in a protected location; rerun elevated or use the package manager that installed it", exeDir)
		}
		return fmt.Errorf("failed to create temporary file in %s: %w", exeDir, err)
	}
	tmpPath := tmpFile.Name()

	defer os.Remove(tmpPath)
	actualSHA, err := selfupdate.Stage(tmpFile, respDL.Body)
	if err != nil {
		return fmt.Errorf("stage downloaded binary: %w", err)
	}
	if !strings.EqualFold(actualSHA, expectedSHA) {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("SHA256 checksum mismatch for %s: expected %s, got %s", assetName, expectedSHA, actualSHA)
	}
	if !opts.json {
		fmt.Fprintf(out, "Verified SHA256 checksum (%s).\n", actualSHA[:12])
	}

	// Attestation verification gate: fail closed if attestation fails or is required and missing
	if !opts.skipAttestation {
		if err := verifyAttestationGate(ctx, client, apiBaseURL, githubRepo, tmpPath, actualSHA, token); err != nil {
			_ = os.Remove(tmpPath)
			return fmt.Errorf("provenance attestation verification gate failed: %w", err)
		}
		if !opts.json {
			fmt.Fprintln(out, "Verified GitHub build provenance attestation.")
		}
	} else if !opts.json {
		fmt.Fprintln(warnOut, "Warning: Skipping build provenance attestation verification (--skip-attestation).")
	}

	if err := os.Chmod(tmpPath, 0755); err != nil { //nolint:gosec // Verified executable must run for all users.
		return fmt.Errorf("set executable permissions: %w", err)
	}

	if goos == "windows" {
		if err := replaceWindowsBinary(exePath, tmpPath, os.Rename); err != nil {
			return err
		}
	} else {
		if err := os.Rename(tmpPath, exePath); err != nil {
			_ = os.Remove(tmpPath)
			if errors.Is(err, fs.ErrPermission) || os.IsPermission(err) {
				return fmt.Errorf("cannot replace %s: installed in a protected location; rerun elevated or use the package manager that installed it", exePath)
			}
			return fmt.Errorf("failed to replace binary with new version: %w", err)
		}
	}

	if opts.json {
		updated := true
		return encodeIndentedJSON(out, selfUpdateJSONOutput{
			SchemaVersion:   upgrade.CurrentSchemaVersion,
			CurrentVersion:  currentVersion,
			LatestVersion:   rel.TagName,
			UpdateAvailable: true,
			Channel:         channel,
			ReleaseURL:      rel.HTMLURL,
			Updated:         &updated,
		})
	}

	fmt.Fprintf(out, "Successfully updated Patchwork to %s!\n", rel.TagName)
	return nil
}

func defaultSelfUpdateHTTPClient() *http.Client {
	// Timeout=0 avoids capping the 10-minute binary download via http.Client.Timeout;
	// per-request context timeouts govern metadata (30s) and binary downloads (10m).
	return httputil.NewClient(httputil.WithTimeout(0))
}

func newSelfUpdateCmd() *cobra.Command {
	var opts selfUpdateOptions

	cmd := &cobra.Command{
		Use:     "self-update",
		Aliases: []string{"update"},
		Short:   "Update Patchwork (pw) to the latest release",
		Long:    `Check GitHub Releases for a newer version of Patchwork and update the executable in-place.`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.offline || isEnvTruthy("PATCHWORK_OFFLINE") {
				return errors.New("self-update requires network access and cannot run in --offline mode")
			}

			cfg, cfgErr := config.Load()
			if cfgErr != nil {
				return fmt.Errorf("failed to load configuration: %w", cfgErr)
			}
			resolvedChannel, err := resolveChannel(opts.channel, opts.prerelease, cfg)
			if err != nil {
				return err
			}
			opts.channel = resolvedChannel

			var exePath string
			if !opts.check {
				exePath, err = os.Executable()
				if err != nil {
					return fmt.Errorf("failed to determine current executable path: %w", err)
				}
				exePath, err = filepath.EvalSymlinks(exePath)
				if err != nil {
					return fmt.Errorf("failed to resolve executable symlink: %w", err)
				}
			}

			client := selfUpdateHTTPClient
			if client == nil {
				client = defaultSelfUpdateHTTPClient()
			}
			return performSelfUpdate(
				cmd.Context(),
				client,
				selfUpdateAPIBaseURL,
				version,
				runtime.GOOS,
				runtime.GOARCH,
				exePath,
				opts,
				cmd.OutOrStdout(),
				cmd.ErrOrStderr(),
			)
		},
	}

	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Force self-update even if installed via a package manager (Winget, Scoop, Chocolatey, Homebrew, Snap, or Nix)")
	cmd.Flags().BoolVar(&opts.skipAttestation, "skip-attestation", false, "Skip build provenance attestation verification")
	cmd.Flags().BoolVar(&opts.requireAttestation, "require-attestation", false, "Require build provenance attestation (fails if attestation is missing or unverifiable)")
	cmd.Flags().BoolVar(&opts.offline, "offline", false, "Disable network access")
	cmd.Flags().BoolVar(&opts.check, "check", false, "Check for a newer version without downloading or replacing the binary")
	cmd.Flags().BoolVar(&opts.prerelease, "prerelease", false, "Include prerelease versions (shorthand for --channel prerelease)")
	cmd.Flags().StringVar(&opts.channel, "channel", "", "Release channel to check or update from (stable or prerelease)")
	cmd.Flags().BoolVar(&opts.json, "json", false, "Output self-update status in JSON format")

	return cmd
}
