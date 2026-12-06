package pacman

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/version"
)

var (
	_ pm.Manager              = (*PacmanManager)(nil)
	_ pm.Locator              = (*PacmanManager)(nil)
	_ pm.Cleaner              = (*PacmanManager)(nil)
	_ pm.BulkUpgrader         = (*PacmanManager)(nil)
	_ pm.DetailedBulkUpgrader = (*PacmanManager)(nil)
	_ pm.OfflineConfigurable  = (*PacmanManager)(nil)
	_ pm.IOConfigurable       = (*PacmanManager)(nil)
)

// PacmanManager implements the pm.Manager interface for Arch Linux pacman packages.
//
// Rollback note: `pacman` does not implement pm.Rollbackable because Arch Linux
// is a rolling-release distribution where downgrading individual packages without
// synchronized shared-library rollbacks risks partial-upgrade breakage.
type PacmanManager struct {
	runner  pm.Runner
	exePath string
	offline bool
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
}

func NewPacmanManager() *PacmanManager {
	return &PacmanManager{
		runner: pm.ExecRunner{},
		stdout: io.Discard,
		stderr: io.Discard,
	}
}

func (p *PacmanManager) Name() string {
	return "pacman"
}

func (p *PacmanManager) Aliases() []string {
	return []string{"arch"}
}

func (p *PacmanManager) SetOffline(offline bool) {
	p.offline = offline
}

func (p *PacmanManager) SetIO(stdin io.Reader, stdout, stderr io.Writer) {
	p.stdin = stdin
	if stdout != nil {
		p.stdout = stdout
	} else {
		p.stdout = io.Discard
	}
	if stderr != nil {
		p.stderr = stderr
	} else {
		p.stderr = io.Discard
	}
}

func (p *PacmanManager) ValidateID(id string) error {
	return pm.ValidatePacmanID(id)
}

func (p *PacmanManager) Path() (string, error) {
	if p.exePath != "" {
		return p.exePath, nil
	}
	return pacmanPath()
}

func (p *PacmanManager) Version(ctx context.Context) (string, error) {
	out, err := pm.RunVersion(ctx, p.runner, p.Path, "pacman", "--version")
	return pm.FirstLine(out), err
}

func (p *PacmanManager) IsAvailable(ctx context.Context) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	_, err := p.Path()
	return err == nil
}

func pacmanPath() (string, error) {
	for _, name := range []string{"pacman"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	for _, p := range []string{"/usr/bin/pacman"} {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("pacman executable not found")
}

func (p *PacmanManager) Cleanup(ctx context.Context, out io.Writer, errOut io.Writer) error {
	exe, err := p.Path()
	if err != nil {
		//nolint:nilerr // Cleanup intentionally skips uninstalled package managers
		return nil
	}
	runner := p.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	fmt.Fprintln(out, "--- Cleaning up pacman package cache ---")
	runExe, runArgs := pm.WrapSudo(exe, []string{"-Sc", "--noconfirm"})
	return runner.Run(ctx, runExe, runArgs, p.stdin, out, errOut)
}

func (p *PacmanManager) UpgradePackage(ctx context.Context, id string) error {
	return p.UpgradePackages(ctx, []string{id})
}

func (p *PacmanManager) UpgradePackages(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if err := p.ValidateID(id); err != nil {
			return err
		}
	}
	exe, err := p.Path()
	if err != nil {
		return err
	}
	runner := p.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	stdout := p.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := p.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	// Arch Linux does not support partial upgrades (-Sy followed by -S <pkg>);
	// always perform a full synchronized system upgrade (-Syu).
	fmt.Fprintf(stdout, "Note: Arch Linux does not support partial upgrades; running full system upgrade (pacman -Syu) to safely upgrade: %s\n", strings.Join(ids, ", "))
	runExe, runArgs := pm.WrapSudo(exe, []string{"-Syu", "--noconfirm"})
	if err := runner.Run(ctx, runExe, runArgs, p.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("pacman upgrade failed for %s: %w", strings.Join(ids, ", "), err)
	}
	return nil
}

// UpgradePackagesDetailed upgrades multiple pacman packages and reports per-package outcomes.
func (p *PacmanManager) UpgradePackagesDetailed(ctx context.Context, ids []string) ([]pm.BulkPackageResult, error) {
	return pm.RunDetailedBulk(ctx, ids, p.ValidateID, p.UpgradePackages, p.UpgradePackage)
}

func (p *PacmanManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	runner := p.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	var stdout, stderr bytes.Buffer

	// Try checkupdates first when online (preferred for Arch because it doesn't touch local db).
	// In offline mode, skip checkupdates (which syncs a temporary remote DB) and query local pacman -Qu.
	if !p.offline {
		if checkExe, err := exec.LookPath("checkupdates"); err == nil {
			runErr := runner.Run(ctx, checkExe, nil, nil, &stdout, &stderr)
			if runErr != nil {
				// exit code 2 means up to date
				if code, ok := pm.ExtractExitCode(runErr); !ok || code != 2 {
					errMsg := strings.TrimSpace(stderr.String())
					if errMsg != "" {
						return nil, fmt.Errorf("checkupdates failed: %w (%s)", runErr, errMsg)
					}
					return nil, fmt.Errorf("checkupdates failed: %w", runErr)
				}
			}
			return parsePacmanCheckupdates(stdout.String())
		}
	}

	// Fallback to pacman -Qu
	exe, err := p.Path()
	if err != nil {
		return nil, err
	}

	runErr := runner.Run(ctx, exe, []string{"-Qu"}, nil, &stdout, &stderr)
	if runErr != nil {
		// exit code 1 (pacman -Qu) or 2 (checkupdates) means up to date
		if code, ok := pm.ExtractExitCode(runErr); !ok || (code != 1 && code != 2) {
			errMsg := strings.TrimSpace(stderr.String())
			if errMsg != "" {
				return nil, fmt.Errorf("pacman -Qu failed: %w (%s)", runErr, errMsg)
			}
			return nil, fmt.Errorf("pacman -Qu failed: %w", runErr)
		}
	}

	return parsePacmanCheckupdates(stdout.String())
}

var pacmanLineRegex = regexp.MustCompile(`^([a-z0-9][a-z0-9@._+\-]*)\s+([^\s]+)\s+->\s+([^\s]+)`)

func parsePacmanCheckupdates(output string) ([]pm.PackageUpdate, error) {
	var updates []pm.PackageUpdate
	lines := strings.Split(output, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "warning:") || strings.HasPrefix(line, "error:") || strings.Contains(line, "[ignored]") {
			continue
		}
		m := pacmanLineRegex.FindStringSubmatch(line)
		if len(m) == 4 {
			id := m[1]
			curVer := m[2]
			availVer := m[3]

			if pm.ValidatePacmanID(id) != nil {
				continue
			}

			if version.IsUpgrade("pacman", curVer, availVer) {
				updates = append(updates, pm.PackageUpdate{
					Name:             id,
					Id:               id,
					Version:          curVer,
					AvailableVersion: availVer,
					Source:           "pacman",
					ManagerName:      "pacman",
				})
			}
		}
	}

	sort.Slice(updates, func(i, j int) bool {
		return strings.ToLower(updates[i].Name) < strings.ToLower(updates[j].Name)
	})

	return updates, nil
}
