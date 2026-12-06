package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/karan-banwasi/patchwork/internal/config"
	"github.com/karan-banwasi/patchwork/internal/history"
	"github.com/spf13/cobra"
)

func completeManagerNames(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	reg, _ := getDefaultRegistry()
	var names []string
	for _, m := range reg.All() {
		if !reg.IsDisabled(m.Name()) {
			names = append(names, m.Name())
		}
	}
	return names, cobra.ShellCompDirectiveNoFileComp
}

func completeLevelNames(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	return []string{"patch", "minor", "major"}, cobra.ShellCompDirectiveNoFileComp
}

// completeAvailablePackageIDs reads strictly from the local update cache (populated by `pw check`)
// so that Tab completion never triggers network requests or mutates package manager state.
func completeAvailablePackageIDs(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	alreadySelected := make(map[string]bool, len(args))
	for _, a := range args {
		alreadySelected[strings.ToLower(a)] = true
	}

	var filterMgr string
	if cmd != nil {
		if mFlag, err := cmd.Flags().GetString("manager"); err == nil && strings.TrimSpace(mFlag) != "" {
			filterMgr = strings.TrimSpace(mFlag)
			if reg, _ := getDefaultRegistry(); reg != nil {
				if m, ok := reg.GetManager(filterMgr); ok {
					filterMgr = m.Name()
				}
			}
		}
	}

	updates, ok := config.LoadUpdateCache(24 * time.Hour)
	if !ok {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	updates, _, _ = filterOutPinned(updates)
	var completions []string
	for _, u := range updates {
		if filterMgr != "" && !strings.EqualFold(u.ManagerName, filterMgr) {
			continue
		}
		if alreadySelected[strings.ToLower(u.Id)] {
			continue
		}
		if toComplete == "" || strings.HasPrefix(strings.ToLower(u.Id), strings.ToLower(toComplete)) {
			completions = append(completions, fmt.Sprintf("%s\t%s (%s -> %s, %s)", u.Id, u.Name, u.Version, u.AvailableVersion, u.ManagerName))
		}
	}
	return completions, cobra.ShellCompDirectiveNoFileComp
}

// completeRollbackPackageIDs reads strictly from local history.jsonl so Tab completion never triggers network I/O.
func completeRollbackPackageIDs(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	alreadySelected := make(map[string]bool, len(args))
	for _, a := range args {
		alreadySelected[strings.ToLower(a)] = true
	}

	var mgrFilter string
	if mgrFlag, err := cmd.Flags().GetString("manager"); err == nil && strings.TrimSpace(mgrFlag) != "" {
		mgrFilter = strings.TrimSpace(mgrFlag)
		if reg, regErr := getDefaultRegistry(); regErr == nil && reg != nil {
			if mgr, exists := reg.GetManager(mgrFilter); exists {
				mgrFilter = mgr.Name()
			}
		}
	}

	entries, err := history.LoadAll()
	if err != nil || len(entries) == 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	seen := make(map[string]bool)
	var completions []string
	for i := len(entries) - 1; i >= 0; i-- {
		for _, item := range entries[i].Items {
			if !strings.EqualFold(item.Status, "Succeeded") || item.ID == "" {
				continue
			}
			if mgrFilter != "" && !strings.EqualFold(item.Manager, mgrFilter) {
				continue
			}
			key := strings.ToLower(item.ID)
			if alreadySelected[key] || seen[key] {
				continue
			}
			if toComplete == "" || strings.HasPrefix(key, strings.ToLower(toComplete)) {
				seen[key] = true
				name := item.Name
				if name == "" {
					name = item.ID
				}
				completions = append(completions, fmt.Sprintf("%s\t%s (%s -> %s, %s)", item.ID, name, item.ToVersion, item.FromVersion, item.Manager))
			}
		}
	}
	return completions, cobra.ShellCompDirectiveNoFileComp
}

// completeRollbackRunIDs reads run IDs from local history.jsonl for `--run` tab completion.
func completeRollbackRunIDs(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	entries, err := history.LoadAll()
	if err != nil || len(entries) == 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}

	var completions []string
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.RunID == "" {
			continue
		}
		if toComplete == "" || strings.HasPrefix(strings.ToLower(e.RunID), strings.ToLower(toComplete)) {
			completions = append(completions, fmt.Sprintf("%s\t%s (%d succeeded)", e.RunID, e.Timestamp.Format(time.RFC3339), e.Succeeded))
		}
	}
	return completions, cobra.ShellCompDirectiveNoFileComp
}

func newCompletionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "completion [powershell|bash|zsh|fish]",
		Short: "Generate shell completion script",
		Long: `Generate shell completion scripts for PowerShell, Bash, Zsh, or Fish.

PowerShell:
  pw completion powershell | Out-String | Invoke-Expression

  # Persist across sessions:
  pw completion powershell >> $PROFILE

Bash:
  source <(pw completion bash)

  # Persist across sessions (Linux):
  pw completion bash | sudo tee /etc/bash_completion.d/pw > /dev/null
  # Persist across sessions (macOS Homebrew):
  pw completion bash > $(brew --prefix)/etc/bash_completion.d/pw

Zsh:
  source <(pw completion zsh)

  # Persist across sessions (add to fpath, then run compinit):
  pw completion zsh > "${fpath[1]}/_pw"

Fish:
  pw completion fish | source

  # Persist across sessions:
  pw completion fish > ~/.config/fish/completions/pw.fish

Note: Package ID completions read strictly from the local cache updated by 'pw check' and upgrade history in 'history.jsonl'.
`,
		DisableFlagsInUseLine: true,
		ValidArgs:             []string{"powershell", "bash", "zsh", "fish"},
		Args:                  cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			root := cmd.Root()
			switch args[0] {
			case "powershell":
				return root.GenPowerShellCompletionWithDesc(out)
			case "bash":
				return root.GenBashCompletionV2(out, true)
			case "zsh":
				return root.GenZshCompletion(out)
			case "fish":
				return root.GenFishCompletion(out, true)
			}
			return fmt.Errorf("unsupported shell %q", args[0])
		},
	}
}
