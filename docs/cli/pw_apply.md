## pw apply

Revalidate and execute a reviewed plan

```
pw apply <plan.json> [flags]
```

### Options

```
      --dry-run            Only revalidate and preview targets
  -h, --help               help for apply
      --json               Print JSON results
      --no-refresh         Skip refreshing package manager repositories/caches before revalidating
      --offline            Disable network access and only use local caches
      --resume             Skip targets already at the approved version
      --timeout duration   Per-package-manager timeout (e.g. 30s, 2m)
```

### Options inherited from parent commands

```
      --diagnostics   Log command timing and exit code as JSON to stderr, omitting arguments and output
```

### SEE ALSO

* [pw](pw.md)	 - Patchwork is a CLI tool to manage package updates

