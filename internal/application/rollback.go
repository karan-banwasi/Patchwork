package application

import (
	"fmt"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/history"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/upgrade"
)

type RollbackRequest struct {
	Last  bool
	RunID string
	To    string
}
type RollbackTarget struct {
	Name          string
	ID            string
	Manager       string
	FromVersion   string
	TargetVersion string
}

func ResolveRollbackTargets(opts RollbackRequest, args []string, mgrFilter string) ([]RollbackTarget, []upgrade.Result, error) {
	if opts.Last || opts.RunID != "" {
		return resolveRunRollbackTargets(opts, mgrFilter)
	}

	var targets []RollbackTarget
	for _, pkgArg := range args {
		if opts.To != "" && mgrFilter != "" {
			// When both -m and --to are explicitly provided, history lookup is optional.
			targets = append(targets, RollbackTarget{
				Name:          pkgArg,
				ID:            pkgArg,
				Manager:       mgrFilter,
				TargetVersion: opts.To,
			})
			continue
		}

		item, _, err := history.FindLatestForPackage(mgrFilter, pkgArg)
		if err != nil {
			return nil, nil, err
		}
		if item == nil {
			if mgrFilter != "" {
				return nil, nil, fmt.Errorf("no successful upgrade history found for package %q in manager %q", pkgArg, mgrFilter)
			}
			return nil, nil, fmt.Errorf("no successful upgrade history found for package %q (specify -m <manager> and --to <version> to roll back manually)", pkgArg)
		}

		targetVer := opts.To
		if targetVer == "" {
			if UnknownVersion(item.FromVersion) {
				return nil, nil, fmt.Errorf("previous version for package %q (%s) is unknown in history; specify --to <version> explicitly", item.ID, item.Manager)
			}
			targetVer = item.FromVersion
		}

		name := item.Name
		if name == "" {
			name = item.ID
		}
		targets = append(targets, RollbackTarget{
			Name:          name,
			ID:            item.ID,
			Manager:       item.Manager,
			FromVersion:   item.ToVersion,
			TargetVersion: targetVer,
		})
	}
	return targets, nil, nil
}

func resolveRunRollbackTargets(opts RollbackRequest, mgrFilter string) ([]RollbackTarget, []upgrade.Result, error) {
	var entry *history.Entry
	if opts.RunID != "" {
		var err error
		entry, err = history.FindEntry(opts.RunID)
		if err != nil {
			return nil, nil, err
		}
		if entry == nil {
			return nil, nil, fmt.Errorf("upgrade run %q not found in history", opts.RunID)
		}
	} else {
		entries, err := history.LoadAll()
		if err != nil {
			return nil, nil, err
		}
		for i := len(entries) - 1; i >= 0; i-- {
			if strings.EqualFold(entries[i].Mode, "rollback") {
				continue
			}
			latest := entries[i]
			entry = &latest
			break
		}
		if entry == nil {
			return nil, nil, fmt.Errorf("no upgrade history found")
		}
	}

	var targets []RollbackTarget
	var preFailures []upgrade.Result
	for _, item := range entry.Items {
		if !strings.EqualFold(item.Status, string(upgrade.StatusSucceeded)) {
			continue
		}
		if mgrFilter != "" && !strings.EqualFold(item.Manager, mgrFilter) {
			continue
		}
		name := item.Name
		if name == "" {
			name = item.ID
		}
		if UnknownVersion(item.FromVersion) {
			preFailures = append(preFailures, upgrade.Result{
				Package: pm.PackageUpdate{
					Name:        name,
					Id:          item.ID,
					Version:     item.ToVersion,
					ManagerName: item.Manager,
				},
				Status: upgrade.StatusFailed,
				Error:  fmt.Errorf("previous version for package %q (%s) is unknown in history; specify --to <version> explicitly", item.ID, item.Manager),
			})
			continue
		}
		targets = append(targets, RollbackTarget{
			Name:          name,
			ID:            item.ID,
			Manager:       item.Manager,
			FromVersion:   item.ToVersion,
			TargetVersion: item.FromVersion,
		})
	}

	if len(targets) == 0 && len(preFailures) == 0 {
		return nil, nil, fmt.Errorf("no succeeded packages found in run %q", entry.RunID)
	}
	if len(targets) == 0 && len(preFailures) == 1 {
		return nil, nil, preFailures[0].Error
	}
	return targets, preFailures, nil
}

func ValidateRollbackTarget(registry *pm.Registry, t RollbackTarget) error {
	mgr, exists := registry.GetManager(t.Manager)
	if !exists {
		return fmt.Errorf("package manager %q is not registered or supported on this platform", t.Manager)
	}
	if registry.IsDisabled(mgr.Name()) {
		return fmt.Errorf("package manager %q is disabled in configuration", mgr.Name())
	}
	if _, ok := mgr.(pm.Rollbackable); !ok {
		return fmt.Errorf("package manager %q does not support rollback", mgr.Name())
	}
	if err := mgr.ValidateID(t.ID); err != nil {
		return err
	}
	if err := pm.ValidateVersion(t.TargetVersion); err != nil {
		return err
	}
	return nil
}

func UnknownVersion(v string) bool {
	trimmed := strings.TrimSpace(v)
	return trimmed == "" || strings.EqualFold(trimmed, "unknown")
}
