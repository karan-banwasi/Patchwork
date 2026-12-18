## pw audit

Query OSV for known advisories on installed packages

### Synopsis

Send supported installed package names and versions to OSV. Reports unsupported managers and incomplete coverage.

```
pw audit [flags]
```

### Options

```
  -h, --help               help for audit
      --json               Print JSON results
  -m, --manager string     Limit disclosure to one manager
      --offline            Disable network access
      --timeout duration   Per-package-manager timeout (e.g. 30s, 2m)
```

### Options inherited from parent commands

```
      --diagnostics   Log command timing and exit code as JSON to stderr, omitting arguments and output
```

### SEE ALSO

* [pw](pw.md)	 - Patchwork is a CLI tool to manage package updates

