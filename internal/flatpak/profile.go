package flatpak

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
	_ pm.Lister                = (*FlatpakManager)(nil)
	_ pm.VerificationInventory = (*FlatpakManager)(nil)
	_ pm.Installer             = (*FlatpakManager)(nil)
)

// ListInstalled runs `flatpak list --app --columns=application,name,version` and parses installed Flatpak apps.
func (f *FlatpakManager) ListInstalled(ctx context.Context) ([]pm.InstalledPackage, error) {
	exe, err := f.Path()
	if err != nil {
		return nil, err
	}
	runner := f.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	var stdout, stderr bytes.Buffer
	if err := runner.Run(ctx, exe, []string{"list", "--app", "--columns=application,name,version"}, nil, &stdout, &stderr); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg != "" {
			return nil, fmt.Errorf("flatpak list failed: %w (%s)", err, errMsg)
		}
		return nil, fmt.Errorf("flatpak list failed: %w", err)
	}

	return parseFlatpakInstalled(stdout.String()), nil
}

// InstalledVersions queries installed Flatpak applications and runtimes for verification.
func (f *FlatpakManager) InstalledVersions(ctx context.Context, _ []pm.PackageUpdate) (map[string]string, error) {
	exe, err := f.Path()
	if err != nil {
		return nil, err
	}
	runner := f.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	var stdout, stderr bytes.Buffer
	if err := runner.Run(ctx, exe, []string{"list", "--columns=application,version"}, nil, &stdout, &stderr); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg != "" {
			return nil, fmt.Errorf("flatpak list failed: %w (%s)", err, errMsg)
		}
		return nil, fmt.Errorf("flatpak list failed: %w", err)
	}

	installed := make(map[string]string)
	for _, rawLine := range strings.Split(stdout.String(), "\n") {
		line := strings.TrimRight(rawLine, "\r\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		var id, ver string
		if strings.Contains(line, "\t") {
			parts := strings.Split(line, "\t")
			if len(parts) >= 2 {
				id = strings.TrimSpace(parts[0])
				ver = strings.TrimSpace(parts[1])
			}
		} else {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				id = fields[0]
				ver = fields[1]
			}
		}
		if id != "" && pm.ValidateFlatpakID(id) == nil {
			installed[id] = ver
		}
	}
	return installed, nil
}

func parseFlatpakInstalled(output string) []pm.InstalledPackage {
	var pkgs []pm.InstalledPackage
	for _, rawLine := range strings.Split(output, "\n") {
		appID, name, ver, ok := parseFlatpakColumnsRow(rawLine)
		if !ok || pm.ValidateFlatpakID(appID) != nil {
			continue
		}
		pkgs = append(pkgs, pm.InstalledPackage{
			Name:        name,
			ID:          appID,
			Version:     ver,
			ManagerName: "flatpak",
		})
	}

	sort.Slice(pkgs, func(i, j int) bool {
		return strings.ToLower(pkgs[i].ID) < strings.ToLower(pkgs[j].ID)
	})
	return pkgs
}

func isFlatpakCommitHash(v string) bool {
	if len(v) != 64 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}

// InstallPackage installs a Flatpak application via `flatpak install -y <id>`.
// When version is a 64-character OSTree commit hash, it switches to that commit via
// `flatpak update -y --commit=<version> <id>`. Otherwise, a non-empty semver emits an
// explicit warning and installs the latest available build.
func (f *FlatpakManager) InstallPackage(ctx context.Context, id, version string) error {
	if err := f.ValidateID(id); err != nil {
		return err
	}
	if err := pm.ValidateOptionalVersion(version); err != nil {
		return err
	}

	exe, err := f.Path()
	if err != nil {
		return err
	}
	runner := f.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}
	stdout := f.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := f.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	if version != "" && !isFlatpakCommitHash(version) {
		fmt.Fprintf(stderr, "Warning: [flatpak] versioned install (%s) is not supported; installing latest version of %s\n", version, id)
	}

	if err := runner.Run(ctx, exe, []string{"install", "-y", id}, f.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("flatpak install failed for %s: %w", id, err)
	}

	if isFlatpakCommitHash(version) {
		if err := runner.Run(ctx, exe, []string{"update", "-y", "--commit=" + version, id}, f.stdin, stdout, stderr); err != nil {
			return fmt.Errorf("flatpak checkout commit %s failed for %s: %w", version, id, err)
		}
	}
	return nil
}
