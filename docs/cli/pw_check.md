## pw check

Check for available updates

### Synopsis

Iterate through supported package managers and check for available updates without installing them.

```
pw check [flags]
```

### Options

```
      --allow-new-security-fixes   Exempt verified fixes from minimum age (queries OSV)
      --by-manager                 Group updates by package manager
      --changelog                  Display changelog/release preview URLs for available updates
      --exclude strings            Exclude packages matching glob pattern (comma-separated or repeatable)
  -h, --help                       help for check
      --include-pinned             Include pinned packages in the check output
      --json                       Output available updates as JSON
      --level string               Maximum semver bump level to include (patch, minor, major)
  -m, --manager string             Target a specific package manager
      --minimum-age string         Minimum release age, e.g. 7d (queries public registries)
      --no-refresh                 Skip bucket/repository refresh before checking updates
      --offline                    Disable network access and check using only local caches
  -q, --quiet                      Output only tab-separated package IDs and versions
      --security                   Only security updates (uses native metadata or sends package names and versions to OSV)
      --timeout duration           Per-manager timeout when querying updates (0 uses manager defaults)
```

### Options inherited from parent commands

```
      --diagnostics   Log command timing and exit code as JSON to stderr, omitting arguments and output
```

### SEE ALSO

* [pw](pw.md)	 - Patchwork is a CLI tool to manage package updates

