package apt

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
	"time"

	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/version"
)

var (
	_ pm.Manager              = (*AptManager)(nil)
	_ pm.Locator              = (*AptManager)(nil)
	_ pm.Cleaner              = (*AptManager)(nil)
	_ pm.Refresher            = (*AptManager)(nil)
	_ pm.BulkUpgrader         = (*AptManager)(nil)
	_ pm.DetailedBulkUpgrader = (*AptManager)(nil)
	_ pm.OfflineConfigurable  = (*AptManager)(nil)
	_ pm.OfflineUpgrader      = (*AptManager)(nil)
	_ pm.VersionedUpgrader    = (*AptManager)(nil)
	_ pm.IOConfigurable       = (*AptManager)(nil)
	_ pm.TimeoutProvider      = (*AptManager)(nil)
)

// AptManager implements the pm.Manager interface for Debian/Ubuntu APT packages.
type AptManager struct {
	runner  pm.Runner
	exePath string
	offline bool
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
}

func NewAptManager() *AptManager {
	return &AptManager{
		runner: pm.ExecRunner{},
		stdout: io.Discard,
		stderr: io.Discard,
	}
}

func (a *AptManager) Name() string {
	return "apt"
}

func (a *AptManager) Aliases() []string {
	return []string{"apt-get", "debian", "ubuntu"}
}

func (a *AptManager) SetOffline(offline bool) {
	a.offline = offline
}

func (a *AptManager) SetIO(stdin io.Reader, stdout, stderr io.Writer) {
	a.stdin = stdin
	if stdout != nil {
		a.stdout = stdout
	} else {
		a.stdout = io.Discard
	}
	if stderr != nil {
		a.stderr = stderr
	} else {
		a.stderr = io.Discard
	}
}

func (a *AptManager) FetchTimeout() time.Duration {
	return 2 * time.Minute
}

func (a *AptManager) ValidateID(id string) error {
	return pm.ValidateAptID(id)
}

func (a *AptManager) Path() (string, error) {
	if a.exePath != "" {
		return a.exePath, nil
	}
	return aptPath()
}

func (a *AptManager) Version(ctx context.Context) (string, error) {
	out, err := pm.RunVersion(ctx, a.runner, a.Path, "apt-get", "--version")
	return pm.FirstLine(out), err
}

func (a *AptManager) IsAvailable(ctx context.Context) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	_, err := a.Path()
	return err == nil
}

