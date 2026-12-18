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
	"github.com/karan-banwasi/patchwork/internal/history"
	"github.com/karan-banwasi/patchwork/internal/pm"
	"github.com/karan-banwasi/patchwork/internal/schedule"
	"github.com/karan-banwasi/patchwork/internal/upgrade"
	"github.com/spf13/cobra"
)

type doctorRow struct {
	name      string
	status    string
	available bool
	disabled  bool
	version   string
	path      string
}

type doctorConfigJSON struct {
	ConfigFile     string   `json:"config_file"`
	UpdateCache    string   `json:"update_cache"`
	PinnedPackages int      `json:"pinned_packages"`
	PathBinaries   []string `json:"path_binaries,omitempty"`
	Warnings       []string `json:"warnings,omitempty"`
}

type doctorManagerJSON struct {
	Capabilities *pm.Capabilities `json:"capabilities,omitempty"`
	Name         string           `json:"name"`
	Status       string           `json:"status"`
	Available    bool             `json:"available"`
	Disabled     bool             `json:"disabled"`
	Version      string           `json:"version,omitempty"`
	Executable   string           `json:"executable,omitempty"`
}

type doctorJSONOutput struct {
	SchemaVersion string              `json:"schema_version"`
	Version       string              `json:"version"`
	OS            string              `json:"os"`
	Arch          string              `json:"arch"`
	GoVersion     string              `json:"go_version"`
	Config        doctorConfigJSON    `json:"config"`
	Managers      []doctorManagerJSON `json:"managers"`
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
			//nolint:gosec // G703: inspecting user's PATH entries to detect duplicate manager binaries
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
	var asJSON, verbose, permissions, capabilities bool

	cmd := &cobra.Command{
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

			cfgPath, _ := config.ConfigPath()
			cachePath := config.CachePath()
			pinnedCount := 0
			if cfg != nil {
				pinnedCount = len(cfg.PinnedPackages)
			}

			pwPaths := findPWInstallationsOnPath(os.Getenv("PATH"))
			var warnings []string
			if permissions || verbose {
				for _, p := range []string{cfgPath, cachePath, history.HistoryPath(), schedule.StatePath()} {
					if p == "" {
						warnings = append(warnings, "No private storage path available")
						continue
					}
					st, err := os.Lstat(p)
					if os.IsNotExist(err) {
						continue
					}
					if err != nil {
						warnings = append(warnings, err.Error())
						continue
					}
					if !st.Mode().IsRegular() || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
						warnings = append(warnings, fmt.Sprintf("Check permissions on %s (%s)", p, st.Mode()))
					}
				}
			}
			if len(pwPaths) > 1 {
				warnings = append(warnings, fmt.Sprintf("Multiple pw installations found on PATH (%d). %s takes precedence.", len(pwPaths), pwPaths[0]))
			}

			managers := reg.All()
			rows := make([]doctorRow, len(managers))
			var wg sync.WaitGroup
			for i, m := range managers {
				wg.Add(1)
				go func(idx int, mgr pm.Manager) {
					defer wg.Done()
					name := mgr.Name()
					disabled := reg.IsDisabled(name)
					avail := false
					status := "Not Found"
					binPath := "-"
					ver := "-"
					if disabled {
						status = "Disabled (config)"
					} else {
						probeCtx, cancel := context.WithTimeout(cmd.Context(), doctorProbeTimeout)
						avail = mgr.IsAvailable(probeCtx)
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
						name:      name,
						status:    status,
						available: avail,
						disabled:  disabled,
						version:   ver,
						path:      binPath,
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

			if asJSON {
				managers := make([]doctorManagerJSON, 0, len(rows))
				for _, r := range rows {
					item := doctorManagerJSON{
						Name:      r.name,
						Status:    r.status,
						Available: r.available,
						Disabled:  r.disabled,
					}
					if capabilities || verbose {
						m, _ := reg.GetManager(r.name)
						c := pm.Describe(m)
						item.Capabilities = &c
					}
					if r.version != "" && r.version != "-" {
						item.Version = r.version
					}
					if r.path != "" && r.path != "-" {
						item.Executable = r.path
					}
					managers = append(managers, item)
				}
				payload := doctorJSONOutput{
					SchemaVersion: upgrade.CurrentSchemaVersion,
					Version:       version,
					OS:            runtime.GOOS,
					Arch:          runtime.GOARCH,
					GoVersion:     runtime.Version(),
					Config: doctorConfigJSON{
						ConfigFile:     cfgPath,
						UpdateCache:    cachePath,
						PinnedPackages: pinnedCount,
						PathBinaries:   pwPaths,
						Warnings:       warnings,
					},
					Managers: managers,
				}
				return encodeIndentedJSON(out, payload)
			}

			fmt.Fprintf(out, "Patchwork %s (%s/%s)\n\n", version, runtime.GOOS, runtime.GOARCH)
			fmt.Fprintf(out, "Configuration:\n")
			fmt.Fprintf(out, "  Config File:     %s\n", cfgPath)
			fmt.Fprintf(out, "  Update Cache:    %s\n", cachePath)
			fmt.Fprintf(out, "  Pinned Packages: %d\n", pinnedCount)

			if len(pwPaths) > 0 {
				fmt.Fprintf(out, "  PATH Binaries:   %s\n", strings.Join(pwPaths, ", "))
			}
			if permissions || verbose {
				fmt.Fprintln(out, "  Storage permission checks completed.")
			}
			for _, w := range warnings {
				fmt.Fprintf(out, "  Warning: %s\n", w)
			}
			fmt.Fprintln(out)

			fmt.Fprintf(out, "Package Managers:\n")
			hdrFmt := fmt.Sprintf("  %%-%ds   %%-%ds   %%-%ds   %%s\n", maxName, maxStatus, maxVer)
			fmt.Fprintf(out, hdrFmt, "Manager", "Status", "Version", "Executable")
			fmt.Fprintf(out, hdrFmt, strings.Repeat("-", maxName), strings.Repeat("-", maxStatus), strings.Repeat("-", maxVer), "----------")
			for _, r := range rows {
				fmt.Fprintf(out, hdrFmt, r.name, r.status, r.version, r.path)
				if capabilities || verbose {
					m, _ := reg.GetManager(r.name)
					fmt.Fprintf(out, "    %s\n", pm.Describe(m))
				}
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&verbose, "verbose", false, "Show capabilities and storage permission checks")
	cmd.Flags().BoolVar(&permissions, "permissions", false, "Check storage file permissions")
	cmd.Flags().BoolVar(&capabilities, "capabilities", false, "Show manager capabilities")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output diagnostics as JSON")
	return cmd
}
