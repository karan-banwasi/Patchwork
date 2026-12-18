package upgrade

import (
	"fmt"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

// orderGroups applies explicit manager dependencies within each deferral phase.
func orderGroups(groups []managerGroup, r *pm.Registry) ([]managerGroup, bool) {
	if r == nil || len(r.Settings) == 0 {
		return groups, false
	}
	pending := make(map[string]managerGroup)
	for _, g := range groups {
		pending[g.key] = g
	}
	var ordered []managerGroup
	serial := false
	var add func(string)
	add = func(key string) {
		g, ok := pending[key]
		if !ok {
			return
		}
		delete(pending, key)
		for _, dep := range r.Settings[key].After {
			for _, candidate := range groups {
				if candidate.key == dep {
					serial = true
					break
				}
			}
			add(dep)
		}
		ordered = append(ordered, g)
	}
	for _, g := range groups {
		add(g.key)
	}
	return ordered, serial
}

func dependencyFailed(g managerGroup, r *pm.Registry, results []Result) bool {
	if r == nil {
		return false
	}
	for _, dep := range r.Settings[g.key].After {
		for _, result := range results {
			if result.Package.ManagerName == dep && result.Status != StatusSucceeded {
				for _, item := range g.items {
					results[item.origIdx] = Result{Package: item.pkg, Status: StatusFailed, Error: fmt.Errorf("prerequisite %s failed", dep)}
				}
				return true
			}
		}
	}
	return false
}
