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

Plans require exact upgrade support (`VersionedUpgrader`). Unscoped `pw plan` skips managers without exact version support (with a stderr warning), while `pw plan -m MANAGER` fails if that manager cannot enforce exact targets. An ordinary unconstrained upgrade can use the manager's bulk/default upgrade behavior, whereas `--level patch`/`minor`, an applicable version pin, a release policy (`--security-only`, `--minimum-age`), or `pw apply` enforces exact target versions (`UpgradeTo`) and takes precedence over batch operations. All matching active pins must allow the candidate.

After an upgrade, Patchwork compares the installed version with the request. Exact targets must match the reported version string, including build metadata. A mismatch, missing inventory entry, or unknown installed version produces a failed result. An installer may already have changed the machine. Inspect the manager before retrying. If the latest successful history entry lacks the previous version, supply a known version with `pw rollback -m MANAGER ID --to VERSION`. Rollback availability depends on the manager and repository.

## Advisory coverage and release age

```sh
pw audit -m npm --json
pw check --security
pw upgrade -m npm --all --security-only --dry-run
pw upgrade -m npm --all --minimum-age 7d --allow-new-security-fixes --dry-run
```

The OSV integration covers direct package records for npm, pnpm, Bun, uv, pipx, Cargo, RubyGems and .NET tools, preserving package identifier casing when querying the [OSV batch API](https://google.github.io/osv.dev/post-v1-querybatch/). `pw audit` also reports findings from managers implementing native `SecurityProvider` advisories (such as DNF) and supports `--offline` and `--timeout`. Avoid these options for private packages unless disclosure is acceptable. A clean response does not prove safety or cover transitive dependencies. The audit lists unassessed managers. For OSV-based security filtering the installed version must have an advisory and the target must have none. DNF security filtering uses its native security update list (matching candidates at or above the advisory fix version) instead. Missing coverage excludes a package from security-only upgrades.

The age filter uses npm registry publication times, the most recent PyPI file upload for a release, or crates.io creation times. Unknown ages are skipped. The optional security exception permits recognized fixes regardless of age. These checks require network access. Review stderr for coverage warnings even with JSON output.

## Profiles and trust

```sh
pw export -m npm --lock
pw import Patchfile.lock --review
pw diff Patchfile.lock
pw import Patchfile.lock --dry-run
pw import Patchfile.lock
```

A lock (`pw export --lock`) records versions and the originating manager for managers supporting exact version enforcement (unscoped `--lock` skips other managers with a warning; `-m` on an unsupported manager fails). It cannot authenticate package bytes or preserve a custom registry URL. Configure trusted repositories on the destination first. Importing a profile can run install scripts, prompt for elevation, change versions and restore pins; locked imports dispatch missing installs (`InstallPackage`), upgrades (`UpgradeTo`), and downgrades (`RollbackPackage`), and verify the resulting version. Review shows the mapped package list, pins, agreement and repository trust settings. Diff compares requested packages only (reporting `"unavailable"` for absent managers and `"unverifiable"` for managers without inventory lookup); it never removes additional installed software. Locked imports reject manager remapping and fail if an exact requested change cannot be enforced. An installation failure leaves pins unchanged. Earlier successful installs remain in place.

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

## Manager capability matrix

This matrix reflects the static capabilities exposed by each driver (regenerate with `go test ./cmd -run TestCapabilityMatrixDocumentationUpToDate -update`). Run `pw doctor --capabilities` to inspect capabilities alongside host availability.

<!-- BEGIN CAPABILITY MATRIX -->
| Manager | Platforms | Exact Upgrade | Install | Rollback | Bulk | Offline Upgrade | Inventory | Advisories | May Elevate |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `apt` | Linux | Yes | Yes | Yes | Yes | Yes | Yes | No | Yes |
| `asdf` | macOS, Linux, Windows | Yes | Yes | Yes | No | No | Yes | No | No |
| `brew` | macOS, Linux | No | Yes | No | Yes | No | Yes | No | No |
| `bun` | macOS, Linux, Windows | Yes | Yes | Yes | Yes | No | Yes | OSV (npm) | No |
| `cargo` | macOS, Linux, Windows | Yes | Yes | Yes | Yes | Yes | Yes | OSV (crates.io) | No |
| `choco` | Windows | Yes | Yes | Yes | Yes | No | Yes | No | Yes |
| `dnf` | Linux | Yes | Yes | Yes | Yes | Yes | Yes | Native | Yes |
| `dotnet` | macOS, Linux, Windows | Yes | Yes | Yes | No | No | Yes | OSV (NuGet) | No |
| `flatpak` | Linux | No | Yes | No | Yes | No | Yes | No | Yes |
| `gem` | macOS, Linux, Windows | Yes | Yes | Yes | Yes | No | Yes | OSV (RubyGems) | No |
| `mas` | macOS | No | Yes | No | Yes | No | Yes | No | No |
| `mise` | macOS, Linux, Windows | No | Yes | Yes | Yes | No | Yes | No | No |
| `npm` | macOS, Linux, Windows | Yes | Yes | Yes | Yes | Yes | Yes | OSV (npm) | No |
| `pacman` | Linux | No | Yes | No | Yes | No | Yes | No | Yes |
| `pipx` | macOS, Linux, Windows | No | Yes | Yes | No | No | Yes | OSV (PyPI) | No |
| `pnpm` | macOS, Linux, Windows | Yes | Yes | Yes | Yes | Yes | Yes | OSV (npm) | No |
| `psresource` | macOS, Linux, Windows | Yes | Yes | Yes | Yes | No | Yes | No | No |
| `rustup` | macOS, Linux, Windows | No | Yes | Yes | Yes | No | Yes | No | No |
| `scoop` | Windows | No | Yes | Yes | Yes | No | Yes | No | No |
| `snap` | Linux | No | Yes | Yes | Yes | No | Yes | No | Yes |
| `uv` | macOS, Linux, Windows | Yes | Yes | Yes | No | Yes | Yes | OSV (PyPI) | No |
| `vscode` | macOS, Linux, Windows | Yes | Yes | Yes | Yes | No | Yes | No | No |
| `winget` | Windows | Yes | Yes | Yes | No | No | Yes | No | Yes |
| `zypper` | Linux | Yes | Yes | Yes | Yes | No | Yes | No | Yes |
<!-- END CAPABILITY MATRIX -->

## Operational limits

- Offline upgrades use the cache-only options of APT, DNF, npm, pnpm, Cargo or uv. Other managers cannot execute offline upgrades. Offline discovery and upgrade support differ. A manager's offline option cannot sandbox arbitrary build scripts. Use OS network controls for isolation.
- `pw upgrade --minimum-free-bytes 1073741824` checks for 1 GiB on the temporary filesystem. It cannot predict installation sizes on other volumes.
- `pw doctor --verbose` includes manager capabilities and local storage checks. On Windows, file mode bits cannot assess ACLs. `--diagnostics` adds a JSON timing and exit-code event to stderr without command arguments or package output. Normal stderr can still contain manager messages.
- `pw history --retain 100` permanently keeps the newest 100 valid runs. Config and history writes use adjacent lock files; `pw self-update` acquires a per-executable lock inside Patchwork's private cache directory only when downloading and replacing a newer binary (so read-only install directories still succeed when already up to date). The OS releases a lock when a process exits. Do not remove a lock file while Patchwork is running. On Windows, only backups left after successful replacement are marked for later cleanup. Recovery copies and backups with legacy markers are preserved.
- Linux cron requires an exact interval that divides an hour or a day, or weekly. Use systemd for other durations. Scheduled checks suppress repeated notifications until the available versions change or the list clears.
