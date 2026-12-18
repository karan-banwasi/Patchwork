## pw plan

Save exact upgrade targets for review

```
pw plan [flags]
```

### Options

```
      --allow-new-security-fixes   Exempt verified fixes from minimum age (queries OSV)
      --exclude strings            Exclude packages matching glob patterns (can be specified multiple times)
  -h, --help                       help for plan
      --level string               Maximum semver update level to allow (major, minor, patch)
  -m, --manager string             Limit to one manager
      --minimum-age string         Minimum release age, e.g. 7d (queries public registries)
      --no-refresh                 Skip refreshing package manager repositories/caches before checking
      --offline                    Disable network access and only use local caches
  -o, --output string              Save plan to this file
      --security-only              Only security updates (uses native metadata or sends package names and versions to OSV)
      --timeout duration           Per-package-manager timeout (e.g. 30s, 2m)
```

### Options inherited from parent commands

```
      --diagnostics   Log command timing and exit code as JSON to stderr, omitting arguments and output
```

### SEE ALSO

* [pw](pw.md)	 - Patchwork is a CLI tool to manage package updates

