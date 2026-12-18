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
)

var (
	_ pm.Lister                = (*RustupManager)(nil)
	_ pm.VerificationInventory = (*RustupManager)(nil)
	_ pm.Installer             = (*RustupManager)(nil)
)

var (
	rustupUpToDateRegex          = regexp.MustCompile(`(?i)^([^\s]+)\s+-\s+Up to date\s*:\s*([^\s(]+)(?:\s+\(([^)]+)\))?`)
	rustupCompactDateSuffixRegex = regexp.MustCompile(`\.\d{8}$`)
)

// ListInstalled runs `rustup toolchain list` and parses installed Rust toolchains.
func (r *RustupManager) ListInstalled(ctx context.Context) ([]pm.InstalledPackage, error) {
	exe, err := r.Path()
	if err != nil {
		return nil, err
	}
	runner := r.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	var stdout, stderr bytes.Buffer
	if err := runner.Run(ctx, exe, []string{"toolchain", "list"}, nil, &stdout, &stderr); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg != "" {
			return nil, fmt.Errorf("rustup toolchain list failed: %w (%s)", err, errMsg)
		}
		return nil, fmt.Errorf("rustup toolchain list failed: %w", err)
	}

	return parseRustupToolchainList(stdout.String()), nil
}

// InstalledVersions resolves installed Rustup toolchain versions for verification.
// When online, it parses `rustup check` so toolchain version numbers (and compact
// nightly dates when targeted) are compared; offline it falls back to `ListInstalled`.
func (r *RustupManager) InstalledVersions(ctx context.Context, targets []pm.PackageUpdate) (map[string]string, error) {
	if r.offline {
		pkgs, err := r.ListInstalled(ctx)
		if err != nil {
			return nil, err
		}
		out := make(map[string]string, len(pkgs))
		for _, p := range pkgs {
			out[p.ID] = p.Version
		}
		return out, nil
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
		if code, ok := pm.ExtractExitCode(err); !ok || code != 100 {
			errMsg := strings.TrimSpace(stderr.String())
			if errMsg != "" {
				return nil, fmt.Errorf("rustup check failed: %w (%s)", err, errMsg)
			}
			return nil, fmt.Errorf("rustup check failed: %w", err)
		}
	}

	type parsedEntry struct {
		ver  string
		meta string
	}
	byID := make(map[string]parsedEntry)
	for _, rawLine := range strings.Split(stdout.String(), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if m := rustupUpToDateRegex.FindStringSubmatch(line); len(m) == 4 {
			if pm.ValidateRustupID(m[1]) == nil {
				byID[strings.ToLower(m[1])] = parsedEntry{ver: m[2], meta: m[3]}
			}
			continue
		}
		if m := rustupLineRegex.FindStringSubmatch(line); len(m) == 6 {
			if pm.ValidateRustupID(m[1]) == nil {
				byID[strings.ToLower(m[1])] = parsedEntry{ver: m[2], meta: m[3]}
			}
		}
	}

	out := make(map[string]string, len(byID)+len(targets))
	for id, entry := range byID {
		out[id] = entry.ver
	}
	for _, t := range targets {
		entry, ok := byID[strings.ToLower(t.Id)]
		if !ok {
			continue
		}
		ver := entry.ver
		if rustupCompactDateSuffixRegex.MatchString(t.AvailableVersion) {
			if date, ok := extractCompactDate(entry.meta); ok && !strings.HasSuffix(ver, "."+date) {
				ver += "." + date
			}
		}
		out[strings.ToLower(t.Id)] = ver
	}
	return out, nil
}

func parseRustupToolchainList(output string) []pm.InstalledPackage {
	var pkgs []pm.InstalledPackage
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "no installed toolchains") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		id := fields[0]
		if pm.ValidateRustupID(id) == nil {
			pkgs = append(pkgs, pm.InstalledPackage{
				Name:        id,
				ID:          id,
				ManagerName: "rustup",
			})
		}
	}

	sort.Slice(pkgs, func(i, j int) bool {
		return strings.ToLower(pkgs[i].ID) < strings.ToLower(pkgs[j].ID)
	})
	return pkgs
}

// InstallPackage installs a Rustup toolchain via `rustup toolchain install <spec>`.
// When version is non-empty, it resolves the versioned toolchain (preserving any host triple in id).
func (r *RustupManager) InstallPackage(ctx context.Context, id, version string) error {
	if err := r.ValidateID(id); err != nil {
		return err
	}
	if err := pm.ValidateOptionalVersion(version); err != nil {
		return err
	}

	target := id
	if version != "" {
		spec, err := resolveToolchainVersionSpec(id, version)
		if err != nil {
			return err
		}
		target = spec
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

	if err := runner.Run(ctx, exe, []string{"toolchain", "install", target}, r.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("rustup toolchain install failed for %s: %w", target, err)
	}
	return nil
}
