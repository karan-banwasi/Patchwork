package scoop

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/version"
)

var (
	_ pm.Manager              = (*ScoopManager)(nil)
	_ pm.Locator              = (*ScoopManager)(nil)
	_ pm.Cleaner              = (*ScoopManager)(nil)
	_ pm.Deferrer             = (*ScoopManager)(nil)
	_ pm.Refresher            = (*ScoopManager)(nil)
	_ pm.BulkUpgrader         = (*ScoopManager)(nil)
	_ pm.DetailedBulkUpgrader = (*ScoopManager)(nil)
	_ pm.OfflineConfigurable  = (*ScoopManager)(nil)
	_ pm.IOConfigurable       = (*ScoopManager)(nil)
)

// ScoopManager implements the pm.Manager interface for Scoop package manager.
type ScoopManager struct {
	runner  pm.Runner
	offline bool
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
}

// NewScoopManager creates a new instance of ScoopManager.
func NewScoopManager() *ScoopManager {
	return &ScoopManager{
		runner: pm.ExecRunner{},
		stdout: io.Discard,
		stderr: io.Discard,
	}
}

func (s *ScoopManager) Name() string {
	return "scoop"
}

func (s *ScoopManager) Aliases() []string {
	return nil
}

func (s *ScoopManager) SetOffline(offline bool) {
	s.offline = offline
}

func (s *ScoopManager) SetIO(stdin io.Reader, stdout, stderr io.Writer) {
	s.stdin = stdin
	if stdout != nil {
		s.stdout = stdout
	} else {
		s.stdout = io.Discard
	}
	if stderr != nil {
		s.stderr = stderr
	} else {
		s.stderr = io.Discard
	}
}

func (s *ScoopManager) ValidateID(id string) error {
	return pm.ValidateScoopID(id)
}

// ShouldDefer reports whether upgrading id may close or restart the host shell or terminal.
func (s *ScoopManager) ShouldDefer(id string) bool {
	norm := strings.ToLower(strings.TrimSpace(id))
	if idx := strings.LastIndexByte(norm, '/'); idx >= 0 {
		norm = norm[idx+1:]
	}
	switch norm {
	case "pwsh", "pwsh-beta", "powershell", "windows-terminal", "windows-terminal-preview":
		return true
	default:
		return false
	}
}

// Path resolves the path to the scoop CLI executable.
func (s *ScoopManager) Path() (string, error) {
	return scoopPath()
}

// Version returns the installed status/version for Scoop.
func (s *ScoopManager) Version(ctx context.Context) (string, error) {
	if _, err := scoopPath(); err != nil {
		return "", err
	}
	return "installed", nil
}

// Cleanup removes outdated package versions and clears the Scoop download cache.
func (s *ScoopManager) Cleanup(ctx context.Context, out io.Writer, errOut io.Writer) error {
	exe, err := scoopPath()
	if err != nil {
		//nolint:nilerr // Cleanup intentionally skips uninstalled package managers
		return nil
	}
	fmt.Fprintln(out, "--- Cleaning up Scoop (old versions & download cache) ---")
	runner := s.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	if err := runner.Run(ctx, exe, []string{"cleanup", "*"}, nil, out, errOut); err != nil {
		return fmt.Errorf("scoop cleanup failed: %w", err)
	}
	return runner.Run(ctx, exe, []string{"cache", "rm", "*"}, nil, out, errOut)
}

func (s *ScoopManager) IsAvailable(ctx context.Context) bool {
	_, err := scoopPath()
	return err == nil
}

