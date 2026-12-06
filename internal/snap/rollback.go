package snap

import (
	"context"
	"fmt"
	"io"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

var _ pm.Rollbackable = (*SnapManager)(nil)

func isNumericRevision(v string) bool {
	if v == "" {
		return false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return false
		}
	}
	return true
}

// RollbackPackage reverts a Snap package. When targetVersion is a numeric snap revision,
// it passes `--revision <rev>`; otherwise it invokes `snap revert <id>` to restore the
// previously active locally cached revision.
func (s *SnapManager) RollbackPackage(ctx context.Context, id, targetVersion string) error {
	if err := s.ValidateID(id); err != nil {
		return err
	}
	if err := pm.ValidateVersion(targetVersion); err != nil {
		return err
	}

	runner := s.runner
	exe, err := s.Path()
	if err != nil {
		if !pm.IsExecRunner(runner) {
			exe = "snap"
		} else {
			return err
		}
	}
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	stdout := s.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := s.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	args := []string{"revert", id}
	if isNumericRevision(targetVersion) {
		args = append(args, "--revision", targetVersion)
	} else {
		fmt.Fprintf(stderr, "Note: [snap] reverting %s to previously active revision (snap revert does not accept arbitrary version %q)\n", id, targetVersion)
	}

	runExe, runArgs := pm.WrapSudo(exe, args)
	if err := runner.Run(ctx, runExe, runArgs, s.stdin, stdout, stderr); err != nil {
		return fmt.Errorf("snap rollback failed for %s: %w", id, err)
	}
	return nil
}
