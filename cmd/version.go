package cmd

import (
	"fmt"
	"runtime"

	"github.com/karan-banwasi/patchwork/internal/upgrade"
	"github.com/spf13/cobra"
)

type versionJSONOutput struct {
	SchemaVersion string `json:"schema_version"`
	Version       string `json:"version"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	GoVersion     string `json:"go_version"`
}

// newVersionCmd returns the version command
func newVersionCmd() *cobra.Command {
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print the version number of Patchwork",
		Long:  `Print full version and build information for Patchwork.`,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if asJSON {
				return encodeIndentedJSON(cmd.OutOrStdout(), versionJSONOutput{
					SchemaVersion: upgrade.CurrentSchemaVersion,
					Version:       version,
					OS:            runtime.GOOS,
					Arch:          runtime.GOARCH,
					GoVersion:     runtime.Version(),
				})
			}
			fmt.Fprintf(cmd.OutOrStdout(), "pw version %s (%s/%s, %s)\n", version, runtime.GOOS, runtime.GOARCH, runtime.Version())
			return nil
		},
	}

	cmd.Flags().BoolVar(&asJSON, "json", false, "Output version and build information as JSON")
	return cmd
}
