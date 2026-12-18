package pm

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// ManagerSettings controls discovery and execution order. Retries apply only to discovery.
type ManagerSettings struct {
	Timeout   string   `json:"timeout,omitempty"`
	Retries   int      `json:"retries,omitempty"`
	NoRefresh bool     `json:"no_refresh,omitempty"`
	After     []string `json:"after,omitempty"`
}

func ValidateSettings(settings map[string]ManagerSettings) error {
	norm := make(map[string]ManagerSettings, len(settings))
	for rawName, cfg := range settings {
		name := strings.ToLower(strings.TrimSpace(rawName))
		if name == "" {
			return fmt.Errorf("manager settings key cannot be empty")
		}
		if _, dup := norm[name]; dup {
			return fmt.Errorf("duplicate manager settings for %s", name)
		}
		if cfg.Timeout != "" {
			if d, err := time.ParseDuration(cfg.Timeout); err != nil || d <= 0 {
				return fmt.Errorf("invalid manager timeout for %s", name)
			}
		}
		if cfg.Retries < 0 || cfg.Retries > 5 {
			return fmt.Errorf("manager retries for %s must be 0 to 5", name)
		}
		for _, rawDep := range cfg.After {
			if strings.TrimSpace(rawDep) == "" {
				return fmt.Errorf("empty manager dependency in after for %s", name)
			}
		}
		norm[name] = cfg
	}

	visiting, done := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(name string) error {
		key := strings.ToLower(strings.TrimSpace(name))
		if done[key] {
			return nil
		}
		if visiting[key] {
			return fmt.Errorf("manager ordering cycle at %s", key)
		}
		visiting[key] = true
		cfg := norm[key]
		for _, dep := range cfg.After {
			if err := visit(dep); err != nil {
				return err
			}
		}
		done[key] = true
		return nil
	}
	for name := range norm {
		if err := visit(name); err != nil {
			return err
		}
	}
	return nil
}

// ManagerSetting looks up settings for name case-insensitively, resolving aliases if registered.
func (r *Registry) ManagerSetting(name string) ManagerSettings {
	if r == nil || len(r.Settings) == 0 {
		return ManagerSettings{}
	}
	if s, ok := r.Settings[name]; ok {
		return s
	}
	norm := strings.ToLower(strings.TrimSpace(name))
	if norm == "" {
		return ManagerSettings{}
	}
	if s, ok := r.Settings[norm]; ok {
		return s
	}
	if mgr, ok := r.GetManager(norm); ok {
		canon := strings.ToLower(mgr.Name())
		if s, ok := r.Settings[canon]; ok {
			return s
		}
		for k, s := range r.Settings {
			kn := strings.ToLower(strings.TrimSpace(k))
			if kn == canon {
				return s
			}
			for _, a := range mgr.Aliases() {
				if kn == strings.ToLower(a) {
					return s
				}
			}
		}
	}
	for k, s := range r.Settings {
		if strings.EqualFold(strings.TrimSpace(k), norm) {
			return s
		}
	}
	return ManagerSettings{}
}

func (r *Registry) discover(ctx context.Context, m Manager) ([]PackageUpdate, []error, error) {
	retries := r.ManagerSetting(m.Name()).Retries
	for attempt := 0; ; attempt++ {
		var updates []PackageUpdate
		var warnings []error
		var err error
		if wf, ok := m.(WarningFetcher); ok {
			updates, warnings, err = wf.GetAvailableUpdatesWithWarnings(ctx)
		} else {
			updates, err = m.GetAvailableUpdates(ctx)
		}
		if err == nil || len(updates) > 0 || attempt >= retries {
			return updates, warnings, err
		}
		select {
		case <-ctx.Done():
			return nil, warnings, ctx.Err()
		case <-time.After((250 * time.Millisecond) << attempt):
		}
	}
}