// Refresh updates local Scoop buckets so subsequent `scoop status` calls compare against upstream manifests.
func (s *ScoopManager) Refresh(ctx context.Context) error {
	if s.offline {
		return nil
	}
	exe, err := s.resolveExe()
	if err != nil {
		return err
	}
	runner := s.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	var errBuf bytes.Buffer
	if err := runner.Run(ctx, exe, []string{"update"}, nil, io.Discard, &errBuf); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// scoopPath resolves the path to scoop CLI executable.
func scoopPath() (string, error) {
	// Check custom SCOOP and SCOOP_GLOBAL environment variables
	for _, envKey := range []string{"SCOOP", "SCOOP_GLOBAL"} {
		if envVal := os.Getenv(envKey); envVal != "" {
			for _, shim := range []string{"scoop.cmd", "scoop.exe"} {
				path := filepath.Join(envVal, "shims", shim)
				//nolint:gosec // G703: SCOOP/SCOOP_GLOBAL env vars intentionally specify user's Scoop root
				if _, err := os.Stat(path); err == nil {
					return path, nil
				}
			}
		}
	}

	userProfile := os.Getenv("USERPROFILE")
	if userProfile != "" {
		shimCmd := filepath.Join(userProfile, "scoop", "shims", "scoop.cmd")
		//nolint:gosec // G703: standard %USERPROFILE%\scoop shim lookup
		if _, err := os.Stat(shimCmd); err == nil {
			return shimCmd, nil
		}
		shimExe := filepath.Join(userProfile, "scoop", "shims", "scoop.exe")
		//nolint:gosec // G703: standard %USERPROFILE%\scoop shim lookup
		if _, err := os.Stat(shimExe); err == nil {
			return shimExe, nil
		}
	}
	for _, name := range []string{"scoop.cmd", "scoop.exe", "scoop"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("scoop executable not found")
}

// GetAvailableUpdates runs `scoop status` (read-only) to retrieve outdated packages.
func (s *ScoopManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	exe, err := s.resolveExe()
	if err != nil {
		return nil, err
	}

	runner := s.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	args := []string{"status"}
	if s.offline {
		args = []string{"status", "--local"}
	}

	var stdout, stderr bytes.Buffer
	err = runner.Run(ctx, exe, args, nil, &stdout, &stderr)
	outputStr := stdout.String()
	stderrStr := strings.TrimSpace(stderr.String())

	updates, parseErr := parseScoopOutput(outputStr)
	if parseErr != nil {
		return nil, parseErr
	}

	if err != nil && len(updates) == 0 {
		errMsg := fmt.Sprintf("scoop status failed: %v", err)
		if stderrStr != "" {
			errMsg += fmt.Sprintf(" (stderr: %s)", stderrStr)
		} else if strings.TrimSpace(outputStr) != "" {
			errMsg += fmt.Sprintf(" (stdout: %s)", strings.TrimSpace(outputStr))
		}
		return nil, fmt.Errorf("%s", errMsg)
	}

	return updates, nil
}

// indexRunes returns the rune index of sub within runes, or -1 if not found.
func indexRunes(runes []rune, sub string) int {
	subRunes := []rune(sub)
	if len(subRunes) == 0 {
		return 0
	}
	for i := 0; i <= len(runes)-len(subRunes); i++ {
		match := true
		for j := 0; j < len(subRunes); j++ {
			if runes[i+j] != subRunes[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// parseScoopOutput parses the output from `scoop status`.
func parseScoopOutput(output string) ([]pm.PackageUpdate, error) {
	var updates []pm.PackageUpdate
	cleanOutput := pm.StripANSI(output)
	lines := strings.Split(cleanOutput, "\n")

	headerIdx := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.Contains(trimmed, "Name") && (strings.Contains(trimmed, "Installed") || strings.Contains(trimmed, "Version")) && strings.Contains(trimmed, "Latest") {
			headerIdx = i
			break
		}
	}

	// Tabular parsing mode
	if headerIdx != -1 {
		headerRunes := []rune(lines[headerIdx])
		nameIdx := indexRunes(headerRunes, "Name")
		instIdx := indexRunes(headerRunes, "Installed")
		if instIdx == -1 {
			instIdx = indexRunes(headerRunes, "Version")
		}
		latestIdx := indexRunes(headerRunes, "Latest")

		if nameIdx != -1 && instIdx != -1 && latestIdx != -1 && nameIdx < instIdx && instIdx < latestIdx {
			// Find optional 4th column (e.g., Missing dependencies, Bucket, or Info)
			missingIdx := -1
			for _, colName := range []string{"Missing", "Dependencies", "Bucket", "Info"} {
				idx := indexRunes(headerRunes, colName)
				if idx > latestIdx && (missingIdx == -1 || idx < missingIdx) {
					missingIdx = idx
				}
			}
			infoIdx := indexRunes(headerRunes, "Info")

			startRow := headerIdx + 1
			if startRow < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[startRow]), "----") {
				startRow++
			}

			for i := startRow; i < len(lines); i++ {
				line := strings.TrimRight(lines[i], "\r\n ")
				if line == "" {
					continue
				}
				runes := []rune(line)
				if len(runes) <= latestIdx {
					continue
				}

				name := strings.TrimSpace(string(runes[nameIdx:instIdx]))
				inst := ""
				if len(runes) > latestIdx {
					inst = strings.TrimSpace(string(runes[instIdx:latestIdx]))
				} else {
					inst = strings.TrimSpace(string(runes[instIdx:]))
				}

				latest := ""
				if missingIdx != -1 && len(runes) > missingIdx {
					latest = strings.TrimSpace(string(runes[latestIdx:missingIdx]))
				} else if len(runes) > latestIdx {
					latest = strings.TrimSpace(string(runes[latestIdx:]))
				}

				info := ""
				if infoIdx != -1 && len(runes) > infoIdx {
					info = strings.ToLower(strings.TrimSpace(string(runes[infoIdx:])))
				}
				if strings.Contains(info, "held package") ||
					strings.Contains(info, "manifest removed") ||
					strings.Contains(info, "install failed") ||
					strings.Contains(info, "deprecated") {
					continue
				}

				if name != "" && latest != "" && !strings.HasPrefix(name, "-") && !strings.Contains(name, " ") && pm.ValidateScoopID(name) == nil && version.IsUpgrade("scoop", inst, latest) {
					updates = append(updates, pm.PackageUpdate{
						Name:             name,
						Id:               name,
						Version:          inst,
						AvailableVersion: latest,
						Source:           "scoop",
						ManagerName:      "scoop",
					})
				}
			}
			return updates, nil
		}
	}

	// Fallback line-by-line regex parsing (e.g., "  git: 2.40.0 -> 2.41.0")
	lineRegex := regexp.MustCompile(`^\s*([^\s:]+):\s*([^\s]+)\s*->\s*([^\s]+)`)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		matches := lineRegex.FindStringSubmatch(trimmed)
		if len(matches) == 4 && pm.ValidateScoopID(matches[1]) == nil && version.IsUpgrade("scoop", matches[2], matches[3]) {
			updates = append(updates, pm.PackageUpdate{
				Name:             matches[1],
				Id:               matches[1],
				Version:          matches[2],
				AvailableVersion: matches[3],
				Source:           "scoop",
				ManagerName:      "scoop",
			})
		}
	}

	return updates, nil
}
