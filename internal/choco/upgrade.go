package choco

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

var (
	_ pm.DetailedBulkUpgrader = (*ChocoManager)(nil)
	_ pm.BulkUpgrader         = (*ChocoManager)(nil)
	_ pm.VersionedUpgrader    = (*ChocoManager)(nil)

	chocoSuccessRegex     = regexp.MustCompile(`(?i)(?:the\s+upgrade\s+of\s+([^\s]+)\s+was\s+successful|([^\s]+)\s+v[^\s]+\s+was\s+installed\s+successfully|([^\s]+)\s+v[^\s]+\s+is\s+the\s+latest\s+version\s+available)`)
	chocoFailBodyRegex    = regexp.MustCompile(`(?i)the\s+upgrade\s+of\s+([^\s]+)\s+was\s+NOT\s+successful`)
	chocoFailureLineRegex = regexp.MustCompile(`^\s*-\s+([^\s]+)(?:\s+\(exited\s+(-?\d+)\))?\s*-\s*(.*)$`)
)

func isChocoRebootExitCode(err error) bool {
	code, ok := pm.ExtractExitCode(err)
	return ok && (code == 3010 || code == 1641)
}

// ParseChocoUpgradeOutput parses Chocolatey stdout to determine per-package upgrade results.
func ParseChocoUpgradeOutput(output string, ids []string) ([]pm.BulkPackageResult, bool) {
	return parseChocoUpgradeOutputWithErr(output, ids, nil)
}

func parseChocoUpgradeOutputWithErr(output string, ids []string, runErr error) ([]pm.BulkPackageResult, bool) {
	if len(ids) == 0 {
		return nil, false
	}

	cleanOutput := pm.StripANSI(output)
	succeededMap := make(map[string]bool)
	failedMap := make(map[string]error)

	lines := strings.Split(cleanOutput, "\n")
	inFailuresSection := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		if strings.EqualFold(trimmed, "Failures") {
			inFailuresSection = true
			continue
		}

		if inFailuresSection {
			if strings.HasPrefix(trimmed, "-") {
				if m := chocoFailureLineRegex.FindStringSubmatch(trimmed); len(m) >= 4 {
					pkgID := m[1]
					errMsg := strings.TrimSpace(m[3])
					if m[2] != "" {
						failedMap[strings.ToLower(pkgID)] = fmt.Errorf("exited %s: %s", m[2], errMsg)
					} else {
						failedMap[strings.ToLower(pkgID)] = fmt.Errorf("%s", errMsg)
					}
					continue
				}
			} else if strings.HasPrefix(trimmed, "Chocolatey upgraded") || strings.HasPrefix(trimmed, "Chocolatey v") {
				inFailuresSection = false
			}
		}

		if m := chocoFailBodyRegex.FindStringSubmatch(trimmed); len(m) >= 2 {
			pkgID := strings.ToLower(m[1])
			if _, exists := failedMap[pkgID]; !exists {
				failedMap[pkgID] = fmt.Errorf("upgrade was not successful")
			}
			continue
		}

		if m := chocoSuccessRegex.FindStringSubmatch(trimmed); len(m) >= 2 {
			pkgID := m[1]
			if pkgID == "" {
				pkgID = m[2]
			}
			if pkgID == "" {
				pkgID = m[3]
			}
			if pkgID != "" {
				succeededMap[strings.ToLower(pkgID)] = true
			}
		}
	}

	if len(succeededMap) == 0 && len(failedMap) == 0 {
		return nil, false
	}

	results := make([]pm.BulkPackageResult, len(ids))
	for i, id := range ids {
		key := strings.ToLower(id)
		if err, failed := failedMap[key]; failed {
			results[i] = pm.BulkPackageResult{
				ID:        id,
				Succeeded: false,
				Error:     err,
			}
		} else if succeededMap[key] {
			results[i] = pm.BulkPackageResult{
				ID:        id,
				Succeeded: true,
			}
		} else if runErr == nil && len(failedMap) == 0 && len(succeededMap) > 0 {
			// If choco exited cleanly and all reported items succeeded
			results[i] = pm.BulkPackageResult{
				ID:        id,
				Succeeded: true,
			}
		} else {
			err := fmt.Errorf("upgrade status inconclusive")
			if runErr != nil {
				err = fmt.Errorf("upgrade did not complete: %w", runErr)
			}
			results[i] = pm.BulkPackageResult{
				ID:        id,
				Succeeded: false,
				Error:     err,
			}
		}
	}

	return results, true
}

