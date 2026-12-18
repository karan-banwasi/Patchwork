package zypper

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/version"
)

var (
	_ pm.Manager              = (*ZypperManager)(nil)
	_ pm.Locator              = (*ZypperManager)(nil)
	_ pm.Cleaner              = (*ZypperManager)(nil)
	_ pm.Refresher            = (*ZypperManager)(nil)
	_ pm.BulkUpgrader         = (*ZypperManager)(nil)
	_ pm.DetailedBulkUpgrader = (*ZypperManager)(nil)
	_ pm.OfflineConfigurable  = (*ZypperManager)(nil)
	_ pm.NetworkDependent     = (*ZypperManager)(nil)
	_ pm.VersionedUpgrader    = (*ZypperManager)(nil)
	_ pm.IOConfigurable       = (*ZypperManager)(nil)
)

// ZypperManager implements the pm.Manager interface for openSUSE / SUSE zypper packages.
type ZypperManager struct {
	runner  pm.Runner
	exePath string
	offline bool
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
}

func NewZypperManager() *ZypperManager {
	return &ZypperManager{
		runner: pm.ExecRunner{},
		stdout: io.Discard,
		stderr: io.Discard,
	}
}

func (z *ZypperManager) Name() string {
	return "zypper"
}

func (z *ZypperManager) Aliases() []string {
	return []string{"opensuse", "suse"}
}

func (*ZypperManager) RequiresNetwork() bool { return true }
func (z *ZypperManager) SetOffline(offline bool) {
	z.offline = offline
}

func (z *ZypperManager) SetIO(stdin io.Reader, stdout, stderr io.Writer) {
	z.stdin = stdin
	if stdout != nil {
		z.stdout = stdout
	} else {
		z.stdout = io.Discard
	}
	if stderr != nil {
		z.stderr = stderr
	} else {
		z.stderr = io.Discard
	}
}

func (z *ZypperManager) ValidateID(id string) error {
	return pm.ValidateZypperID(id)
}

func (z *ZypperManager) Path() (string, error) {
	if z.exePath != "" {
		return z.exePath, nil
	}
	return zypperPath()
}

func (z *ZypperManager) Version(ctx context.Context) (string, error) {
	out, err := pm.RunVersion(ctx, z.runner, z.Path, "zypper", "--version")
	return pm.FirstLine(out), err
}

func (z *ZypperManager) IsAvailable(ctx context.Context) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	_, err := z.Path()
	return err == nil
}

