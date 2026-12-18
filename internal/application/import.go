package application

import (
	"strings"

	"github.com/karan-banwasi/patchwork/internal/config"
)

func MergePins(cfg *config.Config, pins []config.PinEntry) int {
	count := 0
	for _, pin := range pins {
		if !hasExactPinEntry(cfg, pin) && cfg.AddPinEntry(pin) {
			count++
		}
	}
	return count
}

func hasExactPinEntry(cfg *config.Config, target config.PinEntry) bool {
	if cfg == nil {
		return false
	}
	targetMgr := strings.ToLower(strings.TrimSpace(target.Manager))
	targetID := strings.TrimSpace(target.ID)
	for _, p := range cfg.Pins {
		if !strings.EqualFold(strings.TrimSpace(p.Manager), targetMgr) || !strings.EqualFold(strings.TrimSpace(p.ID), targetID) {
			continue
		}
		if p.Version != target.Version || p.Reason != target.Reason {
			continue
		}
		if (p.ExpiresAt == nil) != (target.ExpiresAt == nil) {
			continue
		}
		if p.ExpiresAt != nil && !p.ExpiresAt.Equal(*target.ExpiresAt) {
			continue
		}
		return true
	}
	return false
}
