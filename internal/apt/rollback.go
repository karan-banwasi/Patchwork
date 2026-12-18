package apt

import (
	"context"
	"fmt"
	"io"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

var _ pm.Rollbackable = (*AptManager)(nil)

// RollbackPackage downgrades an APT package to targetVersion via `apt-get install -y --allow-downgrades <id>=<version>`.
func (a *AptManager) RollbackPackage(ctx context.Context, id, targetVersion string) error {
	if err := a.ValidateID(id); err != nil {
		return err
	}
	if err := pm.ValidateVersion(targetVersion); err != nil {
		return err
	}

	runner := a.runner
	exe, err := a.Path()
	if err != nil {
		if !pm.IsExecRunner(runner) {
			exe = "apt-get"
		} else {
			return err
		}
	}
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	stdout := a.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := a.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	args := []string{"install", "-y", "--allow-downgrades"}
	if a.offline {
		args = append(args, "--no-download")
	}
	args = append(args, id+"="+targetVersion)
	runExe, runArgs := pm.WrapSudo(exe, args)
	if err := runner.Run(ctx, runExe, runArgs, a.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("apt rollback failed for %s=%s: %w", id, targetVersion, err)
	}
	return nil
}
