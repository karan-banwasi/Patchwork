package dnf

import (
	"context"
	"fmt"
	"io"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

var _ pm.Rollbackable = (*DnfManager)(nil)

// RollbackPackage downgrades a DNF package to targetVersion via `dnf downgrade -y <id>-<version>`.
func (d *DnfManager) RollbackPackage(ctx context.Context, id, targetVersion string) error {
	if err := d.ValidateID(id); err != nil {
		return err
	}
	if err := pm.ValidateVersion(targetVersion); err != nil {
		return err
	}

	runner := d.runner
	exe, err := d.Path()
	if err != nil {
		if !pm.IsExecRunner(runner) {
			exe = "dnf"
		} else {
			return err
		}
	}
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

	args := []string{"downgrade", "-y"}
	if d.offline {
		args = append(args, "--cacheonly")
	}
	args = append(args, id+"-"+targetVersion)
	runExe, runArgs := pm.WrapSudo(exe, args)
	if err := runner.Run(ctx, runExe, runArgs, d.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("dnf rollback failed for %s-%s: %w", id, targetVersion, err)
	}
	return nil
}
