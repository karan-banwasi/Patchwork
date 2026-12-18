package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/karan-banwasi/patchwork/internal/application"
	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/disk"
	"github.com/karan-banwasi/patchwork/internal/exitcodes"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/upgrade"
	semver "github.com/karan-banwasi/patchwork/internal/version"
	"github.com/spf13/cobra"
)

type upgradeOptions struct {
	policy           releasePolicy
	all              bool
	json             bool
	manager          string
	byManager        bool
	dryRun           bool
	includePinned    bool
	force            bool
	acceptAgreements bool
	trustRepository  bool
	noRefresh        bool
	offline          bool
	timeout          time.Duration
	exclude          []string
	level            string
	changelog        bool
	yes              bool
	concurrency      int
}

func maybePrintWingetAgreementsNotice(out io.Writer, pkgs []pm.PackageUpdate, acceptAgreements bool) {
	if !acceptAgreements {
		return
	}
	for _, p := range pkgs {
		if strings.EqualFold(p.ManagerName, "winget") {
			fmt.Fprintln(out, "Notice: Automatically accepting Winget package and source agreements (--accept-agreements=true).")
			fmt.Fprintln(out, "        Pass --accept-agreements=false to review agreements manually.")
			return
		}
	}
}

func (opts *upgradeOptions) candidates(cmd *cobra.Command, r *pm.Registry, pkgs []pm.PackageUpdate, ignorePins bool, pinWarnOut io.Writer) ([]pm.PackageUpdate, []upgrade.Result, []upgrade.Result, error) {
	allowed, pinSkipped, err := upgrade.FilterPins(pkgs, ignorePins)
	if err != nil {
		return nil, nil, nil, err
	}
	if pinWarnOut != nil {
		for _, sr := range pinSkipped {
			fmt.Fprintf(pinWarnOut, "Warning: package %q is pinned; skipping (pass --include-pinned or --force to override)\n", sr.Package.Id)
		}
	}
	allowed, policySkipped, err := upgrade.FilterPolicies(allowed, opts.exclude, opts.level)
	if err != nil {
		return nil, nil, nil, err
	}
	allowed, policySkipped, err = opts.policy.filter(cmd, r, allowed, policySkipped)
	return allowed, pinSkipped, policySkipped, err
}

