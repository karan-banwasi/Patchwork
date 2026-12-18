## pw upgrade

Upgrade available packages

### Synopsis

Upgrade one or more specific packages by providing their IDs, or upgrade all packages using the --all flag.

```
pw upgrade [package-id...] [flags]
```

### Options

```
      --accept-agreements          Automatically accept winget source and package license agreements (default true)
  -a, --all                        Upgrade all available packages
      --allow-new-security-fixes   Exempt verified fixes from minimum age (queries OSV)
      --by-manager                 Upgrade packages grouped by package manager
      --changelog                  Display changelog/release preview URLs before upgrading
  -j, --concurrency int            Maximum number of package managers to upgrade in parallel (0 = all managers, 1 = serial)
      --dry-run                    Preview packages that would be upgraded without installing
      --exclude strings            Exclude packages matching glob pattern (comma-separated or repeatable)
  -f, --force                      Force upgrade of pinned packages
  -h, --help                       help for upgrade
      --include-pinned             Upgrade packages even if they are pinned
      --json                       Output upgrade results as JSON
      --level string               Maximum semver bump level to upgrade (patch, minor, major)
  -m, --manager string             Target a specific package manager
      --minimum-age string         Minimum release age, e.g. 7d (queries public registries)
      --minimum-free-bytes uint    Require this much free space on the temporary filesystem before upgrades
      --no-refresh                 Skip bucket/repository refresh before checking updates
      --offline                    Disable network access and upgrade using only local caches
      --security-only              Only security updates (uses native metadata or sends package names and versions to OSV)
      --timeout duration           Per-manager timeout when querying updates (0 uses manager defaults)
      --trust-repository           Pass -TrustRepository when updating PowerShell PSResource modules
  -y, --yes                        Skip interactive selection and confirm upgrading all eligible updates
```

### Options inherited from parent commands

```
      --diagnostics   Log command timing and exit code as JSON to stderr, omitting arguments and output
```

### SEE ALSO

* [pw](pw.md)	 - Patchwork is a CLI tool to manage package updates

