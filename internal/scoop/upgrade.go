package scoop

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

// UpgradePackage upgrades a specific package by its ID using scoop update.
func (s *ScoopManager) UpgradePackage(ctx context.Context, id string) error {
	return s.UpgradePackages(ctx, []string{id})
}

// UpgradePackages upgrades one or more Scoop packages in a single `scoop update` invocation.
func (s *ScoopManager) UpgradePackages(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if err := s.ValidateID(id); err != nil {
			return err
		}
	}

	exe, err := s.resolveExe()
	if err != nil {
		return err
	}

	stdout := s.stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := s.stderr
	if stderr == nil {
		stderr = io.Discard
	}

	runner := s.runner
	if runner == nil {
		runner = pm.ExecRunner{}
	}

	args := append([]string{"update"}, ids...)
	var stderrBuf bytes.Buffer
	if err := runner.Run(ctx, exe, args, s.stdin, stdout, io.MultiWriter(stderr, &stderrBuf)); err != nil {
		stderrStr := strings.TrimSpace(stderrBuf.String())
		if stderrStr != "" {
			return fmt.Errorf("scoop update failed: %w (%s)", err, stderrStr)
		}
		return fmt.Errorf("scoop update failed: %w", err)
	}
	return nil
}

// UpgradePackagesDetailed upgrades multiple Scoop packages and reports per-package outcomes.
func (s *ScoopManager) UpgradePackagesDetailed(ctx context.Context, ids []string) ([]pm.BulkPackageResult, error) {
	return pm.RunDetailedBulk(ctx, ids, s.ValidateID, s.UpgradePackages, s.UpgradePackage)
}
