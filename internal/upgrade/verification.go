package upgrade

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/pm"
)

// ValidateTargets rejects an unenforceable policy before any manager is run.
func ValidateTargets(reg *pm.Registry, targets []pm.PackageUpdate, cfg *config.Config, level string, ignorePins, strict bool) error {
	level = strings.TrimSpace(level)
	for _, p := range targets {
		if !reg.ShouldDefer(p) {
			for _, dep := range reg.Settings[p.ManagerName].After {
				for _, other := range targets {
					if dep == other.ManagerName && reg.ShouldDefer(other) {
						return fmt.Errorf("manager ordering conflicts with deferred package %s", other.Id)
					}
				}
			}
		}
	}
	for _, p := range targets {
		m, ok := reg.GetManager(p.ManagerName)
		if !ok || reg.IsDisabled(p.ManagerName) {
			return fmt.Errorf("unavailable manager %q", p.ManagerName)
		}
		if err := m.ValidateID(p.Id); err != nil {
			return err
		}
		if reg.Offline && !pm.CanUpgradeOffline(m) {
			return fmt.Errorf("%s does not support offline upgrades", m.Name())
		}
		required := strict || strings.EqualFold(level, "patch") || strings.EqualFold(level, "minor")
		if !ignorePins && cfg != nil {
			pin, blocked := cfg.MatchPin(m.Name(), p.Id, p.Name, p.AvailableVersion)
			if blocked {
				return fmt.Errorf("%s is pinned", p.Id)
			}
			required = required || pin != nil && !pin.IsExpired() && pin.Version != ""
		}
		if required {
			if _, ok := m.(pm.VersionedUpgrader); !ok || p.AvailableVersion == "" {
				return fmt.Errorf("%s cannot guarantee an exact upgrade for %s", m.Name(), p.Id)
			}
			if err := pm.ValidateVersion(p.AvailableVersion); err != nil {
				return err
			}
		}
	}
	return nil
}

// Inventory reads installed versions once per manager, with a bounded lookup.
func Inventory(ctx context.Context, r *pm.Registry, m pm.Manager) (map[string]string, error) {
	l, ok := m.(pm.Lister)
	if !ok {
		return nil, fmt.Errorf("%s does not report installed versions", m.Name())
	}
	lookup, cancel := context.WithTimeout(ctx, r.ManagerTimeout(m))
	defer cancel()
	pkgs, err := l.ListInstalled(lookup)
	if err != nil {
		return nil, err
	}
	versions := make(map[string]string, len(pkgs))
	for _, p := range pkgs {
		versions[strings.ToLower(p.ID)] = p.Version
	}
	return versions, nil
}

func (e *Executor) verifyGroup(ctx context.Context, m pm.Manager, items []indexedTarget, results []Result, w io.Writer) {
	installed, err := Inventory(ctx, e.Registry, m)
	for _, i := range items {
		r := &results[i.origIdx]
		if r.Status != StatusSucceeded {
			continue
		}
		actual := installed[strings.ToLower(i.pkg.Id)]
		expected := i.pkg.AvailableVersion
		r.Package.AvailableVersion = actual
		switch {
		case err != nil:
			r.Error = fmt.Errorf("cannot verify %s: %w", i.pkg.Id, err)
		case actual == "" || strings.EqualFold(actual, "unknown"):
			r.Error = fmt.Errorf("cannot verify installed version of %s", i.pkg.Id)
		case expected != "" && actual != expected:
			r.Error = fmt.Errorf("expected %s, installed %s", expected, actual)
		}
		if r.Error != nil {
			r.Status = StatusFailed
			fmt.Fprintf(w, "Verification failed for %s: %v\n", i.pkg.Id, r.Error)
		}
	}
}

func groupVersions(items []indexedTarget) map[string]pm.PackageUpdate {
	out := make(map[string]pm.PackageUpdate, len(items))
	for _, i := range items {
		out[strings.ToLower(i.pkg.Id)] = i.pkg
	}
	return out
}

// ResolveExplicit enriches typed IDs with current and candidate versions before filtering.
func ResolveExplicit(ctx context.Context, r *pm.Registry, m pm.Manager, targets []pm.PackageUpdate, w io.Writer) error {
	if r.Offline && !pm.CanUpgradeOffline(m) {
		return fmt.Errorf("%s does not support offline upgrades", m.Name())
	}
	updates, warnings, err := r.FetchUpdates(ctx, m.Name())
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		fmt.Fprintf(w, "Warning: %v\n", err)
	}
	for _, warning := range warnings {
		fmt.Fprintf(w, "Warning: %v\n", warning)
	}
	byID := map[string]pm.PackageUpdate{}
	for _, p := range updates {
		byID[strings.ToLower(p.Id)] = p
	}
	var versions map[string]string
	for i, p := range targets {
		key := strings.ToLower(p.Id)
		if u, ok := byID[key]; ok {
			targets[i] = u
			if u.Version != "" && !strings.EqualFold(u.Version, "unknown") {
				continue
			}
		}
		if _, ok := m.(pm.Lister); ok && versions == nil {
			versions, err = Inventory(ctx, r, m)
			if err != nil {
				return fmt.Errorf("read installed versions: %w", err)
			}
		}
		targets[i].Version = versions[key]
	}
	return ctx.Err()
}
