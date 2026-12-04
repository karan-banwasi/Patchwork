package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/spf13/cobra"
)

type doctorRow struct {
	name    string
	status  string
	version string
	path    string
}

// findPWInstallationsOnPath returns all distinct pw.exe / pw binary paths found across PATH entries in order.
func findPWInstallationsOnPath(pathEnv string) []string {
	exeNames := []string{"pw.exe"}
	if runtime.GOOS != "windows" {
		exeNames = []string{"pw", "pw.exe"}
	}
	seen := make(map[string]bool)
	var found []string
	for _, dir := range filepath.SplitList(pathEnv) {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		for _, name := range exeNames {
			candidate := filepath.Join(dir, name)
			info, err := os.Stat(candidate)
			if err != nil || info.IsDir() {
				continue
			}
			if runtime.GOOS != "windows" && info.Mode()&0111 == 0 {
				continue
			}
			clean := filepath.Clean(candidate)
			key := clean
			if runtime.GOOS == "windows" {
				key = strings.ToLower(clean)
			}
			if !seen[key] {
				seen[key] = true
				found = append(found, clean)
			}
		}
	}
	return found
}

const doctorProbeTimeout = 5 * time.Second

func newDoctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "doctor",
		Aliases: []string{"status"},
		Short:   "Show system diagnostics and detected package managers",
		Long:    `Inspect Patchwork's environment, configuration paths, and all supported package managers on your system.`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			reg, cfg, cfgErr := getDefaultRegistryAndConfig()
			if cfgErr != nil {
				return fmt.Errorf("failed to load configuration: %w", cfgErr)
			}

			fmt.Fprintf(out, "Patchwork %s (%s/%s)\n\n", version, runtime.GOOS, runtime.GOARCH)

			cfgPath, _ := config.ConfigPath()
			pinnedCount := 0
			if cfg != nil {
				pinnedCount = len(cfg.PinnedPackages)
			}
			fmt.Fprintf(out, "Configuration:\n")
			fmt.Fprintf(out, "  Config File:     %s\n", cfgPath)
			fmt.Fprintf(out, "  Update Cache:    %s\n", config.CachePath())
			fmt.Fprintf(out, "  Pinned Packages: %d\n", pinnedCount)

			pwPaths := findPWInstallationsOnPath(os.Getenv("PATH"))
			if len(pwPaths) > 0 {
				fmt.Fprintf(out, "  PATH Binaries:   %s\n", strings.Join(pwPaths, ", "))
				if len(pwPaths) > 1 {
					fmt.Fprintf(out, "  Warning: Multiple pw installations found on PATH (%d). %s takes precedence.\n", len(pwPaths), pwPaths[0])
				}
			}
			fmt.Fprintln(out)

			managers := reg.All()
			rows := make([]doctorRow, len(managers))
			var wg sync.WaitGroup
			for i, m := range managers {
				wg.Add(1)
				go func(idx int, mgr pm.Manager) {
					defer wg.Done()
					name := mgr.Name()
					status := "Not Found"
					binPath := "-"
					ver := "-"
					if reg.IsDisabled(name) {
						status = "Disabled (config)"
					} else {
						probeCtx, cancel := context.WithTimeout(cmd.Context(), doctorProbeTimeout)
						avail := mgr.IsAvailable(probeCtx)
						if avail {
							status = "Available"
							if loc, ok := mgr.(pm.Locator); ok {
								if p, err := loc.Path(); err == nil && p != "" {
									binPath = p
								}
								if v, _ := loc.Version(probeCtx); v != "" {
									ver = v
								}
							}
						}
						cancel()
					}
					rows[idx] = doctorRow{
						name:    name,
						status:  status,
						version: ver,
						path:    binPath,
					}
				}(i, m)
			}
			wg.Wait()

			maxName := 7
			maxStatus := 10
			maxVer := 7
			for _, r := range rows {
				if n := utf8.RuneCountInString(r.name); n > maxName {
					maxName = n
				}
				if n := utf8.RuneCountInString(r.status); n > maxStatus {
					maxStatus = n
				}
				if n := utf8.RuneCountInString(r.version); n > maxVer {
					maxVer = n
				}
			}

			fmt.Fprintf(out, "Package Managers:\n")
			hdrFmt := fmt.Sprintf("  %%-%ds   %%-%ds   %%-%ds   %%s\n", maxName, maxStatus, maxVer)
			fmt.Fprintf(out, hdrFmt, "Manager", "Status", "Version", "Executable")
			fmt.Fprintf(out, hdrFmt, strings.Repeat("-", maxName), strings.Repeat("-", maxStatus), strings.Repeat("-", maxVer), "----------")
			for _, r := range rows {
				fmt.Fprintf(out, hdrFmt, r.name, r.status, r.version, r.path)
			}
			return nil
		},
	}
}
