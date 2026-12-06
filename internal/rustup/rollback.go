package rustup

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

var _ pm.Rollbackable = (*RustupManager)(nil)

func hasToolchainTriple(s string) bool {
	return strings.Contains(s, "-unknown-") ||
		strings.Contains(s, "-pc-") ||
		strings.Contains(s, "-apple-") ||
		strings.Contains(s, "-linux-")
}

func extractToolchainTriple(id string) string {
	for _, prefix := range []string{"stable-", "beta-", "nightly-"} {
		if strings.HasPrefix(id, prefix) {
			rest := strings.TrimPrefix(id, prefix)
			// Handle dated nightly toolchains such as nightly-2024-05-01-x86_64-unknown-linux-gnu.
			if prefix == "nightly-" && len(rest) > 11 && rest[4] == '-' && rest[7] == '-' && rest[10] == '-' {
				rest = rest[11:]
			}
			if rest != "" && hasToolchainTriple("-"+rest) {
				return rest
			}
		}
	}
	if idx := strings.IndexByte(id, '-'); idx > 0 {
		rest := id[idx+1:]
		if hasToolchainTriple("-" + rest) {
			return rest
		}
	}
	return ""
}

// resolveToolchainVersionSpec combines targetVersion with any host target triple present in id.
func resolveToolchainVersionSpec(id, targetVersion string) (string, error) {
	if err := pm.ValidateRustupID(id); err != nil {
		return "", err
	}
	if err := pm.ValidateVersion(targetVersion); err != nil {
		return "", err
	}

	spec := targetVersion
	if !hasToolchainTriple(spec) {
		if triple := extractToolchainTriple(id); triple != "" {
			spec = targetVersion + "-" + triple
		}
	}
	if err := pm.ValidateRustupID(spec); err != nil {
		return "", err
	}
	return spec, nil
}

// RollbackPackage installs targetVersion as a rustup toolchain (preserving any host triple from id)
// and sets it as the active default toolchain.
func (r *RustupManager) RollbackPackage(ctx context.Context, id, targetVersion string) error {
	spec, err := resolveToolchainVersionSpec(id, targetVersion)
	if err != nil {
		return err
	}

	runner := r.runner
	exe, err := r.Path()
	if err != nil {
		if !pm.IsExecRunner(runner) {
			exe = "rustup"
		} else {
			return err
		}
	}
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

	if err := runner.Run(ctx, exe, []string{"toolchain", "install", spec}, r.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("rustup rollback failed installing %s: %w", spec, err)
	}
	if err := runner.Run(ctx, exe, []string{"default", spec}, r.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("rustup rollback failed setting default %s: %w", spec, err)
	}
	return nil
}
