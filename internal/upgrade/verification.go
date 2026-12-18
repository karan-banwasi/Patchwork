package upgrade

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/version"
)

// ValidateTargets rejects an unenforceable policy before any manager is run.
func ValidateTargets(reg *pm.Registry, targets []pm.PackageUpdate, cfg *config.Config, level string, ignorePins, strict bool) error {
	_, err := ResolveExactTargets(reg, targets, cfg, level, ignorePins, strict)
	return err
}

// ResolveExactTargets validates targets against policy/capability constraints and returns
// the set of target keys requiring exact-version enforcement.
func ResolveExactTargets(reg *pm.Registry, targets []pm.PackageUpdate, cfg *config.Config, level string, ignorePins, strict bool) (map[string]bool, error) {
	level = strings.TrimSpace(level)
	for _, p := range targets {
		if !reg.ShouldDefer(p) {
			for _, dep := range transitiveDeps(canonicalManagerKey(reg, p.ManagerName), reg) {
				for _, other := range targets {
					if dep == canonicalManagerKey(reg, other.ManagerName) && reg.ShouldDefer(other) {
						return nil, fmt.Errorf("manager ordering conflicts with deferred package %s", other.Id)
					}
				}
			}
		}
	}
	exact := make(map[string]bool)
	for _, p := range targets {
		m, ok := reg.GetManager(p.ManagerName)
		if !ok || reg.IsDisabled(p.ManagerName) {
			return nil, fmt.Errorf("unavailable manager %q", p.ManagerName)
		}
		if err := m.ValidateID(p.Id); err != nil {
			return nil, err
		}
		if reg.Offline && !pm.CanUpgradeOffline(m) {
			return nil, fmt.Errorf("%s does not support offline upgrades", m.Name())
		}
		required := strict || strings.EqualFold(level, "patch") || strings.EqualFold(level, "minor")
		if !ignorePins && cfg != nil {
			pin, blocked := cfg.MatchPin(m.Name(), p.Id, p.Name, p.AvailableVersion)
			if blocked {
				return nil, fmt.Errorf("%s is pinned", p.Id)
			}
			required = required || (pin != nil && !pin.IsExpired() && pin.Version != "")
		}
		if required {
			if _, ok := m.(pm.VersionedUpgrader); !ok || p.AvailableVersion == "" {
				return nil, fmt.Errorf("%s cannot guarantee an exact upgrade for %s", m.Name(), p.Id)
			}
			if err := pm.ValidateVersion(p.AvailableVersion); err != nil {
				return nil, err
			}
			exact[exactTargetKey(p)] = true
			exact[exactTargetKey(pm.PackageUpdate{ManagerName: m.Name(), Id: p.Id})] = true
		}
	}
	return exact, nil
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

// VerifyInventory resolves installed versions for post-upgrade verification, preferring
// VerificationInventory when implemented by a manager.
func VerifyInventory(ctx context.Context, r *pm.Registry, m pm.Manager, targets []pm.PackageUpdate) (map[string]string, error) {
	if vi, ok := m.(pm.VerificationInventory); ok {
		lookup, cancel := context.WithTimeout(ctx, r.ManagerTimeout(m))
		defer cancel()
		raw, err := vi.InstalledVersions(lookup, targets)
		if err != nil {
			return nil, err
		}
		versions := make(map[string]string, len(raw))
		for k, v := range raw {
			versions[strings.ToLower(k)] = v
		}
		return versions, nil
	}
	return Inventory(ctx, r, m)
}

func (e *Executor) verifyGroup(ctx context.Context, m pm.Manager, items []indexedTarget, results []Result, w io.Writer, plan *Plan) {
	var succeededPkgs []pm.PackageUpdate
	for _, i := range items {
		if results[i.origIdx].Status == StatusSucceeded {
			succeededPkgs = append(succeededPkgs, i.pkg)
		}
	}
	if len(succeededPkgs) == 0 {
		return
	}

	verifyCtx := ctx
	if ctx.Err() != nil {
		timeout := pm.DefaultFetchTimeout
		if e.Registry != nil {
			timeout = e.Registry.ManagerTimeout(m)
		}
		if timeout > 15*time.Second {
			timeout = 15 * time.Second
		}
		var cancel context.CancelFunc
		verifyCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer cancel()
	}

	installed, err := VerifyInventory(verifyCtx, e.Registry, m, succeededPkgs)
	for _, i := range items {
		r := &results[i.origIdx]
		if r.Status != StatusSucceeded {
			continue
		}
		key := strings.ToLower(i.pkg.Id)
		trimmedActual := strings.TrimSpace(installed[key])
		actual := trimmedActual
		expected := i.pkg.AvailableVersion
		if trimmedActual != "" && !strings.EqualFold(trimmedActual, "unknown") {
			r.Package.AvailableVersion = trimmedActual
		}
		requiresExact := plan.RequiresExact(i.pkg)
		switch {
		case err != nil:
			r.Error = fmt.Errorf("cannot verify %s: %w", i.pkg.Id, err)
		case trimmedActual == "" || strings.EqualFold(trimmedActual, "unknown"):
			r.Error = fmt.Errorf("cannot verify installed version of %s", i.pkg.Id)
		case expected != "":
			cmp := version.Compare(m.Name(), actual, expected)
			switch {
			// Ordering ignores build metadata. Reviewed targets require identity.
			case actual == expected || (!requiresExact && cmp == 0):
			case !requiresExact && strings.EqualFold(m.Name(), "brew") && strings.EqualFold(expected, "HEAD") && strings.HasPrefix(strings.ToUpper(actual), "HEAD-"):
			case !requiresExact && cmp > 0 && (i.pkg.Version == "" || version.IsUpgrade(m.Name(), i.pkg.Version, actual)):
			default:
				r.Error = fmt.Errorf("expected %s, installed %s", expected, actual)
			}
		}
		if r.Error != nil {
			r.Status = StatusFailed
			fmt.Fprintf(w, "Verification failed for %s: %v\n", i.pkg.Id, r.Error)
		}
	}
}

func groupPackageList(items []indexedTarget) []pm.PackageUpdate {
	out := make([]pm.PackageUpdate, 0, len(items))
	for _, i := range items {
		out = append(out, i.pkg)
	}
	return out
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
