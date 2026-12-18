package winget

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

var (
	_ pm.Lister                = (*WingetManager)(nil)
	_ pm.VerificationInventory = (*WingetManager)(nil)
	_ pm.Installer             = (*WingetManager)(nil)
)

func (w *WingetManager) resolveExe() (string, error) {
	exe, err := wingetPath()
	if err != nil {
		if !pm.IsExecRunner(w.runner) {
			return "winget", nil
		}
		return "", err
	}
	return exe, nil
}

// ListInstalled runs `winget list --accept-source-agreements` and parses installed packages.
func (w *WingetManager) ListInstalled(ctx context.Context) ([]pm.InstalledPackage, error) {
	exe, err := w.resolveExe()
	if err != nil {
		return nil, err
	}

	runner := w.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	args := []string{"list"}
	if w.AcceptAgreements {
		args = append(args, "--accept-source-agreements")
	}
	var stdout, stderr bytes.Buffer
	err = runner.Run(ctx, exe, args, nil, &stdout, &stderr)
	outputStr := stdout.String()
	stderrStr := strings.TrimSpace(stderr.String())

	if strings.Contains(outputStr, "No installed package found matching input criteria.") ||
		strings.Contains(outputStr, "No packages found") {
		return []pm.InstalledPackage{}, nil
	}

	pkgs, parseErr := parseWingetListOutput(outputStr)
	if parseErr != nil {
		return nil, parseErr
	}

	if err != nil && len(pkgs) == 0 {
		errMsg := fmt.Sprintf("winget list failed: %v", err)
		if stderrStr != "" {
			errMsg += fmt.Sprintf(" (stderr: %s)", stderrStr)
		} else if strings.TrimSpace(outputStr) != "" {
			errMsg += fmt.Sprintf(" (stdout: %s)", strings.TrimSpace(outputStr))
		}
		return nil, fmt.Errorf("%s", errMsg)
	}

	return pkgs, nil
}

// InstalledVersions resolves installed versions for specific Winget target IDs using
// exact `--id <id> --exact` queries so long IDs avoid full-list truncation mismatches.
func (w *WingetManager) InstalledVersions(ctx context.Context, targets []pm.PackageUpdate) (map[string]string, error) {
	if len(targets) == 0 {
		pkgs, err := w.ListInstalled(ctx)
		if err != nil {
			return nil, err
		}
		out := make(map[string]string, len(pkgs))
		for _, p := range pkgs {
			out[strings.ToLower(p.ID)] = p.Version
		}
		return out, nil
	}

	exe, err := w.resolveExe()
	if err != nil {
		return nil, err
	}
	runner := w.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	out := make(map[string]string, len(targets))
	seen := make(map[string]bool, len(targets))
	for _, t := range targets {
		key := strings.ToLower(strings.TrimSpace(t.Id))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		if err := w.ValidateID(t.Id); err != nil {
			continue
		}

		args := []string{"list", "--id", t.Id, "--exact"}
		if w.AcceptAgreements {
			args = append(args, "--accept-source-agreements")
		}
		var stdout, stderr bytes.Buffer
		runErr := runner.Run(ctx, exe, args, nil, &stdout, &stderr)
		outputStr := stdout.String()
		stderrStr := strings.TrimSpace(stderr.String())
		if strings.Contains(outputStr, "No installed package found matching input criteria.") ||
			strings.Contains(outputStr, "No packages found") {
			continue
		}
		pkgs, parseErr := parseWingetTargetedListOutput(outputStr)
		if parseErr != nil {
			return nil, parseErr
		}
		if runErr != nil && len(pkgs) == 0 {
			errMsg := fmt.Sprintf("winget list failed for %s: %v", t.Id, runErr)
			if stderrStr != "" {
				errMsg += fmt.Sprintf(" (stderr: %s)", stderrStr)
			} else if strings.TrimSpace(outputStr) != "" {
				errMsg += fmt.Sprintf(" (stdout: %s)", strings.TrimSpace(outputStr))
			}
			return nil, fmt.Errorf("%s", errMsg)
		}
		for _, p := range pkgs {
			exactMatch := strings.EqualFold(p.ID, t.Id)
			prefixMatch := false
			if strings.HasSuffix(p.ID, "\u2026") {
				prefix := strings.ToLower(strings.TrimSuffix(p.ID, "\u2026"))
				prefixMatch = prefix != "" && strings.HasPrefix(key, prefix)
			}
			if exactMatch || prefixMatch {
				out[key] = p.Version
				break
			}
		}
	}
	return out, nil
}

func parseWingetListOutput(output string) ([]pm.InstalledPackage, error) {
	return parseWingetRowsToInstalled(parseWingetTable(output, false))
}

func parseWingetTargetedListOutput(output string) ([]pm.InstalledPackage, error) {
	return parseWingetRowsToInstalled(parseWingetTableWithOptions(output, false, true))
}

func parseWingetRowsToInstalled(rows []wingetTableRow, err error) ([]pm.InstalledPackage, error) {
	if err != nil {
		return nil, err
	}
	pkgs := make([]pm.InstalledPackage, 0, len(rows))
	for _, r := range rows {
		pkgs = append(pkgs, pm.InstalledPackage{
			Name:        r.name,
			ID:          r.id,
			Version:     r.version,
			ManagerName: "winget",
		})
	}

	sort.Slice(pkgs, func(i, j int) bool {
		return strings.ToLower(pkgs[i].ID) < strings.ToLower(pkgs[j].ID)
	})
	return pkgs, nil
}

// InstallPackage installs a specific winget package ID and optional version.
func (w *WingetManager) InstallPackage(ctx context.Context, id, version string) error {
	if err := w.ValidateID(id); err != nil {
		return err
	}
	if err := pm.ValidateOptionalVersion(version); err != nil {
		return err
	}

	exe, err := w.resolveExe()
	if err != nil {
		return err
	}

	args := []string{"install", "--id", id, "--exact"}
	if version != "" {
		args = append(args, "--version", version)
	}
	if w.AcceptAgreements {
		if !shouldOmitSilent(id) {
			args = append(args, "--silent")
		}
		args = append(args, "--accept-source-agreements", "--accept-package-agreements")
	}

	stdout := w.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := w.stderr
	if stderr == nil {
		stderr = io.Discard
	}
	runner := w.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	var stderrBuf bytes.Buffer
	if err := runner.Run(ctx, exe, args, w.stdin, stdout, io.MultiWriter(stderr, &stderrBuf)); err != nil {
		stderrStr := strings.TrimSpace(stderrBuf.String())
		if stderrStr != "" {
			return fmt.Errorf("winget install failed for %s: %w (%s)", id, err, stderrStr)
		}
		return fmt.Errorf("winget install failed for %s: %w", id, err)
	}
	return nil
}
