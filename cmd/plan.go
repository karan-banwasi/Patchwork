package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/karan-banwasi/patchwork/internal/application"
	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/exitcodes"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/upgrade"
	"github.com/spf13/cobra"
)

func newPlanCmd() *cobra.Command {
	var (
		output, manager, level string
		excludes               []string
		timeout                time.Duration
		offline, noRefresh     bool
		policy                 releasePolicy
	)
	cmd := &cobra.Command{Use: "plan", Short: "Save exact upgrade targets for review", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		r, c, err := getDefaultRegistryAndConfig()
		if err != nil {
			return err
		}
		configureRegistryIO(r, nil, io.Discard, cmd.ErrOrStderr())
		hydrateCommonDefaults(cmd, c, &timeout, &noRefresh, &level, &excludes)
		effectiveOffline := offline || isEnvTruthy("PATCHWORK_OFFLINE")
		if err := policy.validate(effectiveOffline); err != nil {
			return err
		}
		r.SetOffline(effectiveOffline)
		if timeout > 0 {
			r.FetchTimeout = timeout
		}
		r.SkipRefresh = noRefresh || r.Offline

		var filter []string
		if manager != "" {
			mgr, err := resolveManager(cmd.Context(), r, manager, true, true)
			if err != nil {
				return err
			}
			filter = append(filter, mgr.Name())
		}
		updates, warnings, err := r.FetchUpdates(cmd.Context(), filter...)
		if err != nil {
			return err
		}
		for _, w := range warnings {
			fmt.Fprintln(cmd.ErrOrStderr(), w)
		}
		if manager == "" {
			filtered := make([]pm.PackageUpdate, 0, len(updates))
			skippedMgrs := make(map[string]bool)
			for _, u := range updates {
				m, ok := r.GetManager(u.ManagerName)
				if !ok || !pm.Describe(m).Exact {
					skippedMgrs[u.ManagerName] = true
					continue
				}
				filtered = append(filtered, u)
			}
			if len(skippedMgrs) > 0 {
				var names []string
				for n := range skippedMgrs {
					names = append(names, n)
				}
				sort.Strings(names)
				fmt.Fprintf(cmd.ErrOrStderr(), "Warning: skipping managers without exact version support: %s\n", strings.Join(names, ", "))
			}
			updates = filtered
		}
		allowed, _, err := upgrade.FilterPolicies(updates, excludes, level)
		if err != nil {
			return err
		}
		var unpinned []pm.PackageUpdate
		for _, u := range allowed {
			if c != nil {
				if _, blocked := c.MatchPin(u.ManagerName, u.Id, u.Name, u.AvailableVersion); blocked {
					continue
				}
			}
			unpinned = append(unpinned, u)
		}
		allowed, _, err = policy.filter(cmd, r, unpinned, nil)
		if err != nil {
			return err
		}
		plan, err := application.NewPlanWithOptions(r, c, allowed, excludes, level)
		if err != nil {
			return err
		}
		if output == "" {
			return encodeIndentedJSON(cmd.OutOrStdout(), plan)
		}
		data, err := json.MarshalIndent(plan, "", "  ")
		if err != nil {
			return err
		}
		return config.WriteAtomic(output, append(data, '\n'), 0600)
	}}
	cmd.Flags().StringVarP(&output, "output", "o", "", "Save plan to this file")
	cmd.Flags().StringVarP(&manager, "manager", "m", "", "Limit to one manager")
	cmd.Flags().StringSliceVar(&excludes, "exclude", nil, "Exclude packages matching glob patterns (can be specified multiple times)")
	cmd.Flags().StringVar(&level, "level", "", "Maximum semver update level to allow (major, minor, patch)")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "Per-package-manager timeout (e.g. 30s, 2m)")
	cmd.Flags().BoolVar(&offline, "offline", false, "Disable network access and only use local caches")
	cmd.Flags().BoolVar(&noRefresh, "no-refresh", false, "Skip refreshing package manager repositories/caches before checking")
	policy.bind(cmd, "security-only")
	_ = cmd.RegisterFlagCompletionFunc("manager", completeManagerNames)
	return cmd
}

func newApplyCmd() *cobra.Command {
	var (
		dry, resume, asJSON, offline, noRefresh bool
		timeout                                 time.Duration
	)
	cmd := &cobra.Command{Use: "apply <plan.json>", Short: "Revalidate and execute a reviewed plan", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		data, err := os.ReadFile(args[0])
		if err != nil {
			return err
		}
		r, c, err := getDefaultRegistryAndConfig()
		if err != nil {
			return err
		}
		out := cmd.OutOrStdout()
		logs := out
		if asJSON {
			logs = io.Discard
		}
		configureRegistryIO(r, cmd.InOrStdin(), logs, cmd.ErrOrStderr())
		hydrateCommonDefaults(cmd, c, &timeout, &noRefresh, nil, nil)
		r.SetOffline(offline || isEnvTruthy("PATCHWORK_OFFLINE"))
		if timeout > 0 {
			r.FetchTimeout = timeout
		}
		r.SkipRefresh = dry || noRefresh || r.Offline
		opts := pm.UpgradeOptions{AcceptAgreements: c.ShouldAcceptAgreements()}
		if c.Defaults.TrustRepository != nil {
			opts.TrustRepository = *c.Defaults.TrustRepository
		}
		r.ConfigureOptions(opts)
		plan, err := application.Revalidate(cmd.Context(), r, c, data, resume)
		if err != nil {
			return err
		}
		summary := plan.DryRunSummary()
		if !dry && !plan.IsEmpty() {
			ex := upgrade.NewExecutor(r, logs, cmd.ErrOrStderr())
			ex.Stdin = cmd.InOrStdin()
			ex.Concurrency = 1
			summary = ex.Execute(cmd.Context(), plan)
			_ = os.Remove(config.CachePath())
			if err := recordUpgradeHistory(summary, ""); err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), err)
			}
		}
		if asJSON {
			if err := summary.RenderJSON(out, dry); err != nil {
				return err
			}
		} else if summary.Total == 0 {
			fmt.Fprintln(out, "No remaining targets.")
		} else {
			summary.Render(out)
		}
		if summary.HasFailures() {
			return exitcodes.New(exitcodes.ExitUpgradeFailure, "plan execution failed")
		}
		return nil
	}}
	cmd.Flags().BoolVar(&resume, "resume", false, "Skip targets already at the approved version")
	cmd.Flags().BoolVar(&dry, "dry-run", false, "Only revalidate and preview targets")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON results")
	cmd.Flags().DurationVar(&timeout, "timeout", 0, "Per-package-manager timeout (e.g. 30s, 2m)")
	cmd.Flags().BoolVar(&offline, "offline", false, "Disable network access and only use local caches")
	cmd.Flags().BoolVar(&noRefresh, "no-refresh", false, "Skip refreshing package manager repositories/caches before revalidating")
	return cmd
}

func parseAge(s string) (time.Duration, error) {
	if s == "" {
		return 0, nil
	}
	if strings.HasSuffix(s, "d") {
		d, err := time.ParseDuration(strings.TrimSuffix(s, "d") + "h")
		if err != nil || d <= 0 || d > (1<<63-1)/24 {
			return 0, fmt.Errorf("invalid minimum age %q", s)
		}
		return 24 * d, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid minimum age %q", s)
	}
	return d, nil
}
