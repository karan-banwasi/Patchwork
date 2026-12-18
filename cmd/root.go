package cmd

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/exitcodes"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/spf13/cobra"
)

var version = "dev" // overridden by -ldflags

var registryOverride *pm.Registry

// getDefaultRegistryAndConfig loads user config once and returns the active package manager registry,
// the loaded config, and any config load error so callers can fail closed on corrupt configs.
func getDefaultRegistryAndConfig() (*pm.Registry, *config.Config, error) {
	cfg, err := config.Load()
	if registryOverride != nil {
		return registryOverride, cfg, err
	}
	reg := pm.NewRegistry(defaultManagers()...)
	if cfg != nil {
		reg.Settings = cfg.Managers
	}
	if cfg != nil && len(cfg.DisabledManagers) > 0 {
		reg.SetDisabled(cfg.DisabledManagers)
	}
	return reg, cfg, err
}

// getDefaultRegistry initializes the default registry of supported package managers for the current OS.
func getDefaultRegistry() (*pm.Registry, error) {
	reg, _, err := getDefaultRegistryAndConfig()
	return reg, err
}

// resolveManager looks up a package manager by name or alias and optionally validates enabled/availability state.
func resolveManager(ctx context.Context, reg *pm.Registry, name string, checkDisabled, checkAvailable bool) (pm.Manager, error) {
	mgr, exists := reg.GetManager(name)
	if !exists {
		return nil, fmt.Errorf("unknown package manager %q (supported: %s)", name, strings.Join(reg.ManagerNames(), ", "))
	}
	if checkDisabled && reg.IsDisabled(mgr.Name()) {
		return nil, fmt.Errorf("package manager %q is disabled in configuration", name)
	}
	if checkAvailable && !mgr.IsAvailable(ctx) {
		return nil, fmt.Errorf("package manager %q is not installed or available on this system", name)
	}
	return mgr, nil
}

// hydrateCommonDefaults populates unset command flags from config.Defaults.
func hydrateCommonDefaults(cmd *cobra.Command, cfg *config.Config, timeout *time.Duration, noRefresh *bool, level *string, exclude *[]string) {
	if cfg == nil {
		return
	}
	if timeout != nil && !cmd.Flags().Changed("timeout") && cfg.Defaults.Timeout != "" {
		if d, err := time.ParseDuration(cfg.Defaults.Timeout); err == nil {
			*timeout = d
		}
	}
	if noRefresh != nil && !cmd.Flags().Changed("no-refresh") && cfg.Defaults.NoRefresh != nil {
		*noRefresh = *cfg.Defaults.NoRefresh
	}
	if level != nil && !cmd.Flags().Changed("level") && cfg.Defaults.Level != "" {
		*level = cfg.Defaults.Level
	}
	if exclude != nil && !cmd.Flags().Changed("exclude") && len(cfg.Defaults.Exclude) > 0 {
		*exclude = append([]string(nil), cfg.Defaults.Exclude...)
	}
}

// configureRegistryIO attaches the command's standard streams to all managers in the registry.
func configureRegistryIO(reg *pm.Registry, stdin io.Reader, stdout, stderr io.Writer) {
	for _, m := range reg.All() {
		if cfg, ok := m.(pm.IOConfigurable); ok {
			cfg.SetIO(stdin, stdout, stderr)
		}
	}
}

// NewRootCmd returns a newly instantiated root command tree with all subcommands registered.
func NewRootCmd() *cobra.Command {
	var noticeHandle *selfUpdateNoticeHandle

	cmd := &cobra.Command{
		Use:          "pw",
		Version:      version,
		Short:        "Patchwork is a CLI tool to manage package updates",
		Long:         `Patchwork iterates through packages that have available updates and helps manage them across 24 supported package managers: Homebrew, Mac App Store (mas), Winget, Scoop, Chocolatey, PowerShell PSResource, APT, DNF, Pacman, Zypper, Flatpak, Snap, npm Global, pnpm Global, Bun Global, .NET Global Tools, uv Python Tools, pipx Python Apps, Rust Cargo Crates, Rustup Toolchains, RubyGems, mise, asdf, and VS Code Extensions. Automatically detects host platform and queries only relevant managers.`,
		SilenceUsage: true,
		PersistentPreRun: func(c *cobra.Command, args []string) {
			noticeHandle = startPassiveSelfUpdateCheck(c)
		},
		PersistentPostRun: func(c *cobra.Command, args []string) {
			finishPassiveSelfUpdateCheck(c, noticeHandle)
		},
	}

	var diagnostics bool
	cmd.PersistentFlags().BoolVar(&diagnostics, "diagnostics", false, "Log command timing and exit code as JSON to stderr, omitting arguments and output")
	cmd.CompletionOptions.DisableDefaultCmd = true

	cmd.AddCommand(
		newCheckCmd(),
		newDiffCmd(),
		newAuditCmd(),
		newPlanCmd(),
		newApplyCmd(),
		newUpgradeCmd(),
		newCleanupCmd(),
		newDoctorCmd(),
		newConfigCmd(),
		newPinCmd(),
		newUnpinCmd(),
		newPinnedCmd(),
		newHistoryCmd(),
		newRollbackCmd(),
		newExportCmd(),
		newImportCmd(),
		newCompletionCmd(),
		newVersionCmd(),
		newSelfUpdateCmd(),
		newScheduleCmd(),
	)

	// Cancel the background passive update check even if RunE returns an error (Cobra skips PersistentPostRun on error).
	var wrapRunE func(c *cobra.Command)
	wrapRunE = func(c *cobra.Command) {
		if c.RunE != nil {
			orig := c.RunE
			c.RunE = func(target *cobra.Command, args []string) error {
				started := time.Now()
				err := orig(target, args)
				if diagnostics {
					logger := slog.New(slog.NewJSONHandler(target.ErrOrStderr(), nil))
					logger.Info("command completed", "command", target.CommandPath(), "elapsed_ms", time.Since(started).Milliseconds(), "exit_code", exitcodes.Determine(target.Context(), err))
				}
				if err != nil && noticeHandle != nil && noticeHandle.cancel != nil {
					noticeHandle.cancel()
				}
				return err
			}
		}
		for _, sub := range c.Commands() {
			wrapRunE(sub)
		}
	}
	wrapRunE(cmd)

	return cmd
}

// Execute adds all child commands to the root command and sets flags appropriately.
// This is called by main.main().
func Execute() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	cmd := NewRootCmd()
	err := cmd.ExecuteContext(ctx)
	if err != nil || ctx.Err() != nil {
		os.Exit(exitcodes.Determine(ctx, err))
	}
}
