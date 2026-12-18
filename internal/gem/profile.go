package gem

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

var (
	_ pm.Lister    = (*GemManager)(nil)
	_ pm.Installer = (*GemManager)(nil)
)

var gemListRegex = regexp.MustCompile(`^([a-zA-Z0-9._\-]+)\s+\(([^)]+)\)`)

// ListInstalled runs `gem list --local` and parses locally installed RubyGems.
func (g *GemManager) ListInstalled(ctx context.Context) ([]pm.InstalledPackage, error) {
	exe, err := g.Path()
	if err != nil {
		return nil, err
	}
	runner := g.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	var stdout, stderr bytes.Buffer
	if err := runner.Run(ctx, exe, []string{"list", "--local"}, nil, &stdout, &stderr); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg != "" {
			return nil, fmt.Errorf("gem list failed: %w (%s)", err, errMsg)
		}
		return nil, fmt.Errorf("gem list failed: %w", err)
	}

	return parseGemList(stdout.String()), nil
}

func parseGemVersionEntries(rawVersions string) (firstNonDefault string, defaultOnly bool) {
	sawAny := false
	sawDefault := false
	for _, rawEntry := range strings.Split(rawVersions, ",") {
		entry := strings.TrimSpace(rawEntry)
		if entry == "" {
			continue
		}
		sawAny = true
		if strings.HasPrefix(strings.ToLower(entry), "default:") {
			sawDefault = true
			continue
		}
		if firstNonDefault == "" {
			if fields := strings.Fields(entry); len(fields) > 0 {
				firstNonDefault = fields[0]
			}
		}
	}
	if !sawAny {
		return "", false
	}
	return firstNonDefault, sawDefault && firstNonDefault == ""
}

func parseLocalGemEntries(output string, fn func(id, firstNonDefault string, defaultOnly bool)) {
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "***") {
			continue
		}
		m := gemListRegex.FindStringSubmatch(line)
		if len(m) != 3 {
			continue
		}
		id := m[1]
		if pm.ValidateGemID(id) != nil {
			continue
		}
		firstNonDefault, defaultOnly := parseGemVersionEntries(m[2])
		fn(id, firstNonDefault, defaultOnly)
	}
}

func parseDefaultOnlyGems(output string) map[string]bool {
	defaultOnlyMap := make(map[string]bool)
	parseLocalGemEntries(output, func(id, _ string, defaultOnly bool) {
		if defaultOnly {
			defaultOnlyMap[id] = true
		}
	})
	return defaultOnlyMap
}

func parseGemList(output string) []pm.InstalledPackage {
	var pkgs []pm.InstalledPackage
	parseLocalGemEntries(output, func(id, verPart string, defaultOnly bool) {
		if defaultOnly || verPart == "" {
			return
		}
		pkgs = append(pkgs, pm.InstalledPackage{
			Name:        id,
			ID:          id,
			Version:     verPart,
			ManagerName: "gem",
		})
	})

	sort.Slice(pkgs, func(i, j int) bool {
		return strings.ToLower(pkgs[i].ID) < strings.ToLower(pkgs[j].ID)
	})
	return pkgs
}

// InstallPackage installs a Ruby gem via `gem install <id>` (with optional `-v <version>`).
func (g *GemManager) InstallPackage(ctx context.Context, id, version string) error {
	if err := g.ValidateID(id); err != nil {
		return err
	}
	if err := pm.ValidateOptionalVersion(version); err != nil {
		return err
	}

	exe, err := g.Path()
	if err != nil {
		return err
	}
	runner := g.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	stdout := g.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := g.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	args := []string{"install", id}
	if version != "" {
		args = append(args, "-v", version)
	}
	if err := runner.Run(ctx, exe, args, g.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("gem install failed for %s: %w", id, err)
	}
	return nil
}

func (m *GemManager) UpgradeTo(ctx context.Context, id, v string) error {
	if err := pm.ValidateVersion(v); err != nil {
		return err
	}
	return m.InstallPackage(ctx, id, v)
}
