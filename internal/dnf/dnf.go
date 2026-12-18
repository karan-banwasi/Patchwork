package dnf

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
	_ pm.Manager              = (*DnfManager)(nil)
	_ pm.Locator              = (*DnfManager)(nil)
	_ pm.Cleaner              = (*DnfManager)(nil)
	_ pm.Refresher            = (*DnfManager)(nil)
	_ pm.BulkUpgrader         = (*DnfManager)(nil)
	_ pm.DetailedBulkUpgrader = (*DnfManager)(nil)
	_ pm.OfflineConfigurable  = (*DnfManager)(nil)
	_ pm.OfflineUpgrader      = (*DnfManager)(nil)
	_ pm.VersionedUpgrader    = (*DnfManager)(nil)
	_ pm.SecurityProvider     = (*DnfManager)(nil)
	_ pm.IOConfigurable       = (*DnfManager)(nil)
	_ pm.TimeoutProvider      = (*DnfManager)(nil)
)

// DnfManager implements the pm.Manager interface for Fedora/RHEL DNF packages.
type DnfManager struct {
	runner  pm.Runner
	exePath string
	offline bool
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
}

func NewDnfManager() *DnfManager {
	return &DnfManager{
		runner: pm.ExecRunner{},
		stdout: io.Discard,
		stderr: io.Discard,
	}
}

func (d *DnfManager) Name() string {
	return "dnf"
}

func (d *DnfManager) Aliases() []string {
	return []string{"yum", "fedora", "rhel"}
}

func (d *DnfManager) SetOffline(offline bool) {
	d.offline = offline
}

func (d *DnfManager) SetIO(stdin io.Reader, stdout, stderr io.Writer) {
	d.stdin = stdin
	if stdout != nil {
		d.stdout = stdout
	} else {
		d.stdout = io.Discard
	}
	if stderr != nil {
		d.stderr = stderr
	} else {
		d.stderr = io.Discard
	}
}

func (d *DnfManager) FetchTimeout() time.Duration {
	return 2 * time.Minute
}

func (d *DnfManager) ValidateID(id string) error {
	return pm.ValidateDnfID(id)
}

func (d *DnfManager) Path() (string, error) {
	if d.exePath != "" {
		return d.exePath, nil
	}
	return dnfPath()
}

func (d *DnfManager) Version(ctx context.Context) (string, error) {
	out, err := pm.RunVersion(ctx, d.runner, d.Path, "dnf", "--version")
	return pm.FirstLine(out), err
}

func (d *DnfManager) IsAvailable(ctx context.Context) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	_, err := d.Path()
	return err == nil
}

