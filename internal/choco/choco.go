package choco

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/version"
)

var (
	_ pm.Manager             = (*ChocoManager)(nil)
	_ pm.Locator             = (*ChocoManager)(nil)
	_ pm.Deferrer            = (*ChocoManager)(nil)
	_ pm.OfflineConfigurable = (*ChocoManager)(nil)
	_ pm.NetworkDependent    = (*ChocoManager)(nil)
	_ pm.IOConfigurable      = (*ChocoManager)(nil)
)

// ChocoManager implements the pm.Manager interface for Chocolatey package manager.
type ChocoManager struct {
	runner  pm.Runner
	offline bool
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
}

// NewChocoManager creates a new instance of ChocoManager.
func NewChocoManager() *ChocoManager {
	return &ChocoManager{
		runner: pm.ExecRunner{},
		stdout: io.Discard,
		stderr: io.Discard,
	}
}

func (c *ChocoManager) Name() string {
	return "choco"
}

func (c *ChocoManager) Aliases() []string {
	return []string{"chocolatey"}
}

func (c *ChocoManager) SetOffline(offline bool) {
	c.offline = offline
}

func (c *ChocoManager) RequiresNetwork() bool {
	return true
}

func (c *ChocoManager) SetIO(stdin io.Reader, stdout, stderr io.Writer) {
	c.stdin = stdin
	if stdout != nil {
		c.stdout = stdout
	} else {
		c.stdout = io.Discard
	}
	if stderr != nil {
		c.stderr = stderr
	} else {
		c.stderr = io.Discard
	}
}

func (c *ChocoManager) ValidateID(id string) error {
	return pm.ValidateChocoID(id)
}

// ShouldDefer reports whether upgrading id may close or restart the host shell or terminal.
func (c *ChocoManager) ShouldDefer(id string) bool {
	switch strings.ToLower(strings.TrimSpace(id)) {
	case "powershell-core", "powershell", "pwsh", "microsoft-windows-terminal":
		return true
	default:
		return false
	}
}

// Path resolves the path to the Chocolatey executable.
func (c *ChocoManager) Path() (string, error) {
	return chocoPath()
}

// Version returns the installed Chocolatey version string.
func (c *ChocoManager) Version(ctx context.Context) (string, error) {
	return pm.RunVersion(ctx, c.runner, c.Path, "choco", "--version")
}

func (c *ChocoManager) IsAvailable(ctx context.Context) bool {
	_, err := chocoPath()
	return err == nil
}

// chocoPath resolves the path to Chocolatey executable for non-elevated operations.
func chocoPath() (string, error) {
	if p, err := trustedChocoPath(); err == nil {
		return p, nil
	}
	programData := os.Getenv("ProgramData")
	if programData != "" {
		chocoExe := filepath.Join(programData, "chocolatey", "bin", "choco.exe")
		//nolint:gosec // G703: standard %ProgramData%\chocolatey binary lookup
		if _, err := os.Stat(chocoExe); err == nil {
			return chocoExe, nil
		}
	}
	if p, err := exec.LookPath("choco.exe"); err == nil {
		return p, nil
	}
	if p, err := exec.LookPath("choco"); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("choco executable not found")
}

// GetAvailableUpdates runs `choco outdated --limit-output` to fetch available updates.
func (c *ChocoManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	if c.offline {
		return []pm.PackageUpdate{}, nil
	}
	exe, err := c.resolveExe()
	if err != nil {
		return nil, err
	}

	runner := c.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	var stdout, stderr bytes.Buffer
	err = runner.Run(ctx, exe, []string{"outdated", "--limit-output"}, nil, &stdout, &stderr)
	outputStr := stdout.String()
	stderrStr := strings.TrimSpace(stderr.String())

	updates, parseErr := parseChocoOutput(outputStr)
	if parseErr != nil {
		return nil, parseErr
	}

	if err != nil && len(updates) == 0 {
		// Chocolatey enhanced exit code 2 means no applicable/unpinned outdated packages.
		if code, ok := pm.ExtractExitCode(err); ok && code == 2 && stderrStr == "" {
			return updates, nil
		}
		errMsg := fmt.Sprintf("choco outdated failed: %v", err)
		if stderrStr != "" {
			errMsg += fmt.Sprintf(" (stderr: %s)", stderrStr)
		} else if strings.TrimSpace(outputStr) != "" {
			errMsg += fmt.Sprintf(" (stdout: %s)", strings.TrimSpace(outputStr))
		}
		return nil, fmt.Errorf("%s", errMsg)
	}

	return updates, nil
}

// parseChocoOutput parses the output of `choco outdated`.
func parseChocoOutput(output string) ([]pm.PackageUpdate, error) {
	var updates []pm.PackageUpdate
	cleanOutput := pm.StripANSI(output)
	lines := strings.Split(cleanOutput, "\n")

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "Chocolatey v") || strings.HasPrefix(trimmed, "Output format:") {
			continue
		}
		if strings.Contains(trimmed, "has determined") || strings.Contains(trimmed, "packages are outdated") {
			continue
		}

		// Pipe-delimited format (name|currentVersion|availableVersion|pinned)
		if strings.Contains(trimmed, "|") {
			parts := strings.Split(trimmed, "|")
			if len(parts) >= 3 {
				if len(parts) >= 4 && strings.EqualFold(strings.TrimSpace(parts[3]), "true") {
					continue
				}
				name := strings.TrimSpace(parts[0])
				current := strings.TrimSpace(parts[1])
				available := strings.TrimSpace(parts[2])

				if name != "" && current != "" && available != "" && pm.ValidateChocoID(name) == nil && version.IsUpgrade("choco", current, available) {
					updates = append(updates, pm.PackageUpdate{
						Name:             name,
						Id:               name,
						Version:          current,
						AvailableVersion: available,
						Source:           "chocolatey",
						ManagerName:      "choco",
					})
				}
			}
			continue
		}

		// Fallback for space-separated tabular format (e.g., "git.install 2.40.0 2.41.0 false")
		fields := strings.Fields(trimmed)
		if len(fields) >= 3 && !strings.HasPrefix(fields[0], "-") && !strings.EqualFold(fields[0], "Title") {
			if len(fields) >= 4 && strings.EqualFold(fields[3], "true") {
				continue
			}
			if !startsWithDigit(fields[1]) || !startsWithDigit(fields[2]) {
				continue
			}
			if pm.ValidateChocoID(fields[0]) == nil && version.IsUpgrade("choco", fields[1], fields[2]) {
				updates = append(updates, pm.PackageUpdate{
					Name:             fields[0],
					Id:               fields[0],
					Version:          fields[1],
					AvailableVersion: fields[2],
					Source:           "chocolatey",
					ManagerName:      "choco",
				})
			}
		}
	}

	return updates, nil
}

func startsWithDigit(s string) bool {
	return len(s) > 0 && s[0] >= '0' && s[0] <= '9'
}
