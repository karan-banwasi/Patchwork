package zypper

import (
	"context"
	"fmt"
	"io"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

var _ pm.Rollbackable = (*ZypperManager)(nil)

// RollbackPackage downgrades a zypper package to targetVersion via `zypper --non-interactive install --oldpackage <id>=<version>`.
func (z *ZypperManager) RollbackPackage(ctx context.Context, id, targetVersion string) error {
	if err := z.ValidateID(id); err != nil {
		return err
	}
	if err := pm.ValidateVersion(targetVersion); err != nil {
		return err
	}

	runner := z.runner
	exe, err := z.Path()
	if err != nil {
		if !pm.IsExecRunner(runner) {
			exe = "zypper"
		} else {
			return err
		}
	}
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	stdout := z.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := z.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	args := []string{"--non-interactive"}
	if z.offline {
		args = append(args, "--no-refresh")
	}
	args = append(args, "install", "--oldpackage", id+"="+targetVersion)
	runExe, runArgs := pm.WrapSudo(exe, args)
	if err := runner.Run(ctx, runExe, runArgs, z.stdin, stdout, stderr); err != nil && !zypperIsSuccessExitCode(err) {
		return fmt.Errorf("zypper rollback failed for %s=%s: %w", id, targetVersion, err)
	}
	return nil
}