func dnfPath() (string, error) {
	for _, name := range []string{"dnf", "yum"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	for _, p := range []string{"/usr/bin/dnf", "/usr/bin/yum"} {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	return "", fmt.Errorf("dnf executable not found")
}

func (d *DnfManager) Refresh(ctx context.Context) error {
	if d.offline {
		return nil
	}
	exe, err := d.Path()
	if err != nil {
		return err
	}
	runner := d.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	runExe, runArgs := pm.WrapSudoNonInteractive(exe, []string{"makecache"})
	var errBuf bytes.Buffer
	if err := runner.Run(ctx, runExe, runArgs, nil, io.Discard, &errBuf); err != nil {
		if msg := strings.TrimSpace(errBuf.String()); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

func (d *DnfManager) Cleanup(ctx context.Context, out io.Writer, errOut io.Writer) error {
	exe, err := d.Path()
	if err != nil {
		//nolint:nilerr // Cleanup intentionally skips uninstalled package managers
		return nil
	}
	runner := d.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	fmt.Fprintln(out, "--- Cleaning up DNF cache and packages ---")
	runExe, runArgs := pm.WrapSudo(exe, []string{"clean", "all"})
	if err := runner.Run(ctx, runExe, runArgs, d.stdin, out, errOut); err != nil {
		return err
	}
	runExe, runArgs = pm.WrapSudo(exe, []string{"autoremove", "-y"})
	return runner.Run(ctx, runExe, runArgs, d.stdin, out, errOut)
}

func (d *DnfManager) UpgradePackage(ctx context.Context, id string) error {
	return d.UpgradePackages(ctx, []string{id})
}

func (d *DnfManager) UpgradePackages(ctx context.Context, ids []string) error {
	return d.upgrade(ctx, ids, "")
}

func (d *DnfManager) UpgradeTo(ctx context.Context, id, v string) error {
	if err := pm.ValidateVersion(v); err != nil {
		return err
	}
	return d.upgrade(ctx, []string{id}, v)
}

func (d *DnfManager) upgrade(ctx context.Context, ids []string, v string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if err := d.ValidateID(id); err != nil {
			return err
		}
	}
	exe, err := d.Path()
	if err != nil {
		return err
	}
	runner := d.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	stdout := d.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := d.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	args := []string{"upgrade", "-y"}
	if d.offline {
		args = append(args, "--cacheonly")
	}
	if v != "" {
		args = append(args, ids[0]+"-"+v)
	} else {
		args = append(args, ids...)
	}
	runExe, runArgs := pm.WrapSudo(exe, args)
	if err := runner.Run(ctx, runExe, runArgs, d.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("dnf upgrade failed for %s: %w", strings.Join(ids, ", "), err)
	}
	return nil
}

// UpgradePackagesDetailed upgrades multiple DNF packages and reports per-package outcomes.
func (d *DnfManager) UpgradePackagesDetailed(ctx context.Context, ids []string) ([]pm.BulkPackageResult, error) {
	return pm.RunDetailedBulk(ctx, ids, d.ValidateID, d.UpgradePackages, d.UpgradePackage)
}

func parseInstalledRPMOutput(output string) map[string]string {
	installed := make(map[string]string)
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		id := fields[0]
		ver := strings.TrimPrefix(fields[1], "(none):")
		if existing, ok := installed[id]; !ok || version.Compare("dnf", existing, ver) < 0 {
			installed[id] = ver
		}
	}
	return installed
}

func (d *DnfManager) queryInstalledRPMs(ctx context.Context, runner pm.Runner) map[string]string {
	if ctx.Err() != nil {
		return nil
	}
	rpmExe := "rpm"
	if pm.IsExecRunner(runner) {
		p, err := exec.LookPath("rpm")
		if err != nil {
			return nil
		}
		rpmExe = p
	}
	var stdout, stderr bytes.Buffer
	if err := runner.Run(ctx, rpmExe, []string{"-qa", "--qf", "%{NAME} %{EPOCH}:%{VERSION}-%{RELEASE}\n"}, nil, &stdout, &stderr); err != nil {
		return nil
	}
	return parseInstalledRPMOutput(stdout.String())
}

func (d *DnfManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	return d.updates(ctx, false)
}

func (d *DnfManager) SecurityUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	return d.updates(ctx, true)
}

func (d *DnfManager) updates(ctx context.Context, security bool) ([]pm.PackageUpdate, error) {
	exe, err := d.Path()
	if err != nil {
		return nil, err
	}
	runner := d.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	args := []string{"check-update", "--quiet"}
	if security {
		args = append(args, "--security")
	}
	if d.offline {
		args = append(args, "--cacheonly")
	}
	var stdout, stderr bytes.Buffer
	err = runner.Run(ctx, exe, args, nil, &stdout, &stderr)
	// dnf check-update returns exit code 100 if updates are available, 0 if no updates
	if err != nil {
		if code, ok := pm.ExtractExitCode(err); !ok || code != 100 {
			errMsg := strings.TrimSpace(stderr.String())
			if errMsg != "" {
				return nil, fmt.Errorf("dnf check-update failed: %w (%s)", err, errMsg)
			}
			return nil, fmt.Errorf("dnf check-update failed: %w", err)
		}
	}

	var installedMap map[string]string
	if pm.IsExecRunner(runner) {
		installedMap = d.queryInstalledRPMs(ctx, runner)
	}
	return parseDnfCheckUpdate(stdout.String(), installedMap)
}

var (
	dnfWrappedPkgRegex = regexp.MustCompile(`^[A-Za-z0-9._\-+]+\.[A-Za-z0-9_]+$`)
	dnfLineRegex       = regexp.MustCompile(`^([A-Za-z0-9._\-+]+)\.([A-Za-z0-9_]+)\s+([^\s]+)\s+([^\s]+)`)
)

type dnfLine struct {
	text     string
	indented bool
}

// joinWrappedDnfLines merges two-line DNF output rows where a long name.arch overflows line 1.
func joinWrappedDnfLines(output string) []dnfLine {
	rawLines := strings.Split(output, "\n")
	joined := make([]dnfLine, 0, len(rawLines))
	for i := 0; i < len(rawLines); i++ {
		raw := strings.TrimRight(rawLines[i], "\r\n")
		indented := len(raw) > 0 && (raw[0] == ' ' || raw[0] == '\t')
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if dnfWrappedPkgRegex.MatchString(line) && i+1 < len(rawLines) {
			next := strings.TrimSpace(rawLines[i+1])
			if next != "" && !dnfLineRegex.MatchString(next) && !strings.HasPrefix(next, "Obsoleting") {
				line = line + " " + next
				i++
			}
		}
		joined = append(joined, dnfLine{text: line, indented: indented})
	}
	return joined
}

func parseDnfCheckUpdate(output string, installedMap map[string]string) ([]pm.PackageUpdate, error) {
	var updates []pm.PackageUpdate
	inObsoleting := false
	for _, entry := range joinWrappedDnfLines(output) {
		line := entry.text
		if strings.HasPrefix(line, "Security:") {
			continue
		}
		if strings.HasPrefix(line, "Obsoleting") {
			inObsoleting = true
			continue
		}
		if inObsoleting && entry.indented {
			// Indented rows under Obsoleting Packages list replaced/obsolete installed packages.
			continue
		}
		m := dnfLineRegex.FindStringSubmatch(line)
		if len(m) == 5 {
			id := m[1]
			availVer := m[3]
			repo := m[4]
			if inObsoleting && strings.HasPrefix(repo, "@") {
				continue
			}

			if pm.ValidateDnfID(id) != nil {
				continue
			}

			curVer := "unknown"
			if installedMap != nil {
				if v, ok := installedMap[id]; ok {
					curVer = v
				}
			}

			if curVer == "unknown" || version.IsUpgrade("dnf", curVer, availVer) {
				updates = append(updates, pm.PackageUpdate{
					Name:             id,
					Id:               id,
					Version:          curVer,
					AvailableVersion: availVer,
					Source:           repo,
					ManagerName:      "dnf",
				})
			}
		}
	}

	sort.Slice(updates, func(i, j int) bool {
		return strings.ToLower(updates[i].Name) < strings.ToLower(updates[j].Name)
	})

	return updates, nil
}

func (*DnfManager) SupportsOfflineUpgrade() bool { return true }
