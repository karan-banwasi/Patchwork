# Upgrade safety and recovery

## Review a change before installation

```sh
pw doctor --capabilities
pw plan -m npm -o updates.json
pw apply updates.json --dry-run
pw apply updates.json
pw apply updates.json --resume
```

A saved plan contains the OS, architecture, creation time, manager, source label, package ID, installed version and proposed version. Keep it private. Review the contents before applying it. Patchwork never takes shell commands or download URLs from this file. It checks installed versions, rediscovers candidates, compares sources, and reapplies the current pin, exclusion and level policies. A changed candidate stops execution before installation. Resume skips already installed target versions.

Plans require exact upgrade support. Use a manager filter when an installed manager cannot provide it. An ordinary unconstrained upgrade can use the manager's default upgrade behavior. Exact targets take precedence over unversioned batch operations. A patch or minor limit, an applicable version pin, or a release policy requires an enforceable target. All matching active pins must allow the candidate.

After an upgrade, Patchwork compares the installed version with the request. A mismatch or missing inventory produces a failed result. An installer may already have changed the machine. Inspect the manager before retrying. If the latest successful history entry lacks the previous version, supply a known version with `pw rollback -m MANAGER ID --to VERSION`. Rollback availability depends on the manager and repository.

## Advisory coverage and release age

```sh
pw audit -m npm --json
pw check --security
pw upgrade -m npm --all --security-only --dry-run
pw upgrade -m npm --all --minimum-age 7d --allow-new-security-fixes --dry-run
```

The OSV integration covers direct package records for npm, pnpm, Bun, uv, pipx, Cargo, RubyGems and .NET tools. It sends package identifiers, ecosystems and versions to the [OSV batch API](https://google.github.io/osv.dev/post-v1-querybatch/). Avoid these options for private packages unless disclosure is acceptable. A clean response does not prove safety or cover transitive dependencies. The audit lists unassessed managers. For OSV-based security filtering the installed version must have an advisory and the target must have none. DNF security filtering uses its native security update list instead. Missing coverage excludes a package from security-only upgrades.

The age filter uses npm registry publication times, the most recent PyPI file upload for a release, or crates.io creation times. Unknown ages are skipped. The optional security exception permits recognized fixes regardless of age. These checks require network access. Review stderr for coverage warnings even with JSON output.

## Profiles and trust

```sh
pw export -m npm --lock
pw import Patchfile.lock --review
pw diff Patchfile.lock
pw import Patchfile.lock --dry-run
pw import Patchfile.lock
```

A lock records versions and the originating manager. It cannot authenticate package bytes or preserve a custom registry URL. Configure trusted repositories on the destination first. Importing a profile can run install scripts, prompt for elevation, change versions and restore pins. Review shows the mapped package list, pins, agreement and repository trust settings. Diff compares requested packages only. It never removes additional installed software. Locked imports reject manager remapping and fail if an exact requested change cannot be enforced. An installation failure leaves pins unchanged. Earlier successful installs remain in place.

## Manager settings

Use canonical manager names in the configuration file opened with `pw config edit`. For example, the following settings run Homebrew before npm when both are selected.

```json
{
  "managers": {
    "brew": {"timeout": "3m", "no_refresh": true},
    "npm": {"after": ["brew"], "retries": 2, "timeout": "45s"}
  }
}
```

An explicit or global fetch timeout overrides a manager timeout. Retries apply only to failed discovery with no results, with exponential backoff and a shared timeout. The range is zero to five. Ordering rules serialize affected execution phases. A failed prerequisite blocks its dependents. Cycles and conflicts with deferred upgrades are rejected. The native manager continues to resolve package dependencies.

## Operational limits

- Offline upgrades use the cache-only options of APT, DNF, npm, pnpm, Cargo or uv. Other managers cannot execute offline upgrades. Offline discovery and upgrade support differ. A manager's offline option cannot sandbox arbitrary build scripts. Use OS network controls for isolation.
- `pw upgrade --minimum-free-bytes 1073741824` checks for 1 GiB on the temporary filesystem. It cannot predict installation sizes on other volumes.
- `pw doctor --verbose` includes manager capabilities and local storage checks. On Windows, file mode bits cannot assess ACLs. `--diagnostics` adds a JSON timing and exit-code event to stderr without command arguments or package output. Normal stderr can still contain manager messages.
- `pw history --retain 100` permanently keeps the newest 100 valid runs. Config changes, history writes and self-update use adjacent lock files. The OS releases a lock when a process exits. Do not remove a sidecar while Patchwork is running.
- Linux cron requires an exact interval that divides an hour or a day, or weekly. Use systemd for other durations. Scheduled checks suppress repeated notifications until the available versions change or the list clears.
