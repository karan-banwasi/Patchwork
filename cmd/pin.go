package cmd

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/upgrade"
	semver "github.com/karan-banwasi/patchwork/internal/version"
	"github.com/spf13/cobra"
)

// filterOutPinned removes packages that are pinned in the user's configuration.
// It fails closed: if the configuration file exists but cannot be parsed, it returns an error.
func filterOutPinned(updates []pm.PackageUpdate) ([]pm.PackageUpdate, int, error) {
	allowed, skipped, err := upgrade.FilterPins(updates, false)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to load configuration: %w", err)
	}
	return allowed, len(skipped), nil
}

func parseExpiry(s string) (*time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return &t, nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		t = time.Date(t.Year(), t.Month(), t.Day(), 23, 59, 59, 0, time.UTC)
		return &t, nil
	}
	if strings.HasSuffix(s, "d") || strings.HasSuffix(s, "D") {
		daysStr := s[:len(s)-1]
		if days, err := strconv.Atoi(daysStr); err == nil {
			if days <= 0 {
				return nil, fmt.Errorf("expiry duration %q must be positive", s)
			}
			t := time.Now().AddDate(0, 0, days).UTC()
			return &t, nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil {
		if d <= 0 {
			return nil, fmt.Errorf("expiry duration %q must be positive", s)
		}
		t := time.Now().Add(d).UTC()
		return &t, nil
	}
	return nil, fmt.Errorf("invalid expiry format %q (expected RFC3339, YYYY-MM-DD, or duration like 30d, 24h)", s)
}

func validatePinConstraint(constraint string) error {
	trimmed := strings.TrimSpace(constraint)
	if trimmed == "" {
		return nil
	}
	hasClause := false
	for _, raw := range strings.Split(trimmed, ",") {
		if strings.TrimSpace(raw) != "" {
			hasClause = true
			break
		}
	}
	if !hasClause {
		return fmt.Errorf("invalid version constraint %q: no valid clauses", constraint)
	}
	if _, err := semver.EvaluateConstraint("", "1.0.0", trimmed); err != nil {
		return fmt.Errorf("invalid version constraint %q: %w", constraint, err)
	}
	return nil
}

func findExistingPin(cfg *config.Config, target string) (config.PinEntry, bool) {
	if cfg == nil {
		return config.PinEntry{}, false
	}
	trimmed := strings.TrimSpace(target)
	var targetMgr, targetID string
	if idx := strings.IndexByte(trimmed, ':'); idx > 0 && idx < len(trimmed)-1 {
		targetMgr = strings.ToLower(strings.TrimSpace(trimmed[:idx]))
		targetID = strings.TrimSpace(trimmed[idx+1:])
	} else {
		targetID = trimmed
	}
	for _, p := range cfg.Pins {
		if strings.EqualFold(strings.TrimSpace(p.Manager), targetMgr) && strings.EqualFold(strings.TrimSpace(p.ID), targetID) {
			return p, true
		}
	}
	return config.PinEntry{}, false
}

func newPinCmd() *cobra.Command {
	var versionFlag string
	var reasonFlag string
	var expiresFlag string

	cmd := &cobra.Command{
		Use:               "pin <package-id> [package-id...]",
		Short:             "Pin one or more packages to ignore them during check and upgrade",
		Long:              `Add one or more package IDs (or manager-scoped entries like winget:Git.Git) to the Patchwork ignore list so they are skipped during 'pw check' and 'pw upgrade'.`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeAvailablePackageIDs,
		RunE: func(cmd *cobra.Command, args []string) error {
			unlock, err := config.Lock(cmd.Context())
			if err != nil {
				return err
			}
			defer unlock()
			cfg, err := config.Load()
			if err != nil {
				return fmt.Errorf("failed to load config: %w", err)
			}
			exp, err := parseExpiry(expiresFlag)
			if err != nil {
				return err
			}
			if err := validatePinConstraint(versionFlag); err != nil {
				return err
			}
			for _, id := range args {
				if strings.TrimSpace(id) == "" {
					return errors.New("package identifier cannot be empty")
				}
			}

			verChanged := cmd.Flags().Changed("version")
			reasonChanged := cmd.Flags().Changed("reason")
			expiresChanged := cmd.Flags().Changed("expires")

			anyChanged := false
			for _, rawID := range args {
				id := strings.TrimSpace(rawID)
				if !verChanged && !reasonChanged && !expiresChanged {
					if !cfg.Pin(id) {
						fmt.Fprintf(cmd.OutOrStdout(), "Package %q is already pinned.\n", id)
						continue
					}
					anyChanged = true
					fmt.Fprintf(cmd.OutOrStdout(), "Pinned package %q (will be skipped during check and upgrade).\n", id)
				} else {
					existing, found := findExistingPin(cfg, id)
					entry := config.PinEntry{
						ID:        id,
						Version:   versionFlag,
						Reason:    reasonFlag,
						ExpiresAt: exp,
					}
					if found {
						if !verChanged {
							entry.Version = existing.Version
						}
						if !reasonChanged {
							entry.Reason = existing.Reason
						}
						if !expiresChanged {
							entry.ExpiresAt = existing.ExpiresAt
						}
					}
					if !cfg.AddPinEntry(entry) {
						return fmt.Errorf("failed to pin package %q", id)
					}
					anyChanged = true
					var details []string
					if entry.Version != "" {
						details = append(details, fmt.Sprintf("version: %s", entry.Version))
					}
					if entry.Reason != "" {
						details = append(details, fmt.Sprintf("reason: %s", entry.Reason))
					}
					if entry.ExpiresAt != nil {
						details = append(details, fmt.Sprintf("expires: %s", entry.ExpiresAt.Format("2006-01-02")))
					}
					fmt.Fprintf(cmd.OutOrStdout(), "Pinned package %q (%s).\n", id, strings.Join(details, ", "))
				}
			}
			if anyChanged {
				if err := cfg.Save(); err != nil {
					return fmt.Errorf("failed to save config: %w", err)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&versionFlag, "version", "", "Version constraint for pin (e.g. '<23', '~22.0.0')")
	cmd.Flags().StringVar(&reasonFlag, "reason", "", "Reason for pinning this package")
	cmd.Flags().StringVar(&expiresFlag, "expires", "", "Expiration date or duration for pin (e.g. '2026-12-31', '30d')")

	return cmd
}

func newUnpinCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "unpin <package-id> [package-id...]",
		Short: "Unpin one or more previously pinned packages",
		Long:  `Remove one or more package IDs (or manager:id entries) from the Patchwork ignore list so their updates are shown again.`,
		Args:  cobra.MinimumNArgs(1),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			cfg, err := config.Load()
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			already := make(map[string]bool, len(args))
			for _, a := range args {
				already[strings.ToLower(a)] = true
			}
			var out []string
			for _, p := range cfg.PinnedPackages {
				if !already[strings.ToLower(p)] {
					out = append(out, p)
				}
			}
			return out, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			unlock, err := config.Lock(cmd.Context())
			if err != nil {
				return err
			}
			defer unlock()
			cfg, err := config.Load()
			if err != nil {
				return fmt.Errorf("failed to load config: %w", err)
			}
			var missing []string
			anyChanged := false
			for _, id := range args {
				if !cfg.Unpin(id) {
					missing = append(missing, id)
					continue
				}
				anyChanged = true
				fmt.Fprintf(cmd.OutOrStdout(), "Unpinned package %q.\n", id)
			}
			if anyChanged {
				if err := cfg.Save(); err != nil {
					return fmt.Errorf("failed to save config: %w", err)
				}
			}
			if len(missing) > 0 {
				return fmt.Errorf("package %q is not currently pinned", strings.Join(missing, ", "))
			}
			return nil
		},
	}
}

func newPinnedCmd() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "pinned",
		Short: "List all pinned (ignored) packages",
		Long:  `Display all packages currently pinned in the Patchwork configuration.`,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return fmt.Errorf("failed to load config: %w", err)
			}
			if jsonOutput {
				type pinnedPkg struct {
					Raw       string     `json:"raw"`
					ID        string     `json:"id"`
					Manager   string     `json:"manager,omitempty"`
					Version   string     `json:"version,omitempty"`
					Reason    string     `json:"reason,omitempty"`
					ExpiresAt *time.Time `json:"expires_at,omitempty"`
					Expired   bool       `json:"expired"`
				}
				type jsonPinnedOutput struct {
					SchemaVersion string      `json:"schema_version"`
					Count         int         `json:"count"`
					Packages      []pinnedPkg `json:"pinned_packages"`
				}
				out := jsonPinnedOutput{
					SchemaVersion: upgrade.CurrentSchemaVersion,
					Count:         len(cfg.Pins),
					Packages:      make([]pinnedPkg, 0, len(cfg.Pins)),
				}
				for _, p := range cfg.Pins {
					rawID := p.ID
					if p.Manager != "" {
						rawID = p.Manager + ":" + p.ID
					}
					item := pinnedPkg{
						Raw:       rawID,
						ID:        p.ID,
						Manager:   p.Manager,
						Version:   p.Version,
						Reason:    p.Reason,
						ExpiresAt: p.ExpiresAt,
						Expired:   p.IsExpired(),
					}
					out.Packages = append(out.Packages, item)
				}
				return encodeIndentedJSON(cmd.OutOrStdout(), out)
			}
			out := cmd.OutOrStdout()
			if len(cfg.Pins) == 0 {
				fmt.Fprintln(out, "No packages are currently pinned.")
				return nil
			}
			fmt.Fprintf(out, "Pinned packages (%d):\n", len(cfg.Pins))
			for _, p := range cfg.Pins {
				mgrStr := "all managers"
				if p.Manager != "" {
					mgrStr = "manager: " + p.Manager
				}
				line := fmt.Sprintf("  - %s (%s)", p.ID, mgrStr)
				if p.Version != "" {
					line += fmt.Sprintf(" [constraint: %s]", p.Version)
				}
				if p.Reason != "" {
					line += fmt.Sprintf(" [reason: %s]", p.Reason)
				}
				if p.ExpiresAt != nil {
					line += fmt.Sprintf(" [expires: %s]", p.ExpiresAt.Format("2006-01-02"))
					if p.IsExpired() {
						line += " [EXPIRED]"
					}
				}
				fmt.Fprintln(out, line)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "Output pinned packages in JSON format")
	return cmd
}
