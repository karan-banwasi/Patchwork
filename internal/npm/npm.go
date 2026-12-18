package npm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/version"
)

var (
	_ pm.Manager              = (*NpmManager)(nil)
	_ pm.Locator              = (*NpmManager)(nil)
	_ pm.Cleaner              = (*NpmManager)(nil)
	_ pm.BulkUpgrader         = (*NpmManager)(nil)
	_ pm.DetailedBulkUpgrader = (*NpmManager)(nil)
	_ pm.IOConfigurable       = (*NpmManager)(nil)
	_ pm.VersionedUpgrader    = (*NpmManager)(nil)
	_ pm.OfflineConfigurable  = (*NpmManager)(nil)
	_ pm.OfflineUpgrader      = (*NpmManager)(nil)
	_ pm.NetworkDependent     = (*NpmManager)(nil)
)

// NpmManager implements the pm.Manager interface for global npm packages.
type NpmManager struct {
	runner  pm.Runner
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
	offline bool
}

func NewNpmManager() *NpmManager {
	return &NpmManager{
		runner: pm.ExecRunner{},
		stdout: io.Discard,
		stderr: io.Discard,
	}
}

func (n *NpmManager) SetOffline(offline bool) {
	n.offline = offline
}

func (n *NpmManager) RequiresNetwork() bool {
	return true
}

func (n *NpmManager) Name() string {
	return "npm"
}

func (n *NpmManager) Aliases() []string {
	return nil
}

func (n *NpmManager) SetIO(stdin io.Reader, stdout, stderr io.Writer) {
	n.stdin = stdin
	if stdout != nil {
		n.stdout = stdout
	} else {
		n.stdout = io.Discard
	}
	if stderr != nil {
		n.stderr = stderr
	} else {
		n.stderr = io.Discard
	}
}

func (n *NpmManager) ValidateID(id string) error {
	return pm.ValidateNpmID(id)
}

func (n *NpmManager) Path() (string, error) {
	return npmPath()
}

func (n *NpmManager) Version(ctx context.Context) (string, error) {
	return pm.RunVersion(ctx, n.runner, n.Path, "npm", "--version")
}

func (n *NpmManager) Cleanup(ctx context.Context, out io.Writer, errOut io.Writer) error {
	exe, err := npmPath()
	if err != nil {
		//nolint:nilerr // Cleanup intentionally skips uninstalled package managers
		return nil
	}
	fmt.Fprintln(out, "--- Cleaning up npm cache ---")
	runner := n.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	return runner.Run(ctx, exe, []string{"cache", "clean", "--force"}, nil, out, errOut)
}

func (n *NpmManager) IsAvailable(ctx context.Context) bool {
	_, err := npmPath()
	return err == nil
}

func npmPath() (string, error) {
	if p, err := pm.LookPath([]string{"npm"}, []string{"npm.cmd", "npm.exe", "npm"}); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("npm executable not found")
}

type npmOutdatedEntry struct {
	Current string `json:"current"`
	Wanted  string `json:"wanted"`
	Latest  string `json:"latest"`
}

func (n *NpmManager) GetAvailableUpdates(ctx context.Context) ([]pm.PackageUpdate, error) {
	if n.offline {
		return []pm.PackageUpdate{}, nil
	}
	exe, err := n.resolveExe()
	if err != nil {
		return nil, err
	}

	runner := n.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	var stdout, stderr bytes.Buffer
	// npm outdated exits with code 1 when outdated packages exist
	runErr := runner.Run(ctx, exe, []string{"outdated", "-g", "--json"}, nil, &stdout, &stderr)
	outputStr := strings.TrimSpace(stdout.String())
	if runErr != nil && outputStr == "" {
		stderrStr := strings.TrimSpace(stderr.String())
		if stderrStr != "" {
			return nil, fmt.Errorf("npm outdated failed: %w (%s)", runErr, stderrStr)
		}
		return nil, fmt.Errorf("npm outdated failed: %w", runErr)
	}
	if outputStr == "" || outputStr == "{}" {
		return []pm.PackageUpdate{}, nil
	}

	return parseNpmOutdatedJSON(outputStr)
}

func parseNpmOutdatedJSON(output string) ([]pm.PackageUpdate, error) {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" || trimmed == "{}" {
		return []pm.PackageUpdate{}, nil
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &raw); err != nil {
		return nil, fmt.Errorf("failed to parse npm outdated JSON: %w", err)
	}
	if errMsg, isErr := raw["error"]; isErr {
		return nil, fmt.Errorf("npm outdated returned error: %s", strings.TrimSpace(string(errMsg)))
	}

	var updates []pm.PackageUpdate
	for pkgName, msg := range raw {
		if pm.ValidateNpmID(pkgName) != nil {
			continue
		}
		var entry npmOutdatedEntry
		if err := json.Unmarshal(msg, &entry); err != nil {
			continue
		}
		avail := entry.Latest
		if avail == "" {
			avail = entry.Wanted
		}
		if isNpmNonRegistryVersion(entry.Current) || isNpmNonRegistryVersion(avail) {
			continue
		}
		if entry.Current != "" && avail != "" && version.IsUpgrade("npm", entry.Current, avail) {
			updates = append(updates, pm.PackageUpdate{
				Name:             pkgName,
				Id:               pkgName,
				Version:          entry.Current,
				AvailableVersion: avail,
				Source:           "npm",
				ManagerName:      "npm",
			})
		}
	}

	sort.Slice(updates, func(i, j int) bool {
		return strings.ToLower(updates[i].Name) < strings.ToLower(updates[j].Name)
	})
	return updates, nil
}

func isNpmNonRegistryVersion(v string) bool {
	lower := strings.ToLower(strings.TrimSpace(v))
	if lower == "" {
		return false
	}
	switch lower {
	case "linked", "missing", "git", "exotic":
		return true
	}
	return strings.HasPrefix(lower, "file:") || strings.HasPrefix(lower, "git+")
}

func (n *NpmManager) UpgradePackage(ctx context.Context, id string) error {
	return n.UpgradePackages(ctx, []string{id})
}

// UpgradePackages upgrades one or more global npm packages in a single invocation.
func (n *NpmManager) UpgradePackages(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if err := n.ValidateID(id); err != nil {
			return err
		}
	}
	exe, err := n.resolveExe()
	if err != nil {
		return err
	}
	runner := n.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	stdout := n.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := n.stderr
	if stderr == nil {
		stderr = io.Discard
	}
	args := []string{"install", "-g"}
	if n.offline {
		args = append(args, "--offline")
	}
	args = append(args, "--")
	for _, id := range ids {
		args = append(args, id+"@latest")
	}
	if err := runner.Run(ctx, exe, args, n.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("npm upgrade failed for %s: %w", strings.Join(ids, ", "), err)
	}
	return nil
}

// UpgradePackagesDetailed upgrades multiple global npm packages and reports per-package outcomes.
func (n *NpmManager) UpgradePackagesDetailed(ctx context.Context, ids []string) ([]pm.BulkPackageResult, error) {
	return pm.RunDetailedBulk(ctx, ids, n.ValidateID, n.UpgradePackages, n.UpgradePackage)
}

func (*NpmManager) SupportsOfflineUpgrade() bool { return true }
