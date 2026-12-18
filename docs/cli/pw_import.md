## pw import

Import packages and pins from a machine profile

### Synopsis

Read a Patchfile (or JSON profile) from a file or stdin ('-'), restore configured pins, and install missing packages.

```
pw import [file] [flags]
```

### Options

```
      --accept-agreements         Automatically accept winget source and package license agreements (default true)
      --dry-run                   Preview packages and pins that would be imported without modifying the system
      --exclude-manager strings   Exclude packages from specific package manager(s) during import
  -h, --help                      help for import
      --json                      Output import results as JSON
  -m, --manager strings           Import packages only for specific package manager(s)
      --map-manager strings       Remap package manager names during import (e.g. brew=winget)
      --review                    Inspect mapped package requests, pins and trust settings as JSON without installation
      --skip-existing             Skip packages that are already installed (default true)
      --skip-unavailable          Skip packages whose manager is unavailable or unsupported on this platform instead of failing
      --trust-repository          Pass -TrustRepository when installing PowerShell PSResource modules
```

### Options inherited from parent commands

```
      --diagnostics   Log command timing and exit code as JSON to stderr, omitting arguments and output
```

### SEE ALSO

* [pw](pw.md)	 - Patchwork is a CLI tool to manage package updates

