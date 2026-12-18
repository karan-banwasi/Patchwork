## pw config unset

Unset a configuration key back to its default

### Synopsis

Remove a configured setting so it reverts to its built-in default. Supported keys: defaults.timeout, defaults.accept_agreements, defaults.trust_repository, defaults.no_refresh, defaults.level, defaults.exclude, defaults.channel, disabled_managers, accept_agreements, pins, pinned_packages.

```
pw config unset <key> [flags]
```

### Options

```
  -h, --help   help for unset
```

### Options inherited from parent commands

```
      --diagnostics   Log command timing and exit code as JSON to stderr, omitting arguments and output
```

### SEE ALSO

* [pw config](pw_config.md)	 - Manage Patchwork configuration

