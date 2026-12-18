package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/karan-banwasi/patchwork/internal/application"
	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/exitcodes"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/profile"
	"github.com/karan-banwasi/patchwork/internal/upgrade"
	pmversion "github.com/karan-banwasi/patchwork/internal/version"
	"github.com/spf13/cobra"
)

type importOptions struct {
	managers         []string
	excludeManagers  []string
	mapManagers      []string
	skipUnavailable  bool
	dryRun           bool
	skipExisting     bool
	json             bool
	acceptAgreements bool
	trustRepository  bool
}

type importResultItem struct {
	Manager string `json:"manager"`
	ID      string `json:"id"`
	Version string `json:"version,omitempty"`
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
}

type importJSONSummary struct {
	Total     int `json:"total"`
	Installed int `json:"installed"`
	Skipped   int `json:"skipped"`
	Failed    int `json:"failed"`
	DryRun    int `json:"would_install,omitempty"`
}

type importJSONOutput struct {
	SchemaVersion string             `json:"schema_version"`
	DryRun        bool               `json:"dry_run"`
	Results       []importResultItem `json:"results"`
	PinsRestored  int                `json:"pins_restored"`
	Summary       importJSONSummary  `json:"summary"`
}

func newImportCmd() *cobra.Command {
	var review bool
	opts := importOptions{
		skipExisting:     true,
		acceptAgreements: true,
	}

	cmd := &cobra.Command{
		Use:   "import [file]",
		Short: "Import packages and pins from a machine profile",
		Long:  `Read a Patchfile (or JSON profile) from a file or stdin ('-'), restore configured pins, and install missing packages.`,
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			errOut := cmd.ErrOrStderr()

			inputPath := "Patchfile"
			if len(args) > 0 {
				inputPath = args[0]
			}

			var (
				rawData []byte
				readErr error
			)
			if inputPath == "-" {
				rawData, readErr = io.ReadAll(cmd.InOrStdin())
			} else {
				rawData, readErr = os.ReadFile(inputPath)
			}
			if readErr != nil {
				return fmt.Errorf("failed to read profile %q: %w", inputPath, readErr)
			}

			prof, err := profile.ParsePatchfile(rawData)
			if err != nil {
				return fmt.Errorf("failed to parse profile %q: %w", inputPath, err)
			}

			registry, cfg, cfgErr := getDefaultRegistryAndConfig()
			if cfgErr != nil {
				return fmt.Errorf("failed to load configuration: %w", cfgErr)
			}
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

			execOut := out
			if opts.json {
				execOut = io.Discard
			}
			configureRegistryIO(registry, cmd.InOrStdin(), execOut, errOut)
			registry.ConfigureOptions(pm.UpgradeOptions{
				AcceptAgreements: opts.acceptAgreements,
				TrustRepository:  opts.trustRepository,
			})

			resolveMgrName := func(raw string) string {
				if m, ok := registry.GetManager(raw); ok {
					return strings.ToLower(m.Name())
				}
				return strings.ToLower(strings.TrimSpace(raw))
			}

			if prof.Locked && len(opts.mapManagers) > 0 {
				return fmt.Errorf("cannot remap managers in a locked profile")
			}
			mgrMap, err := parseManagerMappings(opts.mapManagers, resolveMgrName)
			if err != nil {
				return err
			}

			includeSet := make(map[string]bool)
			for _, rawMgr := range opts.managers {
				trimmed := strings.TrimSpace(rawMgr)
				if trimmed == "" {
					continue
				}
				if !opts.skipUnavailable {
					mgr, err := resolveManager(ctx, registry, trimmed, true, true)
					if err != nil {
						return err
					}
					includeSet[strings.ToLower(mgr.Name())] = true
				} else {
					includeSet[resolveMgrName(trimmed)] = true
				}
			}

			excludeSet := make(map[string]bool)
			for _, rawMgr := range opts.excludeManagers {
				trimmed := strings.TrimSpace(rawMgr)
				if trimmed == "" {
					continue
				}
				excludeSet[resolveMgrName(trimmed)] = true
			}

			applyMapping := func(raw string) string {
				canon := resolveMgrName(raw)
				if mapped, ok := mgrMap[canon]; ok {
					return mapped
				}
				return canon
			}

			packages := make([]profile.ProfilePackage, 0, len(prof.Packages))
			for _, pkg := range prof.Packages {
				effMgr := applyMapping(pkg.Manager)
				if len(includeSet) > 0 && !includeSet[effMgr] {
					continue
				}
				if excludeSet[effMgr] {
					continue
				}
				pkg.Manager = effMgr
				packages = append(packages, pkg)
			}

			pins := make([]config.PinEntry, 0, len(prof.Pins))
			for _, pin := range prof.Pins {
				if pin.Manager != "" {
					effMgr := applyMapping(pin.Manager)
					if len(includeSet) > 0 && !includeSet[effMgr] {
						continue
					}
					if excludeSet[effMgr] {
						continue
					}
					pin.Manager = effMgr
				}
				pins = append(pins, pin)
			}

			if review {
				return encodeIndentedJSON(out, map[string]any{"schema_version": upgrade.CurrentSchemaVersion, "packages": packages, "pins": pins, "locked": prof.Locked, "accept_agreements": opts.acceptAgreements, "trust_repository": opts.trustRepository})
			}
			if !opts.dryRun && isEnvTruthy("PATCHWORK_OFFLINE") && len(packages) > 0 {
				return fmt.Errorf("profile installation is unavailable offline")
			}
			if prof.Locked {
				opts.skipExisting = true
			}
			// Preload installed packages per needed manager when --skip-existing is enabled.
			installedByMgr := make(map[string]map[string]string)
			if opts.skipExisting {
				checkedMgrs := make(map[string]bool)
				for _, pkg := range packages {
					if err := ctx.Err(); err != nil {
						return err
					}
					mgr, exists := registry.GetManager(pkg.Manager)
					if !exists {
						continue
					}
					canon := strings.ToLower(mgr.Name())
					if checkedMgrs[canon] {
						continue
					}
					checkedMgrs[canon] = true
					if registry.IsDisabled(mgr.Name()) || !mgr.IsAvailable(ctx) {
						continue
					}
					lister, ok := mgr.(pm.Lister)
					if !ok {
						continue
					}
					cctx, cancel := context.WithTimeout(ctx, registry.ManagerTimeout(mgr))
					installed, listErr := lister.ListInstalled(cctx)
					cancel()
					if listErr != nil {
						if prof.Locked {
							return listErr
						}
						if !opts.json {
							fmt.Fprintf(errOut, "Warning: [%s] failed to list installed packages for --skip-existing: %v\n", mgr.Name(), listErr)
						}
						continue
					}
					idSet := make(map[string]string, len(installed))
					for _, inst := range installed {
						idSet[strings.ToLower(inst.ID)] = inst.Version
					}
					installedByMgr[canon] = idSet
				}
			}

			if prof.Locked {
				seen := map[string]bool{}
				for _, p := range packages {
					key := p.Manager + ":" + strings.ToLower(p.ID)
					if seen[key] {
						return fmt.Errorf("duplicate locked package %s", key)
					}
					seen[key] = true
					if application.UnknownVersion(p.Version) {
						return fmt.Errorf("invalid locked version for %s", key)
					}
					m, ok := registry.GetManager(p.Manager)
					canon := p.Manager
					if ok {
						canon = strings.ToLower(m.Name())
					}
					if !ok || registry.IsDisabled(m.Name()) || installedByMgr[canon] == nil {
						return fmt.Errorf("cannot verify locked manager %s", p.Manager)
					}
					if err := m.ValidateID(p.ID); err != nil {
						return err
					}
					installed, exists := installedByMgr[canon][strings.ToLower(p.ID)]
					if !exists {
						if _, ok := m.(pm.Installer); !ok || !pm.Describe(m).Exact {
							return fmt.Errorf("cannot enforce locked version for %s:%s", p.Manager, p.ID)
						}
					} else if installed != p.Version {
						cmp := pmversion.Compare(m.Name(), installed, p.Version)
						switch {
						case cmp < 0:
							if _, ok := m.(pm.VersionedUpgrader); !ok {
								return fmt.Errorf("cannot enforce locked upgrade for %s:%s", p.Manager, p.ID)
							}
						case cmp > 0:
							if _, ok := m.(pm.Rollbackable); !ok {
								return fmt.Errorf("cannot enforce locked downgrade for %s:%s", p.Manager, p.ID)
							}
						default:
							_, isExactUp := m.(pm.VersionedUpgrader)
							_, isRollback := m.(pm.Rollbackable)
							_, isInst := m.(pm.Installer)
							if !isExactUp && !isRollback && !(isInst && pm.Describe(m).Exact) {
								return fmt.Errorf("cannot enforce locked version for %s:%s", p.Manager, p.ID)
							}
						}
					}
				}
			}
			var (
				results        = make([]importResultItem, 0, len(packages))
				installedCount int
				skippedCount   int
				failedCount    int
				dryRunCount    int
			)

			for _, pkg := range packages {
				if err := ctx.Err(); err != nil {
					return err
				}
				mgr, exists := registry.GetManager(pkg.Manager)
				if !exists {
					msg := fmt.Sprintf("unknown package manager %q", pkg.Manager)
					if opts.skipUnavailable || opts.dryRun {
						skippedCount++
						results = append(results, importResultItem{
							Manager: pkg.Manager,
							ID:      pkg.ID,
							Version: pkg.Version,
							Status:  "skipped",
							Error:   msg,
						})
					} else {
						failedCount++
						results = append(results, importResultItem{
							Manager: pkg.Manager,
							ID:      pkg.ID,
							Version: pkg.Version,
							Status:  "failed",
							Error:   msg,
						})
					}
					continue
				}

				canonName := mgr.Name()
				if registry.IsDisabled(canonName) {
					msg := fmt.Sprintf("package manager %q is disabled in configuration", canonName)
					if opts.skipUnavailable {
						skippedCount++
						results = append(results, importResultItem{
							Manager: canonName,
							ID:      pkg.ID,
							Version: pkg.Version,
							Status:  "skipped",
							Error:   msg,
						})
					} else {
						failedCount++
						results = append(results, importResultItem{
							Manager: canonName,
							ID:      pkg.ID,
							Version: pkg.Version,
							Status:  "failed",
							Error:   msg,
						})
					}
					continue
				}
				if !mgr.IsAvailable(ctx) {
					msg := fmt.Sprintf("package manager %q is not installed or available on this system", canonName)
					if opts.skipUnavailable || opts.dryRun {
						skippedCount++
						results = append(results, importResultItem{
							Manager: canonName,
							ID:      pkg.ID,
							Version: pkg.Version,
							Status:  "skipped",
							Error:   msg,
						})
					} else {
						failedCount++
						results = append(results, importResultItem{
							Manager: canonName,
							ID:      pkg.ID,
							Version: pkg.Version,
							Status:  "failed",
							Error:   msg,
						})
					}
					continue
				}

				installedVer, isInstalled := installedByMgr[strings.ToLower(canonName)][strings.ToLower(pkg.ID)]
				if opts.skipExisting && isInstalled && (!prof.Locked || installedVer == pkg.Version) {
					skippedCount++
					results = append(results, importResultItem{
						Manager: canonName,
						ID:      pkg.ID,
						Version: pkg.Version,
						Status:  "skipped",
					})
					continue
				}

				var (
					action func() error
					verb   = "Installing"
				)
				if prof.Locked && isInstalled && installedVer != pkg.Version {
					cmp := pmversion.Compare(canonName, installedVer, pkg.Version)
					if cmp < 0 {
						if up, ok := mgr.(pm.VersionedUpgrader); ok {
							verb = "Upgrading"
							action = func() error { return up.UpgradeTo(ctx, pkg.ID, pkg.Version) }
						}
					} else if cmp > 0 {
						if rb, ok := mgr.(pm.Rollbackable); ok {
							verb = "Rolling back"
							action = func() error { return rb.RollbackPackage(ctx, pkg.ID, pkg.Version) }
						}
					} else {
						if up, ok := mgr.(pm.VersionedUpgrader); ok {
							verb = "Upgrading"
							action = func() error { return up.UpgradeTo(ctx, pkg.ID, pkg.Version) }
						} else if rb, ok := mgr.(pm.Rollbackable); ok {
							verb = "Rolling back"
							action = func() error { return rb.RollbackPackage(ctx, pkg.ID, pkg.Version) }
						}
					}
				}
				if action == nil {
					installer, ok := mgr.(pm.Installer)
					if !ok {
						failedCount++
						results = append(results, importResultItem{
							Manager: canonName,
							ID:      pkg.ID,
							Version: pkg.Version,
							Status:  "failed",
							Error:   fmt.Sprintf("package manager %q does not support installing packages", canonName),
						})
						continue
					}
					action = func() error { return installer.InstallPackage(ctx, pkg.ID, pkg.Version) }
				}

				if opts.dryRun {
					dryRunCount++
					results = append(results, importResultItem{
						Manager: canonName,
						ID:      pkg.ID,
						Version: pkg.Version,
						Status:  "would_install",
					})
					continue
				}

				if !opts.json {
					if pkg.Version != "" {
						fmt.Fprintf(out, "%s %s (%s) via %s...\n", verb, pkg.ID, pkg.Version, canonName)
					} else {
						fmt.Fprintf(out, "%s %s via %s...\n", verb, pkg.ID, canonName)
					}
				}

				installErr := action()
				if installErr == nil && prof.Locked {
					versions, err := upgrade.VerifyInventory(ctx, registry, mgr, []pm.PackageUpdate{{
						Id:               pkg.ID,
						Name:             pkg.ID,
						ManagerName:      canonName,
						AvailableVersion: pkg.Version,
					}})
					if err != nil {
						installErr = err
					} else if versions[strings.ToLower(pkg.ID)] != pkg.Version {
						installErr = fmt.Errorf("locked version %s was not installed (got %q)", pkg.Version, versions[strings.ToLower(pkg.ID)])
					}
				}
				if err := installErr; err != nil {
					failedCount++
					results = append(results, importResultItem{
						Manager: canonName,
						ID:      pkg.ID,
						Version: pkg.Version,
						Status:  "failed",
						Error:   err.Error(),
					})
					continue
				}

				installedCount++
				results = append(results, importResultItem{
					Manager: canonName,
					ID:      pkg.ID,
					Version: pkg.Version,
					Status:  "installed",
				})
			}

			pinsRestored := 0
			if failedCount == 0 && len(pins) > 0 {
				if !opts.dryRun {
					unlock, err := config.Lock(cmd.Context())
					if err != nil {
						return err
					}
					defer unlock()
				}
				cfg, err := config.Load()
				if err != nil {
					return err
				}
				pinsRestored = application.MergePins(cfg, pins)
				if !opts.dryRun && pinsRestored > 0 {
					if err := cfg.Save(); err != nil {
						return fmt.Errorf("save restored pins: %w", err)
					}
				}
			} else if failedCount > 0 && len(pins) > 0 {
				fmt.Fprintln(errOut, "Pins unchanged because package installation failed.")
			}
			if opts.json {
				payload := importJSONOutput{
					SchemaVersion: upgrade.CurrentSchemaVersion,
					DryRun:        opts.dryRun,
					Results:       results,
					PinsRestored:  pinsRestored,
					Summary: importJSONSummary{
						Total:     len(results),
						Installed: installedCount,
						Skipped:   skippedCount,
						Failed:    failedCount,
						DryRun:    dryRunCount,
					},
				}
				if err := encodeIndentedJSON(out, payload); err != nil {
					return err
				}
			} else {
				renderImportSummary(out, results, pinsRestored, opts.dryRun, installedCount, skippedCount, failedCount, dryRunCount)
			}

			if failedCount > 0 {
				return exitcodes.New(exitcodes.ExitUpgradeFailure, fmt.Sprintf("%d package(s) failed to install", failedCount))
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&review, "review", false, "Inspect mapped package requests, pins and trust settings as JSON without installation")
	cmd.Flags().StringSliceVarP(&opts.managers, "manager", "m", nil, "Import packages only for specific package manager(s)")
	cmd.Flags().StringSliceVar(&opts.excludeManagers, "exclude-manager", nil, "Exclude packages from specific package manager(s) during import")
	cmd.Flags().StringSliceVar(&opts.mapManagers, "map-manager", nil, "Remap package manager names during import (e.g. brew=winget)")
	cmd.Flags().BoolVar(&opts.skipUnavailable, "skip-unavailable", false, "Skip packages whose manager is unavailable or unsupported on this platform instead of failing")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Preview packages and pins that would be imported without modifying the system")
	cmd.Flags().BoolVar(&opts.skipExisting, "skip-existing", true, "Skip packages that are already installed")
	cmd.Flags().BoolVar(&opts.json, "json", false, "Output import results as JSON")
	cmd.Flags().BoolVar(&opts.acceptAgreements, "accept-agreements", true, "Automatically accept winget source and package license agreements")
	cmd.Flags().BoolVar(&opts.trustRepository, "trust-repository", false, "Pass -TrustRepository when installing PowerShell PSResource modules")
	_ = cmd.RegisterFlagCompletionFunc("manager", completeManagerNames)
	_ = cmd.RegisterFlagCompletionFunc("exclude-manager", completeManagerNames)

	return cmd
}

func parseManagerMappings(mappings []string, resolve func(string) string) (map[string]string, error) {
	if len(mappings) == 0 {
		return nil, nil
	}
	res := make(map[string]string, len(mappings))
	for _, raw := range mappings {
		fromRaw, toRaw, ok := strings.Cut(raw, "=")
		from := strings.TrimSpace(fromRaw)
		to := strings.TrimSpace(toRaw)
		if !ok || from == "" || to == "" {
			return nil, fmt.Errorf("invalid --map-manager mapping %q (expected <from>=<to>)", raw)
		}
		res[resolve(from)] = resolve(to)
	}
	return res, nil
}

func renderImportSummary(out io.Writer, results []importResultItem, pinsRestored int, dryRun bool, installed, skipped, failed, wouldInstall int) {
	if len(results) == 0 && pinsRestored == 0 {
		fmt.Fprintln(out, "Profile contains no packages or pins to import.")
		return
	}

	if len(results) > 0 {
		maxMgr := len("Manager")
		maxID := len("Package ID")
		maxVer := len("Version")
		maxStatus := len("Status")

		for _, r := range results {
			if n := utf8.RuneCountInString(r.Manager); n > maxMgr {
				maxMgr = n
			}
			if n := utf8.RuneCountInString(r.ID); n > maxID {
				maxID = n
			}
			ver := r.Version
			if ver == "" {
				ver = "latest"
			}
			if n := utf8.RuneCountInString(ver); n > maxVer {
				maxVer = n
			}
			if n := utf8.RuneCountInString(r.Status); n > maxStatus {
				maxStatus = n
			}
		}

		if dryRun {
			fmt.Fprintln(out, "\n=== Import Dry-Run Summary ===")
		} else {
			fmt.Fprintln(out, "\n=== Import Summary ===")
		}

		rowFmt := fmt.Sprintf("  %%-%ds   %%-%ds   %%-%ds   %%-%ds   %%s\n", maxMgr, maxID, maxVer, maxStatus)
		fmt.Fprintf(out, rowFmt, "Manager", "Package ID", "Version", "Status", "Details")
		fmt.Fprintf(out, rowFmt, strings.Repeat("-", maxMgr), strings.Repeat("-", maxID), strings.Repeat("-", maxVer), strings.Repeat("-", maxStatus), "-------")
		for _, r := range results {
			ver := r.Version
			if ver == "" {
				ver = "latest"
			}
			details := r.Error
			if details == "" {
				details = "-"
			}
			fmt.Fprintf(out, rowFmt, r.Manager, r.ID, ver, r.Status, details)
		}
	}

	if dryRun {
		fmt.Fprintf(out, "\nTotal: %d | Would install: %d | Skipped: %d | Failed: %d | Pins to restore: %d\n",
			len(results), wouldInstall, skipped, failed, pinsRestored)
	} else {
		fmt.Fprintf(out, "\nTotal: %d | Installed: %d | Skipped: %d | Failed: %d | Pins restored: %d\n",
			len(results), installed, skipped, failed, pinsRestored)
	}
}
