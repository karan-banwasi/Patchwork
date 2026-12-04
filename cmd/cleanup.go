package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/spf13/cobra"
)

type cleanupOptions struct {
	manager string
}

func newCleanupCmd() *cobra.Command {
	var opts cleanupOptions

	cmd := &cobra.Command{
		Use:     "cleanup",
		Aliases: []string{"clean"},
		Short:   "Clean up old package versions and download caches",
		Long:    `Remove outdated package versions and prune download caches across supported package managers (Homebrew, APT, DNF, Pacman, Zypper, Flatpak, Scoop, npm, pnpm, Bun, uv, RubyGems, mise) and clear Patchwork's temporary update cache.`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			errOut := cmd.ErrOrStderr()
			reg, cfgErr := getDefaultRegistry()
			if cfgErr != nil {
				return fmt.Errorf("failed to load configuration: %w", cfgErr)
			}

			var managers []pm.Manager
			if opts.manager != "" {
				mgr, err := resolveManager(cmd.Context(), reg, opts.manager, true, true)
				if err != nil {
					return err
				}
				managers = []pm.Manager{mgr}
			} else {
				for _, m := range reg.All() {
					if !reg.IsDisabled(m.Name()) {
						managers = append(managers, m)
					}
				}
			}

			// Remove Patchwork's temporary completion cache only after validating -m.
			_ = os.Remove(config.CachePath())

			ranAny := false
			var cleanupErrs []error
			for _, mgr := range managers {
				if err := cmd.Context().Err(); err != nil {
					return err
				}
				cleaner, ok := mgr.(pm.Cleaner)
				if !ok || !mgr.IsAvailable(cmd.Context()) {
					continue
				}
				ranAny = true
				if err := cleaner.Cleanup(cmd.Context(), out, errOut); err != nil {
					fmt.Fprintf(errOut, "Warning: cleanup for %s encountered an error: %v\n", mgr.Name(), err)
					cleanupErrs = append(cleanupErrs, fmt.Errorf("[%s] %w", mgr.Name(), err))
				}
			}
			if len(cleanupErrs) > 0 {
				return errors.Join(cleanupErrs...)
			}

			if !ranAny {
				if opts.manager != "" {
					fmt.Fprintf(out, "No cache cleanup action required or available for %s.\n", opts.manager)
				} else {
					fmt.Fprintln(out, "Cleared Patchwork update cache.")
				}
			} else {
				fmt.Fprintln(out, "\nCleanup complete.")
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&opts.manager, "manager", "m", "", "Clean up a specific package manager")
	_ = cmd.RegisterFlagCompletionFunc("manager", completeManagerNames)

	return cmd
}
