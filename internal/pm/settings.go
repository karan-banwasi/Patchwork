package pm

import (
	"context"
	"fmt"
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
	visiting, done := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(name string) error {
		if done[name] {
			return nil
		}
		if visiting[name] {
			return fmt.Errorf("manager ordering cycle at %s", name)
		}
		visiting[name] = true
		cfg := settings[name]
		if cfg.Timeout != "" {
			if d, err := time.ParseDuration(cfg.Timeout); err != nil || d <= 0 {
				return fmt.Errorf("invalid manager timeout for %s", name)
			}
		}
		if cfg.Retries < 0 || cfg.Retries > 5 {
			return fmt.Errorf("manager retries for %s must be 0 to 5", name)
		}
		for _, dep := range cfg.After {
			if err := visit(dep); err != nil {
				return err
			}
		}
		done[name] = true
		return nil
	}
	for name := range settings {
		if err := visit(name); err != nil {
			return err
		}
	}
	return nil
}

func (r *Registry) discover(ctx context.Context, m Manager) ([]PackageUpdate, []error, error) {
	for attempt := 0; ; attempt++ {
		var updates []PackageUpdate
		var warnings []error
		var err error
		if wf, ok := m.(WarningFetcher); ok {
			updates, warnings, err = wf.GetAvailableUpdatesWithWarnings(ctx)
		} else {
			updates, err = m.GetAvailableUpdates(ctx)
		}
		if err == nil || len(updates) > 0 || attempt >= r.Settings[m.Name()].Retries {
			return updates, warnings, err
		}
		select {
		case <-ctx.Done():
			return nil, warnings, ctx.Err()
		case <-time.After((250 * time.Millisecond) << attempt):
		}
	}
}