// UpgradePackage upgrades a specific package by its ID using choco upgrade -y.
func (c *ChocoManager) UpgradePackage(ctx context.Context, id string) error {
	return c.UpgradePackages(ctx, []string{id})
}

// UpgradePackagesDetailed upgrades one or more Chocolatey packages and returns individual outcomes.
func (c *ChocoManager) UpgradePackagesDetailed(ctx context.Context, ids []string) ([]pm.BulkPackageResult, error) {
	return c.upgrade(ctx, ids, "")
}

func (c *ChocoManager) UpgradeTo(ctx context.Context, id, v string) error {
	if err := pm.ValidateVersion(v); err != nil {
		return err
	}
	res, err := c.upgrade(ctx, []string{id}, v)
	if err != nil {
		return err
	}
	if len(res) != 1 || !res[0].Succeeded {
		if len(res) == 1 && res[0].Error != nil {
			return fmt.Errorf("choco could not upgrade %s to %s: %w", id, v, res[0].Error)
		}
		return fmt.Errorf("choco could not upgrade %s to %s", id, v)
	}
	return nil
}

func (c *ChocoManager) upgrade(ctx context.Context, ids []string, v string) ([]pm.BulkPackageResult, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	for _, id := range ids {
		if err := c.ValidateID(id); err != nil {
			return nil, err
		}
	}

	stdout := c.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := c.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	args := make([]string, 0, len(ids)+3)
	args = append(args, "upgrade")
	args = append(args, ids...)
	args = append(args, "-y", "--no-progress")
	if v != "" {
		args = append(args, "--version", v)
	}

	runner := c.runner
	isProd := pm.IsExecRunner(runner)

	var exe string
	if isProd && !isElevated() {
		var err error
		exe, err = trustedChocoPath()
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(stdout, "Chocolatey requires Administrator privileges to upgrade %s. Requesting UAC elevation...\n", strings.Join(ids, ", "))
		elevErr := runElevated(ctx, exe, args...)
		if elevErr != nil {
			return nil, elevErr
		}
		results := make([]pm.BulkPackageResult, len(ids))
		for i, id := range ids {
			results[i] = pm.BulkPackageResult{ID: id, Succeeded: true}
		}
		return results, nil
	}

	if runner == nil {
		runner = pm.ExecRunner{}
	}
	var err error
	exe, err = chocoPath()
	if err != nil {
		if !isProd {
			exe = "choco"
		} else {
			return nil, err
		}
	}

	var stdoutBuf, stderrBuf bytes.Buffer
	runErr := runner.Run(ctx, exe, args, c.stdin, io.MultiWriter(stdout, &stdoutBuf), io.MultiWriter(stderr, &stderrBuf))
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if runErr != nil && isChocoRebootExitCode(runErr) {
		runErr = nil
	}

	if results, ok := parseChocoUpgradeOutputWithErr(stdoutBuf.String(), ids, runErr); ok {
		return results, nil
	}

	if runErr != nil {
		stderrStr := strings.TrimSpace(stderrBuf.String())
		if stderrStr != "" {
			return nil, fmt.Errorf("choco upgrade failed: %w (%s)", runErr, stderrStr)
		}
		return nil, fmt.Errorf("choco upgrade failed: %w", runErr)
	}

	results := make([]pm.BulkPackageResult, len(ids))
	for i, id := range ids {
		results[i] = pm.BulkPackageResult{ID: id, Succeeded: true}
	}
	return results, nil
}

// UpgradePackages upgrades one or more Chocolatey packages in a single invocation
// so that non-elevated runs trigger at most one UAC prompt.
func (c *ChocoManager) UpgradePackages(ctx context.Context, ids []string) error {
	results, err := c.UpgradePackagesDetailed(ctx, ids)
	if err != nil {
		return err
	}
	var failed []string
	for _, r := range results {
		if !r.Succeeded {
			if r.Error != nil {
				failed = append(failed, fmt.Sprintf("%s: %v", r.ID, r.Error))
			} else {
				failed = append(failed, r.ID)
			}
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("chocolatey upgrade failed for: %s", strings.Join(failed, ", "))
	}
	return nil
}

// formatElevatedArgs quotes arguments using Windows CommandLineToArgvW rules.
func formatElevatedArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = pm.EscapeWindowsArg(a)
	}
	return strings.Join(quoted, " ")
}

// IsProductionRunner reports whether the runner is a production runner (nil or ExecRunner).
func IsProductionRunner(r pm.Runner) bool {
	return pm.IsExecRunner(r)
}

func isProductionRunner(r pm.Runner) bool {
	return pm.IsExecRunner(r)
}