func aptPath() (string, error) {
	for _, name := range []string{"apt-get", "apt"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	for _, p := range []string{"/usr/bin/apt-get", "/usr/bin/apt"} {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("apt executable not found")
}

func (a *AptManager) Refresh(ctx context.Context) error {
	if a.offline {
		return nil
	}
	exe, err := a.Path()
	if err != nil {
		return err
	}
	runner := a.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	runExe, runArgs := pm.WrapSudoNonInteractive(exe, []string{"update"})
	var errBuf bytes.Buffer
	if err := runner.Run(ctx, runExe, runArgs, nil, io.Discard, &errBuf); err != nil {
		if msg := strings.TrimSpace(errBuf.String()); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

func (a *AptManager) Cleanup(ctx context.Context, out io.Writer, errOut io.Writer) error {
	exe, err := a.Path()
	if err != nil {
		//nolint:nilerr // Cleanup intentionally skips uninstalled package managers
		return nil
	}
	runner := a.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	fmt.Fprintln(out, "--- Cleaning up APT packages and cache ---")
	runExe, runArgs := pm.WrapSudo(exe, []string{"autoremove", "-y"})
	if err := runner.Run(ctx, runExe, runArgs, a.stdin, out, errOut); err != nil {
		return err
	}
	runExe, runArgs = pm.WrapSudo(exe, []string{"clean"})
	return runner.Run(ctx, runExe, runArgs, a.stdin, out, errOut)
}

func (a *AptManager) UpgradePackage(ctx context.Context, id string) error {
	return a.UpgradePackages(ctx, []string{id})
}

func (a *AptManager) UpgradeTo(ctx context.Context, id, v string) error {
	if err := pm.ValidateVersion(v); err != nil {
		return err
	}
	return a.upgrade(ctx, []string{id}, v)
}

func (a *AptManager) UpgradePackages(ctx context.Context, ids []string) error {
	return a.upgrade(ctx, ids, "")
}

func (a *AptManager) upgrade(ctx context.Context, ids []string, v string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if err := a.ValidateID(id); err != nil {
			return err
		}
	}
	exe, err := a.Path()
	if err != nil {
		return err
	}
	runner := a.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	stdout := a.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := a.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	args := append([]string{"install", "--only-upgrade", "-y"}, ids...)
	if v != "" {
		args[len(args)-1] += "=" + v
	}
	if a.offline {
		args = append(args, "--no-download")
	}
	runExe, runArgs := pm.WrapSudo(exe, args)
	if err := runner.Run(ctx, runExe, runArgs, a.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("apt upgrade failed for %s: %w", strings.Join(ids, ", "), err)
	}
	return nil
}

// UpgradePackagesDetailed upgrades multiple APT packages and reports per-package outcomes.
func (a *AptManager) UpgradePackagesDetailed(ctx context.Context, ids []string) ([]pm.BulkPackageResult, error) {
	return pm.RunDetailedBulk(ctx, ids, a.ValidateID, a.UpgradePackages, a.UpgradePackage)
}

func resolveAptListExe(exe string, runner pm.Runner) (string, error) {
	if !strings.HasSuffix(exe, "apt-get") {
		return exe, nil
	}
	if p, err := exec.LookPath("apt"); err == nil {
		return p, nil
	}
	if info, err := os.Stat("/usr/bin/apt"); err == nil && !info.IsDir() {
		return "/usr/bin/apt", nil
	}
	if pm.IsExecRunner(runner) {
		return "", fmt.Errorf("apt command is required to list packages (apt-get does not support 'list')")
	}
	return "apt", nil
}

func queryHeldAptPackages(ctx context.Context, runner pm.Runner) map[string]bool {
	aptMarkExe := "apt-mark"
	if pm.IsExecRunner(runner) {
		p, err := exec.LookPath("apt-mark")
		if err != nil {
			return nil
		}
		aptMarkExe = p
	}
	var stdout, stderr bytes.Buffer
	if err := runner.Run(ctx, aptMarkExe, []string{"showhold"}, nil, &stdout, &stderr); err != nil {
		return nil
	}
	held := make(map[string]bool)
	for _, line := range strings.Split(stdout.String(), "\n") {
		pkg := strings.TrimSpace(line)
		if pkg != "" {
			held[strings.ToLower(pkg)] = true
		}
	}
	if len(held) == 0 {
		return nil
	}
	return held
}

func (a *AptManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	exe, err := a.Path()
	if err != nil {
		return nil, err
	}
	runner := a.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	// Use "apt" for list --upgradable (apt-get does not support "list")
	listExe, err := resolveAptListExe(exe, runner)
	if err != nil {
		return nil, err
	}

	var stdout, stderr bytes.Buffer
	if err := runner.Run(ctx, listExe, []string{"list", "--upgradable"}, nil, &stdout, &stderr); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg != "" {
			return nil, fmt.Errorf("apt list failed: %w (%s)", err, errMsg)
		}
		return nil, fmt.Errorf("apt list failed: %w", err)
	}

	updates, err := parseAptList(stdout.String())
	if err != nil || len(updates) == 0 {
		return updates, err
	}

	if held := queryHeldAptPackages(ctx, runner); len(held) > 0 {
		filtered := make([]pm.PackageUpdate, 0, len(updates))
		for _, u := range updates {
			if !held[strings.ToLower(u.Id)] {
				filtered = append(filtered, u)
			}
		}
		return filtered, nil
	}
	return updates, nil
}

var aptLineRegex = regexp.MustCompile(`^([a-z0-9][a-z0-9+\-.:]*)\/[^\s]+\s+([^\s]+)\s+([^\s]+)\s+\[[^:\]]+:\s+([^\s\]]+)\]`)

func parseAptList(output string) ([]pm.PackageUpdate, error) {
	var updates []pm.PackageUpdate
	lines := strings.Split(output, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "Listing...") || strings.HasPrefix(line, "WARNING:") {
			continue
		}
		m := aptLineRegex.FindStringSubmatch(line)
		if len(m) == 5 {
			id := m[1]
			availVer := m[2]
			curVer := m[4]
			if pm.ValidateAptID(id) == nil && version.IsUpgrade("apt", curVer, availVer) {
				updates = append(updates, pm.PackageUpdate{
					Name:             id,
					Id:               id,
					Version:          curVer,
					AvailableVersion: availVer,
					Source:           "apt",
					ManagerName:      "apt",
				})
			}
		}
	}

	sort.Slice(updates, func(i, j int) bool {
		return strings.ToLower(updates[i].Name) < strings.ToLower(updates[j].Name)
	})

	return updates, nil
}

func (*AptManager) SupportsOfflineUpgrade() bool { return true }
