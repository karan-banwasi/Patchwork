package application

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/upgrade"
	"github.com/karan-banwasi/patchwork/internal/version"
)

type SavedPlan struct {
	Schema   string             `json:"schema_version"`
	Platform string             `json:"platform"`
	Created  time.Time          `json:"created_at"`
	Targets  []pm.PackageUpdate `json:"targets"`
}

func key(p pm.PackageUpdate) string { return strings.ToLower(p.ManagerName + ":" + p.Id) }
func NewPlan(r *pm.Registry, c *config.Config, updates []pm.PackageUpdate) (SavedPlan, error) {
	plan := SavedPlan{Schema: upgrade.CurrentSchemaVersion, Platform: runtime.GOOS + "/" + runtime.GOARCH, Created: time.Now().UTC(), Targets: []pm.PackageUpdate{}}
	allowed, _, err := upgrade.FilterPolicies(updates, c.Defaults.Exclude, c.Defaults.Level)
	if err != nil {
		return plan, err
	}
	for _, p := range allowed {
		if _, blocked := c.MatchPin(p.ManagerName, p.Id, p.Name, p.AvailableVersion); blocked {
			continue
		}
		if UnknownVersion(p.Version) || !version.IsUpgrade(p.ManagerName, p.Version, p.AvailableVersion) {
			return plan, fmt.Errorf("no verifiable upgrade for %s", key(p))
		}
		plan.Targets = append(plan.Targets, p)
	}
	return plan, upgrade.ValidateTargets(r, plan.Targets, c, c.Defaults.Level, false, true)
}

// Revalidate only executes targets independently rediscovered from the manager.
// Saved input is never used as a source of command arguments.
func Revalidate(ctx context.Context, r *pm.Registry, c *config.Config, data []byte, resume bool) (*upgrade.Plan, error) {
	var saved SavedPlan
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, err
	}
	if saved.Schema != upgrade.CurrentSchemaVersion || saved.Platform != runtime.GOOS+"/"+runtime.GOARCH || saved.Targets == nil {
		return nil, fmt.Errorf("unsupported plan format or platform")
	}
	if err := upgrade.ValidateTargets(r, saved.Targets, c, c.Defaults.Level, false, true); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	inventory := map[string]map[string]string{}
	var managers []string
	var pending []pm.PackageUpdate
	for _, p := range saved.Targets {
		if seen[key(p)] {
			return nil, fmt.Errorf("duplicate plan entry %s", key(p))
		}
		seen[key(p)] = true
		m, _ := r.GetManager(p.ManagerName)
		if inventory[m.Name()] == nil {
			list, err := upgrade.Inventory(ctx, r, m)
			if err != nil {
				return nil, err
			}
			inventory[m.Name()] = list
			managers = append(managers, m.Name())
		}
		actual := inventory[m.Name()][strings.ToLower(p.Id)]
		if resume && actual == p.AvailableVersion {
			continue
		}
		if actual == "" || actual != p.Version {
			return nil, fmt.Errorf("installed version changed for %s; regenerate plan", key(p))
		}
		pending = append(pending, p)
	}
	if len(pending) == 0 {
		return upgrade.NewPlan(r, nil, nil), nil
	}
	updates, _, err := r.FetchUpdates(ctx, managers...)
	if err != nil {
		return nil, err
	}
	current := map[string]pm.PackageUpdate{}
	for _, p := range updates {
		current[key(p)] = p
	}
	for i, p := range pending {
		u, ok := current[key(p)]
		if !ok || u.Id != p.Id || u.Version != p.Version || u.AvailableVersion != p.AvailableVersion || u.Source != p.Source {
			return nil, fmt.Errorf("candidate changed for %s; regenerate plan", key(p))
		}
		pending[i] = u
	}
	checked, err := NewPlan(r, c, pending)
	if err != nil {
		return nil, err
	}
	if len(checked.Targets) != len(pending) {
		return nil, fmt.Errorf("policy changed; regenerate plan")
	}
	return upgrade.NewPlan(r, checked.Targets, nil), nil
}
