package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"unicode"

	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/spf13/cobra"
)

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Manage Patchwork configuration",
		Long:  `View, set, and edit configuration settings for Patchwork, including default flags, disabled package managers, and pinned packages.`,
	}

	cmd.AddCommand(
		newConfigGetCmd(),
		newConfigSetCmd(),
		newConfigUnsetCmd(),
		newConfigListCmd(),
		newConfigEditCmd(),
	)

	return cmd
}

func newConfigGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "get <key>",
		Short:     "Get the value of a configuration key",
		Long:      fmt.Sprintf(`Display the current value for a given configuration setting. Supported keys: %s.`, strings.Join(config.SupportedKeys, ", ")),
		Args:      cobra.ExactArgs(1),
		ValidArgs: config.SupportedKeys,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return fmt.Errorf("failed to load config: %w", err)
			}
			val, err := cfg.Get(args[0])
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if val == nil {
				fmt.Fprintln(out, "<not set>")
				return nil
			}
			switch v := val.(type) {
			case string:
				if v == "" {
					fmt.Fprintln(out, "<not set>")
				} else {
					fmt.Fprintln(out, v)
				}
			case bool:
				fmt.Fprintln(out, v)
			default:
				data, err := json.MarshalIndent(v, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(out, string(data))
			}
			return nil
		},
	}
}

func newConfigSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "set <key> <value>",
		Short:     "Set the value of a configuration key",
		Long:      fmt.Sprintf(`Set a configuration setting persistently. Supported keys: %s.`, strings.Join(config.SettableKeys, ", ")),
		Args:      cobra.ExactArgs(2),
		ValidArgs: config.SettableKeys,
		RunE: func(cmd *cobra.Command, args []string) error {
			unlock, err := config.Lock(cmd.Context())
			if err != nil {
				return err
			}
			defer unlock()
			cfg, err := config.Load()
			if err != nil {
				return fmt.Errorf("failed to load config: %w", err)
			}
			if err := cfg.Set(args[0], args[1]); err != nil {
				return err
			}
			if err := cfg.Save(); err != nil {
				return fmt.Errorf("failed to save config: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Set %s = %s\n", args[0], args[1])
			return nil
		},
	}
}

func newConfigUnsetCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "unset <key>",
		Short:     "Unset a configuration key back to its default",
		Long:      fmt.Sprintf(`Remove a configured setting so it reverts to its built-in default. Supported keys: %s.`, strings.Join(config.SupportedKeys, ", ")),
		Args:      cobra.ExactArgs(1),
		ValidArgs: config.SupportedKeys,
		RunE: func(cmd *cobra.Command, args []string) error {
			unlock, err := config.Lock(cmd.Context())
			if err != nil {
				return err
			}
			defer unlock()
			cfg, err := config.Load()
			if err != nil {
				return fmt.Errorf("failed to load config: %w", err)
			}
			if err := cfg.Unset(args[0]); err != nil {
				return err
			}
			if err := cfg.Save(); err != nil {
				return fmt.Errorf("failed to save config: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Unset %s\n", args[0])
			return nil
		},
	}
}

func newConfigListCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"show"},
		Short:   "Display full configuration",
		Long:    `Display the entire Patchwork configuration formatted as JSON.`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return fmt.Errorf("failed to load config: %w", err)
			}
			data, err := json.MarshalIndent(cfg, "", "  ")
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), string(data))
			return nil
		},
	}
}

func newConfigEditCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "edit",
		Short: "Open configuration file in text editor",
		Long:  `Open the Patchwork configuration file in $EDITOR, $VISUAL, or default system editor.`,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			unlock, err := config.Lock(cmd.Context())
			if err != nil {
				return err
			}
			defer unlock()
			path, err := config.ConfigPath()
			if err != nil {
				return fmt.Errorf("failed to resolve config path: %w", err)
			}
			if _, err := os.Stat(path); os.IsNotExist(err) {
				emptyCfg := &config.Config{}
				if err := emptyCfg.SaveTo(path); err != nil {
					return fmt.Errorf("failed to create config file: %w", err)
				}
			}

			if !isInteractive(cmd.InOrStdin()) {
				return fmt.Errorf("cannot open editor in non-interactive environment (config file is at: %s)", path)
			}

			editor := os.Getenv("EDITOR")
			if strings.TrimSpace(editor) == "" {
				editor = os.Getenv("VISUAL")
			}
			if strings.TrimSpace(editor) == "" {
				if runtime.GOOS == "windows" {
					editor = "notepad"
				} else {
					editor = "nano"
				}
			}

			editorArgs, err := splitCommandArgs(editor)
			if err != nil {
				return fmt.Errorf("invalid editor command %q: %w", editor, err)
			}
			if len(editorArgs) == 0 {
				return fmt.Errorf("editor command cannot be empty")
			}

			cmdArgs := append(editorArgs[1:], path)
			//nolint:gosec // G204,G702: user-configured $EDITOR/$VISUAL intentionally launched on user config path
			editorCmd := exec.CommandContext(cmd.Context(), editorArgs[0], cmdArgs...)
			editorCmd.Stdin = cmd.InOrStdin()
			editorCmd.Stdout = cmd.OutOrStdout()
			editorCmd.Stderr = cmd.ErrOrStderr()

			if err := editorCmd.Run(); err != nil {
				return fmt.Errorf("editor execution failed: %w", err)
			}

			if _, err := config.LoadFrom(path); err != nil {
				return fmt.Errorf("warning: saved configuration file contains invalid JSON: %w", err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Configuration updated successfully.")
			return nil
		},
	}
}

// splitCommandArgs splits a command string (such as $EDITOR with flags, e.g. `code --wait`)
// into executable and arguments while preserving quoted substrings and Windows paths.
func splitCommandArgs(input string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	tokenStarted := false

	runes := []rune(input)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == '\'' && !inDouble:
			inSingle = !inSingle
			tokenStarted = true
		case r == '"' && !inSingle:
			inDouble = !inDouble
			tokenStarted = true
		case inDouble && r == '\\' && i+1 < len(runes) && runes[i+1] == '"':
			cur.WriteRune('"')
			tokenStarted = true
			i++
		case !inSingle && !inDouble && unicode.IsSpace(r):
			if tokenStarted {
				args = append(args, cur.String())
				cur.Reset()
				tokenStarted = false
			}
		default:
			cur.WriteRune(r)
			tokenStarted = true
		}
	}
	if inSingle || inDouble {
		return nil, fmt.Errorf("unterminated quote")
	}
	if tokenStarted {
		args = append(args, cur.String())
	}
	return args, nil
}
