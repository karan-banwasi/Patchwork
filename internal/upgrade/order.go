package upgrade

import (
	"fmt"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/pm"
)

func canonicalManagerKey(r *pm.Registry, name string) string {
	norm := strings.ToLower(strings.TrimSpace(name))
	if r != nil && norm != "" {
		if m, ok := r.GetManager(norm); ok {
			return strings.ToLower(m.Name())
		}
	}
	return norm
}

// transitiveDeps returns direct and transitive prerequisite manager keys from Settings.After.
func transitiveDeps(key string, r *pm.Registry) []string {
	if r == nil || len(r.Settings) == 0 {
		return nil
	}
	visited := map[string]bool{canonicalManagerKey(r, key): true}
	var deps []string
	var walk func(string)
	walk = func(cur string) {
		for _, rawDep := range r.ManagerSetting(cur).After {
			dep := canonicalManagerKey(r, rawDep)
			if dep == "" || visited[dep] {
				continue
			}
			visited[dep] = true
			deps = append(deps, dep)
			walk(dep)
		}
	}
	walk(key)
	return deps
}

// orderGroups applies explicit manager dependencies within each deferral phase.
func orderGroups(groups []managerGroup, r *pm.Registry) ([]managerGroup, bool) {
	if r == nil || len(r.Settings) == 0 {
		return groups, false
	}
	pending := make(map[string]managerGroup, len(groups))
	inGroups := make(map[string]bool, len(groups))
	for _, g := range groups {
		pending[g.key] = g
		inGroups[g.key] = true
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
		for _, dep := range transitiveDeps(key, r) {
			if inGroups[dep] {
				serial = true
				add(dep)
			}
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
	for _, dep := range transitiveDeps(g.key, r) {
		for _, result := range results {
			if result.Status == "" {
				continue
			}
			if canonicalManagerKey(r, result.Package.ManagerName) == dep && result.Status != StatusSucceeded {
				for _, item := range g.items {
					results[item.origIdx] = Result{Package: item.pkg, Status: StatusFailed, Error: fmt.Errorf("prerequisite %s failed", dep)}
				}
				return true
			}
		}
	}
	return false
}
