## pw cleanup

Clean up old package versions and download caches

### Synopsis

Remove outdated package versions and prune download caches across supported package managers (Homebrew, APT, DNF, Pacman, Zypper, Flatpak, Scoop, npm, pnpm, Bun, uv, RubyGems, mise) and clear Patchwork's temporary update cache.

```
pw cleanup [flags]
```

### Options

```
  -h, --help             help for cleanup
  -m, --manager string   Clean up a specific package manager
```

### Options inherited from parent commands

```
      --diagnostics   Log command timing and exit code as JSON to stderr, omitting arguments and output
```

### SEE ALSO

* [pw](pw.md)	 - Patchwork is a CLI tool to manage package updates

