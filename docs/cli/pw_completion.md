## pw completion

Generate shell completion script

### Synopsis

Generate shell completion scripts for PowerShell, Bash, Zsh, or Fish.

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


```
pw completion [powershell|bash|zsh|fish]
```

### Options

```
  -h, --help   help for completion
```

### Options inherited from parent commands

```
      --diagnostics   Log command timing and exit code as JSON to stderr, omitting arguments and output
```

### SEE ALSO

* [pw](pw.md)	 - Patchwork is a CLI tool to manage package updates

