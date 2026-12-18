package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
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
	var output, manager string
	cmd := &cobra.Command{Use: "plan", Short: "Save exact upgrade targets for review", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		r, c, err := getDefaultRegistryAndConfig()
		if err != nil {
			return err
		}
		configureRegistryIO(r, nil, io.Discard, cmd.ErrOrStderr())
		r.SetOffline(isEnvTruthy("PATCHWORK_OFFLINE"))
		hydrateCommonDefaults(cmd, c, &r.FetchTimeout, &r.SkipRefresh, nil, nil)
		if r.Offline {
			r.SkipRefresh = true
		}
		updates, warnings, err := r.FetchUpdates(cmd.Context(), manager)
		if err != nil {
			return err
		}
		for _, w := range warnings {
			fmt.Fprintln(cmd.ErrOrStderr(), w)
		}
		plan, err := application.NewPlan(r, c, updates)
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
	return cmd
}

func newApplyCmd() *cobra.Command {
	var dry, resume, asJSON bool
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
		r.SetOffline(isEnvTruthy("PATCHWORK_OFFLINE"))
		hydrateCommonDefaults(cmd, c, &r.FetchTimeout, &r.SkipRefresh, nil, nil)
		if dry || r.Offline {
			r.SkipRefresh = true
		}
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
