package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/karan-banwasi/patchwork/internal/profile"
	"github.com/karan-banwasi/patchwork/internal/upgrade"
	"github.com/spf13/cobra"
)

func newDiffCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{Use: "diff <profile>", Short: "Compare requested packages and versions with this machine", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		data, err := os.ReadFile(args[0])
		if err != nil {
			return err
		}
		prof, err := profile.ParsePatchfile(data)
		if err != nil {
			return err
		}
		r, err := getDefaultRegistry()
		if err != nil {
			return err
		}
		type change struct {
			Manager   string `json:"manager"`
			ID        string `json:"id"`
			Installed string `json:"installed"`
			Requested string `json:"requested"`
			Status    string `json:"status"`
		}
		changes := []change{}
		inventories := map[string]map[string]string{}
		for _, pkg := range prof.Packages {
			m, ok := r.GetManager(pkg.Manager)
			if !ok || r.IsDisabled(pkg.Manager) || !m.IsAvailable(cmd.Context()) {
				changes = append(changes, change{pkg.Manager, pkg.ID, "", pkg.Version, "unavailable"})
				continue
			}
			if inventories[m.Name()] == nil {
				list, err := upgrade.Inventory(cmd.Context(), r, m)
				if err != nil {
					return err
				}
				inventories[m.Name()] = list
			}
			v, exists := inventories[m.Name()][strings.ToLower(pkg.ID)]
			if exists && (pkg.Version == "" || pkg.Version == v) {
				continue
			}
			status := "missing"
			if exists {
				status = "different"
			}
			changes = append(changes, change{m.Name(), pkg.ID, v, pkg.Version, status})
		}
		if asJSON {
			return encodeIndentedJSON(cmd.OutOrStdout(), map[string]any{"schema_version": profile.SchemaVersion, "changes": changes})
		}
		for _, c := range changes {
			fmt.Fprintf(cmd.OutOrStdout(), "%-12s %s:%s  %s -> %s\n", c.Status, c.Manager, c.ID, c.Installed, c.Requested)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%d differences\n", len(changes))
		return nil
	}}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print JSON differences")
	return cmd
}