func newUpgradeCmd() *cobra.Command {
	var minimumFree uint64
	opts := upgradeOptions{
		acceptAgreements: true,
	}

	cmd := &cobra.Command{
		Use:               "upgrade [package-id...]",
		Short:             "Upgrade available packages",
		Long:              `Upgrade one or more specific packages by providing their IDs, or upgrade all packages using the --all flag.`,
		ValidArgsFunction: completeAvailablePackageIDs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if opts.json && !opts.all && !opts.yes && len(args) == 0 {
				return exitcodes.New(exitcodes.ExitGeneralError, "--json requires either --all or explicit package IDs (interactive selection is disabled in JSON mode; or pass --yes)")
			}
			if opts.all && len(args) > 0 {
				return fmt.Errorf("--all and a package ID are mutually exclusive")
			}
			if opts.byManager && len(args) > 0 {
				return fmt.Errorf("--by-manager and a package ID are mutually exclusive (cannot specify package IDs when using --by-manager)")
			}

			out := cmd.OutOrStdout()
			errOut := cmd.ErrOrStderr()
			registry, cfg, cfgErr := getDefaultRegistryAndConfig()
			managerOut := out
			if opts.json {
				managerOut = io.Discard
			}
			configureRegistryIO(registry, cmd.InOrStdin(), managerOut, errOut)

			ignorePins := opts.includePinned || opts.force
			if cfgErr != nil {
				if !ignorePins {
					return fmt.Errorf("cannot verify pinned packages: %w (use --include-pinned or --force to bypass)", cfgErr)
				}
				fmt.Fprintf(errOut, "Warning: failed to load configuration: %v\n", cfgErr)
			}

			hydrateCommonDefaults(cmd, cfg, &opts.timeout, &opts.noRefresh, &opts.level, &opts.exclude)
			if cfg != nil {
				if !cmd.Flags().Changed("accept-agreements") {
					if cfg.Defaults.AcceptAgreements != nil {
						opts.acceptAgreements = *cfg.Defaults.AcceptAgreements
					} else if cfg.AcceptAgreements != nil {
						opts.acceptAgreements = *cfg.AcceptAgreements
					}
				}
				if !cmd.Flags().Changed("trust-repository") && cfg.Defaults.TrustRepository != nil {
					opts.trustRepository = *cfg.Defaults.TrustRepository
				}
			}
			if _, err := semver.ParseLevel(opts.level); err != nil {
				return err
			}
			registry.ConfigureOptions(pm.UpgradeOptions{
				AcceptAgreements: opts.acceptAgreements,
				TrustRepository:  opts.trustRepository,
			})
			if opts.offline || isEnvTruthy("PATCHWORK_OFFLINE") {
				opts.noRefresh = true
				registry.SetOffline(true)
			}

			if err := opts.policy.validate(registry.Offline); err != nil {
				return err
			}
			if opts.timeout > 0 {
				registry.FetchTimeout = opts.timeout
			}
			registry.SkipRefresh = opts.noRefresh

			var plan *upgrade.Plan

			if opts.all || (opts.yes && len(args) == 0) {
				var filter []string
				if opts.manager != "" {
					mgr, err := resolveManager(cmd.Context(), registry, opts.manager, true, true)
					if err != nil {
						return err
					}
					filter = append(filter, opts.manager)
					if !opts.json {
						fmt.Fprintf(out, "Fetching available updates for %s...\n", mgr.Name())
					}
				} else {
					if !opts.json {
						fmt.Fprintln(out, "Fetching available updates across package managers...")
					}
				}

				updates, warnings, err := registry.FetchUpdates(cmd.Context(), filter...)
				if err != nil {
					return fmt.Errorf("error fetching updates: %w", err)
				}
				for _, w := range warnings {
					fmt.Fprintf(errOut, "Warning: %v\n", w)
				}

				allowed, pinSkipped, policySkipped, err := opts.candidates(cmd, registry, updates, ignorePins, nil)
				if err != nil {
					return err
				}
				skipped := append(pinSkipped, policySkipped...)
				if len(allowed) == 0 {
					if opts.json {
						emptySummary := upgrade.NewSummary(skipped)
						return emptySummary.RenderJSON(out, opts.dryRun)
					}
					if len(policySkipped) > 0 {
						fmt.Fprintf(out, "No packages to upgrade (%d package(s) skipped by pins or policies).\n", len(skipped))
						upgrade.NewSummary(skipped).Render(out)
					} else if len(skipped) > 0 {
						fmt.Fprintf(out, "No packages to upgrade (%d pinned package(s) skipped).\n", len(skipped))
					} else {
						fmt.Fprintln(out, "All packages are up to date.")
					}
					return nil
				}
				plan = upgrade.NewPlan(registry, allowed, skipped)
			} else if len(args) > 0 {
				if opts.manager != "" {
					mgr, err := resolveManager(cmd.Context(), registry, opts.manager, true, true)
					if err != nil {
						return err
					}
					var pkgs []pm.PackageUpdate
					seenArgs := make(map[string]bool, len(args))
					for _, packageId := range args {
						if err := mgr.ValidateID(packageId); err != nil {
							return err
						}
						key := strings.ToLower(packageId)
						if seenArgs[key] {
							continue
						}
						seenArgs[key] = true
						pkgs = append(pkgs, pm.PackageUpdate{Name: packageId, Id: packageId, ManagerName: mgr.Name()})
					}
					if opts.dryRun {
						registry.SkipRefresh = true
					}
					if err := upgrade.ResolveExplicit(cmd.Context(), registry, mgr, pkgs, errOut); err != nil {
						return err
					}
					allowed, pinSkipped, policySkipped, err := opts.candidates(cmd, registry, pkgs, ignorePins, errOut)
					if err != nil {
						return err
					}
					skipped := append(pinSkipped, policySkipped...)
					if len(allowed) == 0 {
						if opts.json {
							_ = upgrade.NewSummary(skipped).RenderJSON(out, opts.dryRun)
						} else {
							upgrade.NewSummary(skipped).Render(out)
						}
						if len(pinSkipped) > 0 && len(policySkipped) == 0 {
							var pinIDs []string
							for _, r := range pinSkipped {
								pinIDs = append(pinIDs, r.Package.Id)
							}
							return fmt.Errorf("package %q is pinned (use --force or --include-pinned to upgrade)", strings.Join(pinIDs, ", "))
						}
						return nil
					}
					plan = upgrade.NewPlan(registry, allowed, skipped)
				} else {
					if !opts.json {
						fmt.Fprintf(out, "Locating %d package(s) across package managers...\n", len(args))
					}
					updates, warnings, err := registry.FetchUpdates(cmd.Context())
					if err != nil {
						return fmt.Errorf("failed to check available updates: %w", err)
					}
					for _, w := range warnings {
						fmt.Fprintf(errOut, "Warning: %v\n", w)
					}

					var matched []pm.PackageUpdate
					var notFound []string
					matchedKeys := make(map[string]bool)
					seenArgs := make(map[string]bool, len(args))
					for _, packageId := range args {
						argKey := strings.ToLower(packageId)
						if seenArgs[argKey] {
							continue
						}
						seenArgs[argKey] = true
						found := false
						for _, u := range updates {
							if strings.EqualFold(u.Id, packageId) || strings.EqualFold(u.Name, packageId) {
								pkgKey := strings.ToLower(u.ManagerName + ":" + u.Id)
								if !matchedKeys[pkgKey] {
									matchedKeys[pkgKey] = true
									matched = append(matched, u)
								}
								found = true
								break
							}
						}
						if !found {
							notFound = append(notFound, packageId)
						}
					}
					if len(matched) == 0 {
						return fmt.Errorf("no pending update found for package %q across active package managers (use -m <manager> to force an upgrade with a specific manager)", strings.Join(notFound, ", "))
					}

					var notFoundSkipped []upgrade.Result
					for _, nf := range notFound {
						fmt.Fprintf(errOut, "Warning: no pending update found for %q (skipping)\n", nf)
						notFoundSkipped = append(notFoundSkipped, upgrade.Result{
							Package: pm.PackageUpdate{Name: nf, Id: nf, ManagerName: "unknown"},
							Status:  upgrade.StatusSkipped,
						})
					}

					allowed, pinnedSkipped, policySkipped, err := opts.candidates(cmd, registry, matched, ignorePins, errOut)
					if err != nil {
						return err
					}
					allSkipped := append(notFoundSkipped, pinnedSkipped...)
					allSkipped = append(allSkipped, policySkipped...)
					if len(allowed) == 0 {
						if opts.json {
							_ = upgrade.NewSummary(allSkipped).RenderJSON(out, opts.dryRun)
						} else {
							upgrade.NewSummary(allSkipped).Render(out)
						}
						if len(pinnedSkipped) > 0 && len(policySkipped) == 0 {
							var pinIDs []string
							for _, r := range pinnedSkipped {
								pinIDs = append(pinIDs, r.Package.Id)
							}
							return fmt.Errorf("package %q is pinned (use --force or --include-pinned to upgrade)", strings.Join(pinIDs, ", "))
						}
						return nil
					}
					plan = upgrade.NewPlan(registry, allowed, allSkipped)
				}
			} else {
				// Interactive selection mode
				var filter []string
				if opts.manager != "" {
					mgr, err := resolveManager(cmd.Context(), registry, opts.manager, true, true)
					if err != nil {
						return err
					}
					filter = append(filter, opts.manager)
					fmt.Fprintf(out, "Fetching available updates for %s...\n", mgr.Name())
				} else {
					fmt.Fprintln(out, "Fetching available updates...")
				}

				updates, warnings, err := registry.FetchUpdates(cmd.Context(), filter...)
				if err != nil {
					return fmt.Errorf("error fetching updates: %w", err)
				}
				for _, w := range warnings {
					fmt.Fprintf(errOut, "Warning: %v\n", w)
				}

				allowed, pinSkipped, policySkipped, err := opts.candidates(cmd, registry, updates, ignorePins, nil)
				if err != nil {
					return err
				}
				allSkipped := append(pinSkipped, policySkipped...)
				if len(allowed) == 0 {
					if len(policySkipped) > 0 {
						fmt.Fprintf(out, "No updates available (%d package(s) skipped by pins or policies).\n", len(allSkipped))
						upgrade.NewSummary(allSkipped).Render(out)
					} else if len(pinSkipped) > 0 {
						fmt.Fprintf(out, "No updates available (%d pinned package(s) skipped).\n", len(pinSkipped))
					} else {
						fmt.Fprintln(out, "No updates available.")
					}
					return nil
				}

				var selectedPackages []pm.PackageUpdate

				if opts.byManager {
					grouped := make(map[string][]pm.PackageUpdate)
					var groupOrder []string
					for _, pkg := range allowed {
						mgrName := pkg.ManagerName
						if mgrName == "" {
							mgrName = "other"
						}
						if _, exists := grouped[mgrName]; !exists {
							groupOrder = append(groupOrder, mgrName)
						}
						grouped[mgrName] = append(grouped[mgrName], pkg)
					}

					for _, mgrName := range groupOrder {
						pkgs := grouped[mgrName]
						pluralSuffix := "s"
						if len(pkgs) == 1 {
							pluralSuffix = ""
						}
						fmt.Fprintf(out, "\n--- %s (%d available update%s) ---\n", mgrName, len(pkgs), pluralSuffix)

						selected, err := defaultMultiSelector.Select(
							fmt.Sprintf("Select %s packages to upgrade:", mgrName),
							pkgs,
						)
						if err != nil {
							if errors.Is(err, ErrSelectionCanceled) {
								if !opts.json {
									fmt.Fprintln(out, "Selection canceled.")
								}
								return exitcodes.Wrap(exitcodes.ExitCanceled, ErrSelectionCanceled)
							}
							return fmt.Errorf("interactive selection failed: %w", err)
						}
						selectedPackages = append(selectedPackages, selected...)
					}
				} else {
					// Unified interactive selection
					selected, err := defaultMultiSelector.Select(
						"Select packages to upgrade:",
						allowed,
					)
					if err != nil {
						if errors.Is(err, ErrSelectionCanceled) {
							if !opts.json {
								fmt.Fprintln(out, "Selection canceled.")
							}
							return exitcodes.Wrap(exitcodes.ExitCanceled, ErrSelectionCanceled)
						}
						return fmt.Errorf("interactive selection failed: %w", err)
					}
					selectedPackages = selected
				}

				if len(selectedPackages) == 0 {
					if !opts.json {
						fmt.Fprintln(out, "No packages selected. Canceled.")
					}
					return exitcodes.Wrap(exitcodes.ExitCanceled, ErrSelectionCanceled)
				}

				plan = upgrade.NewPlan(registry, selectedPackages, allSkipped)
			}

			if plan == nil || plan.IsEmpty() {
				return nil
			}

			if err := disk.Require(os.TempDir(), minimumFree); err != nil {
				return err
			}
			exactTargets, err := upgrade.ResolveExactTargets(registry, plan.Targets, cfg, opts.level, ignorePins, opts.policy.active())
			if err != nil {
				return err
			}
			plan.ExactTargets = exactTargets
			if !opts.json {
				maybePrintWingetAgreementsNotice(out, plan.Targets, opts.acceptAgreements)
				if opts.changelog {
					upgrade.RenderChangelogPreview(out, plan.Targets)
				}
			}

			if opts.dryRun {
				summary := plan.DryRunSummary()
				if opts.json {
					return summary.RenderJSON(out, true)
				}
				if len(args) > 0 && opts.manager != "" {
					for _, pkg := range plan.Targets {
						fmt.Fprintf(out, "[Dry Run] Would upgrade package %s using %s.\n", pkg.Id, opts.manager)
					}
				} else if len(args) > 0 {
					for _, u := range plan.Targets {
						fmt.Fprintf(out, "[Dry Run] Would upgrade package %s (%s -> %s) using %s.\n", u.Id, u.Version, u.AvailableVersion, u.ManagerName)
					}
				} else if opts.all || opts.yes {
					fmt.Fprintf(out, "[Dry Run] Would upgrade %d package(s):\n", len(plan.Targets))
				} else {
					fmt.Fprintf(out, "\n[Dry Run] Would upgrade %d selected package(s):\n", len(plan.Targets))
				}
				summary.Render(out)
				return nil
			}

			execOut := out
			if opts.json {
				execOut = io.Discard
			} else {
				if opts.all || opts.yes || len(args) > 0 {
					fmt.Fprintf(out, "\nUpgrading %d package(s)...\n", len(plan.Targets))
				} else {
					fmt.Fprintf(out, "\nUpgrading %d packages...\n", len(plan.Targets))
				}
			}
			executor := upgrade.NewExecutor(registry, execOut, errOut)
			executor.Stdin = cmd.InOrStdin()
			executor.Concurrency = opts.concurrency
			summary := executor.Execute(cmd.Context(), plan)
			if summary.Succeeded > 0 || summary.HasFailures() {
				_ = os.Remove(config.CachePath())
			}
			if err := recordUpgradeHistory(summary, opts.manager); err != nil {
				fmt.Fprintf(errOut, "Warning: failed to record upgrade history: %v\n", err)
			}
			if opts.json {
				jsonErr := summary.RenderJSON(out, false)
				if summary.HasFailures() {
					return exitcodes.New(exitcodes.ExitUpgradeFailure, "one or more package upgrades failed")
				}
				return jsonErr
			}
			summary.Render(out)
			if summary.HasFailures() {
				return exitcodes.New(exitcodes.ExitUpgradeFailure, "one or more package upgrades failed")
			}
			return nil
		},
	}

	cmd.Flags().BoolVarP(&opts.all, "all", "a", false, "Upgrade all available packages")
	cmd.Flags().BoolVar(&opts.json, "json", false, "Output upgrade results as JSON")
	cmd.Flags().StringVarP(&opts.manager, "manager", "m", "", "Target a specific package manager")
	cmd.Flags().BoolVar(&opts.byManager, "by-manager", false, "Upgrade packages grouped by package manager")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Preview packages that would be upgraded without installing")
	cmd.Flags().BoolVar(&opts.includePinned, "include-pinned", false, "Upgrade packages even if they are pinned")
	cmd.Flags().BoolVarP(&opts.force, "force", "f", false, "Force upgrade of pinned packages")
	cmd.Flags().BoolVar(&opts.acceptAgreements, "accept-agreements", true, "Automatically accept winget source and package license agreements")
	cmd.Flags().BoolVar(&opts.trustRepository, "trust-repository", false, "Pass -TrustRepository when updating PowerShell PSResource modules")
	cmd.Flags().BoolVar(&opts.noRefresh, "no-refresh", false, "Skip bucket/repository refresh before checking updates")
	cmd.Flags().BoolVar(&opts.offline, "offline", false, "Disable network access and upgrade using only local caches")
	cmd.Flags().DurationVar(&opts.timeout, "timeout", 0, "Per-manager timeout when querying updates (0 uses manager defaults)")
	cmd.Flags().StringSliceVar(&opts.exclude, "exclude", nil, "Exclude packages matching glob pattern (comma-separated or repeatable)")
	cmd.Flags().Uint64Var(&minimumFree, "minimum-free-bytes", 0, "Require this much free space on the temporary filesystem before upgrades")
	opts.policy.bind(cmd, "security-only")
	cmd.Flags().StringVar(&opts.level, "level", "", "Maximum semver bump level to upgrade (patch, minor, major)")
	cmd.Flags().BoolVar(&opts.changelog, "changelog", false, "Display changelog/release preview URLs before upgrading")
	cmd.Flags().BoolVarP(&opts.yes, "yes", "y", false, "Skip interactive selection and confirm upgrading all eligible updates")
	cmd.Flags().IntVarP(&opts.concurrency, "concurrency", "j", 0, "Maximum number of package managers to upgrade in parallel (0 = all managers, 1 = serial)")
	_ = cmd.RegisterFlagCompletionFunc("manager", completeManagerNames)
	_ = cmd.RegisterFlagCompletionFunc("level", completeLevelNames)

	return cmd
}

func recordUpgradeHistory(summary upgrade.Summary, managerFilter string) error {
	return application.RecordRunHistory(summary, managerFilter, "")
}
