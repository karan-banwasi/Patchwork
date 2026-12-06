package rustup

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/version"
)

var (
	_ pm.Manager              = (*RustupManager)(nil)
	_ pm.Locator              = (*RustupManager)(nil)
	_ pm.BulkUpgrader         = (*RustupManager)(nil)
	_ pm.DetailedBulkUpgrader = (*RustupManager)(nil)
	_ pm.IOConfigurable       = (*RustupManager)(nil)
	_ pm.OfflineConfigurable  = (*RustupManager)(nil)
	_ pm.NetworkDependent     = (*RustupManager)(nil)
)

// RustupManager implements the pm.Manager interface for Rust toolchains managed by rustup.
type RustupManager struct {
	runner  pm.Runner
	exePath string
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
	offline bool
}

func NewRustupManager() *RustupManager {
	return &RustupManager{
		runner: pm.ExecRunner{},
		stdout: io.Discard,
		stderr: io.Discard,
	}
}

func (r *RustupManager) Name() string {
	return "rustup"
}

func (r *RustupManager) Aliases() []string {
	return []string{"rust-toolchain"}
}

func (r *RustupManager) SetOffline(offline bool) {
	r.offline = offline
}

func (r *RustupManager) RequiresNetwork() bool {
	return true
}

func (r *RustupManager) SetIO(stdin io.Reader, stdout, stderr io.Writer) {
	r.stdin = stdin
	if stdout != nil {
		r.stdout = stdout
	} else {
		r.stdout = io.Discard
	}
	if stderr != nil {
		r.stderr = stderr
	} else {
		r.stderr = io.Discard
	}
}

func (r *RustupManager) ValidateID(id string) error {
	return pm.ValidateRustupID(id)
}

func (r *RustupManager) Path() (string, error) {
	if r.exePath != "" {
		return r.exePath, nil
	}
	if path, err := pm.LookPath([]string{"rustup"}, []string{"rustup.exe", "rustup"}); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("rustup executable not found")
}

func (r *RustupManager) Version(ctx context.Context) (string, error) {
	out, err := pm.RunVersion(ctx, r.runner, r.Path, "rustup", "--version")
	return pm.FirstLine(out), err
}

func (r *RustupManager) IsAvailable(ctx context.Context) bool {
	_, err := r.Path()
	return err == nil
}

func (r *RustupManager) UpgradePackage(ctx context.Context, id string) error {
	return r.UpgradePackages(ctx, []string{id})
}

func (r *RustupManager) UpgradePackages(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if err := r.ValidateID(id); err != nil {
			return err
		}
	}
	exe, err := r.Path()
	if err != nil {
		return err
	}
	runner := r.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	stdout := r.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := r.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	var selfUpdate bool
	var toolchains []string
	for _, id := range ids {
		if id == "rustup" {
			selfUpdate = true
		} else {
			toolchains = append(toolchains, id)
		}
	}

	if selfUpdate {
		if err := runner.Run(ctx, exe, []string{"self", "update"}, r.stdin, stdout, stderr); err != nil {
			return fmt.Errorf("rustup self update failed: %w", err)
		}
	}
	if len(toolchains) > 0 {
		args := append([]string{"update"}, toolchains...)
		if err := runner.Run(ctx, exe, args, r.stdin, stdout, stderr); err != nil {
			return fmt.Errorf("rustup update failed for %s: %w", strings.Join(toolchains, ", "), err)
		}
	}
	return nil
}

// UpgradePackagesDetailed upgrades multiple rustup toolchains and reports per-package outcomes.
func (r *RustupManager) UpgradePackagesDetailed(ctx context.Context, ids []string) ([]pm.BulkPackageResult, error) {
	return pm.RunDetailedBulk(ctx, ids, r.ValidateID, r.UpgradePackages, r.UpgradePackage)
}

func (r *RustupManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	if r.offline {
		return []pm.PackageUpdate{}, nil
	}
	exe, err := r.Path()
	if err != nil {
		return nil, err
	}
	runner := r.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	var stdout, stderr bytes.Buffer
	if err := runner.Run(ctx, exe, []string{"check"}, nil, &stdout, &stderr); err != nil {
		// rustup 1.29+ exits with status 100 when updates are available.
		if code, ok := pm.ExtractExitCode(err); !ok || code != 100 {
			errMsg := strings.TrimSpace(stderr.String())
			if errMsg != "" {
				return nil, fmt.Errorf("rustup check failed: %w (%s)", err, errMsg)
			}
			return nil, fmt.Errorf("rustup check failed: %w", err)
		}
	}

	return parseRustupCheck(stdout.String())
}

var (
	rustupLineRegex = regexp.MustCompile(`(?i)^([^\s]+)\s+-\s+Update available\s*:\s*([^\s(]+)(?:\s+\(([^)]+)\))?\s+->\s+([^\s(]+)(?:\s+\(([^)]+)\))?`)
	rustupDateRegex = regexp.MustCompile(`\b(\d{4})-(\d{2})-(\d{2})\b`)
)

func extractCompactDate(meta string) (string, bool) {
	m := rustupDateRegex.FindStringSubmatch(meta)
	if len(m) != 4 {
		return "", false
	}
	return m[1] + m[2] + m[3], true
}

func parseRustupCheck(output string) ([]pm.PackageUpdate, error) {
	var updates []pm.PackageUpdate
	lines := strings.Split(output, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.Contains(strings.ToLower(line), "up to date") {
			continue
		}

		m := rustupLineRegex.FindStringSubmatch(line)
		if len(m) == 6 {
			id := m[1]
			curVer := m[2]
			curMeta := m[3]
			availVer := m[4]
			availMeta := m[5]

			if pm.ValidateRustupID(id) != nil {
				continue
			}

			if strings.EqualFold(curVer, availVer) {
				curDate, okCur := extractCompactDate(curMeta)
				availDate, okAvail := extractCompactDate(availMeta)
				if okCur && okAvail && curDate != availDate {
					curVer = curVer + "." + curDate
					availVer = availVer + "." + availDate
				}
			}

			if version.IsUpgrade("rustup", curVer, availVer) {
				updates = append(updates, pm.PackageUpdate{
					Name:             id,
					Id:               id,
					Version:          curVer,
					AvailableVersion: availVer,
					Source:           "rustup",
					ManagerName:      "rustup",
				})
			}
		}
	}

	sort.Slice(updates, func(i, j int) bool {
		return strings.ToLower(updates[i].Name) < strings.ToLower(updates[j].Name)
	})

	return updates, nil
}