func zypperPath() (string, error) {
	for _, name := range []string{"zypper"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	for _, p := range []string{"/usr/bin/zypper"} {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("zypper executable not found")
}

func (z *ZypperManager) Refresh(ctx context.Context) error {
	if z.offline {
		return nil
	}
	exe, err := z.Path()
	if err != nil {
		return err
	}
	runner := z.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	runExe, runArgs := pm.WrapSudoNonInteractive(exe, []string{"--non-interactive", "refresh"})
	var errBuf bytes.Buffer
	if err := runner.Run(ctx, runExe, runArgs, nil, io.Discard, &errBuf); err != nil {
		if msg := strings.TrimSpace(errBuf.String()); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

func (z *ZypperManager) Cleanup(ctx context.Context, out io.Writer, errOut io.Writer) error {
	exe, err := z.Path()
	if err != nil {
		//nolint:nilerr // Cleanup intentionally skips uninstalled package managers
		return nil
	}
	runner := z.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	fmt.Fprintln(out, "--- Cleaning up zypper cache ---")
	runExe, runArgs := pm.WrapSudo(exe, []string{"--non-interactive", "clean", "--all"})
	return runner.Run(ctx, runExe, runArgs, z.stdin, out, errOut)
}

func zypperIsSuccessExitCode(err error) bool {
	code, ok := pm.ExtractExitCode(err)
	// Zypper returns 102 (reboot needed) or 103 (zypper/stack restart needed) on successful transactions.
	return ok && (code == 102 || code == 103)
}

func (z *ZypperManager) UpgradePackage(ctx context.Context, id string) error {
	return z.UpgradePackages(ctx, []string{id})
}

func (z *ZypperManager) UpgradePackages(ctx context.Context, ids []string) error {
	return z.upgrade(ctx, ids, "")
}

// UpgradeTo upgrades a zypper package to a specific version via `zypper update <id>=<version>`.
func (z *ZypperManager) UpgradeTo(ctx context.Context, id, v string) error {
	if err := pm.ValidateVersion(v); err != nil {
		return err
	}
	return z.upgrade(ctx, []string{id}, v)
}

func (z *ZypperManager) upgrade(ctx context.Context, ids []string, targetVersion string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if err := z.ValidateID(id); err != nil {
			return err
		}
	}
	exe, err := z.Path()
	if err != nil {
		return err
	}
	runner := z.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	stdout := z.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := z.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	args := []string{"--non-interactive"}
	if z.offline {
		args = append(args, "--no-refresh")
	}
	args = append(args, "update")
	if targetVersion != "" && len(ids) == 1 {
		args = append(args, ids[0]+"="+targetVersion)
	} else {
		args = append(args, ids...)
	}
	runExe, runArgs := pm.WrapSudo(exe, args)
	if err := runner.Run(ctx, runExe, runArgs, z.stdin, stdout, stderr); err != nil && !zypperIsSuccessExitCode(err) {
		return fmt.Errorf("zypper update failed for %s: %w", strings.Join(ids, ", "), err)
	}
	return nil
}

// UpgradePackagesDetailed upgrades multiple zypper packages and reports per-package outcomes.
func (z *ZypperManager) UpgradePackagesDetailed(ctx context.Context, ids []string) ([]pm.BulkPackageResult, error) {
	return pm.RunDetailedBulk(ctx, ids, z.ValidateID, z.UpgradePackages, z.UpgradePackage)
}

func (z *ZypperManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	exe, err := z.Path()
	if err != nil {
		return nil, err
	}
	runner := z.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	args := []string{"--non-interactive", "--no-refresh", "--terse", "list-updates"}
	var stdout, stderr bytes.Buffer
	err = runner.Run(ctx, exe, args, nil, &stdout, &stderr)
	if err != nil {
		// zypper returns 0 (no updates), 100 (updates available), 101 (updates available, restart suggested), 106 (some repos skipped)
		if code, ok := pm.ExtractExitCode(err); !ok || (code != 100 && code != 101 && code != 106) {
			errMsg := strings.TrimSpace(stderr.String())
			if errMsg != "" {
				return nil, fmt.Errorf("zypper list-updates failed: %w (%s)", err, errMsg)
			}
			return nil, fmt.Errorf("zypper list-updates failed: %w", err)
		}
	}

	return parseZypperListUpdates(stdout.String())
}

func parseZypperListUpdates(output string) ([]pm.PackageUpdate, error) {
	var updates []pm.PackageUpdate
	lines := strings.Split(output, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "|")
		if len(parts) < 5 {
			continue
		}
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}

		// Header line has "Name" or "Current Version"
		if strings.EqualFold(parts[2], "Name") || strings.EqualFold(parts[3], "Current Version") {
			continue
		}

		repo := parts[1]
		id := parts[2]
		curVer := parts[3]
		availVer := parts[4]

		if pm.ValidateZypperID(id) != nil {
			continue
		}

		if version.IsUpgrade("zypper", curVer, availVer) {
			updates = append(updates, pm.PackageUpdate{
				Name:             id,
				Id:               id,
				Version:          curVer,
				AvailableVersion: availVer,
				Source:           repo,
				ManagerName:      "zypper",
			})
		}
	}

	sort.Slice(updates, func(i, j int) bool {
		return strings.ToLower(updates[i].Name) < strings.ToLower(updates[j].Name)
	})

	return updates, nil
}
