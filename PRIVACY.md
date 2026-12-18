# Patchwork Privacy Policy

**Effective Date:** December 15, 2026  
**Product:** Patchwork (`pw`) — [github.com/karan-banwasi/Patchwork](https://github.com/karan-banwasi/Patchwork)  
**License:** MIT License

This Privacy Policy describes what data Patchwork stores locally on your device, what network requests it makes, how you can delete or opt out of data storage and network checks, and what aggregate update-check metrics may be recorded by official release builds.

---

## 1. Local Data Stored on Your Device

Patchwork stores operational configuration, caches, upgrade history, and optional schedule state exclusively on your local machine. Files are created with user-restricted permissions (`0600` for files and `0700` for directories on Unix-like systems) and are never uploaded to the publisher.

| Data Category | Default Location | Environment Override | Contents |
| --- | --- | --- | --- |
| **Configuration & Pins** | **Windows:** `%APPDATA%\Patchwork\config.json`<br>**macOS:** `~/Library/Application Support/Patchwork/config.json`<br>**Linux:** `~/.config/Patchwork/config.json` | `PATCHWORK_CONFIG` | Default CLI preferences (`timeout`, `accept_agreements`, `trust_repository`, `no_refresh`, `level`, `exclude`, `channel`), `disabled_managers`, and pinned package entries (package ID, optional manager scope, version constraint, user-supplied reason, and optional expiration timestamp). |
| **Upgrade & Rollback History** | **Windows:** `%APPDATA%\Patchwork\history.jsonl`<br>**macOS:** `~/Library/Application Support/Patchwork/history.jsonl`<br>**Linux:** `~/.config/Patchwork/history.jsonl` | `PATCHWORK_HISTORY` | Append-only JSON Lines log of `pw upgrade` executions: run ID, UTC timestamp, execution mode, manager filter, package name/ID, manager name, previous and target versions, outcome status, duration, and error text if an upgrade failed. |
| **Schedule State & OS Task Registration** | **Windows:** `%APPDATA%\Patchwork\schedule.json`<br>**macOS:** `~/Library/Application Support/Patchwork/schedule.json`<br>**Linux:** `~/.config/Patchwork/schedule.json` | `PATCHWORK_SCHEDULE_STATE` | Enabled status, check interval, desktop notification preference, last run timestamp, and last pending update count. When explicitly enabled via `pw schedule enable`, Patchwork also registers a user-level OS background task (`PatchworkCheck` in Windows Task Scheduler, `io.patchwork.check` LaunchAgent on macOS, or `patchwork-check.service` / `patchwork-check.timer` via `systemd --user` or user `crontab` on Linux). |
| **Package Update Cache** | **Windows:** `%LOCALAPPDATA%\Patchwork\updates-cache.json`<br>**macOS:** `~/Library/Caches/Patchwork/updates-cache.json`<br>**Linux:** `~/.cache/Patchwork/updates-cache.json` | `PATCHWORK_CACHE` | Timestamp and cached list of detected available package updates used for fast shell completions and `pw schedule status --bar`. |
| **Passive Self-Update Cache** | **Windows:** `%LOCALAPPDATA%\Patchwork\selfupdate-cache.json`<br>**macOS:** `~/Library/Caches/Patchwork/selfupdate-cache.json`<br>**Linux:** `~/.cache/Patchwork/selfupdate-cache.json` | `PATCHWORK_SELFUPDATE_CACHE` | Timestamp (`checked_at`), latest Patchwork release version, release channel, and GitHub release URL (24-hour TTL). |
| **User-Initiated Exports** | User-specified output path (`-o`) or stdout | — | `pw export` writes a `Patchfile` or JSON machine profile containing installed package names/IDs/managers (and optionally versions) plus configured pins only when explicitly invoked by the user. |

---

## 2. Retention and Deletion Controls

All local files remain on your device until you modify, overwrite, or delete them:

- **Clear upgrade history:** Run `pw history --clear` to delete `history.jsonl`.
- **Clear package update cache:** Run `pw cleanup` (or `pw clean`) to delete `updates-cache.json`; it is also overwritten on subsequent update checks.
- **Disable scheduled background checks:** Run `pw schedule disable` to unregister the native OS scheduled task (`Task Scheduler`, `launchd`, `systemd --user`, or `crontab`) and mark scheduling disabled in `schedule.json`.
- **Remove pins or configuration values:** Run `pw unpin <package-id>` or `pw config unset <key>`, or edit/delete `config.json`.
- **Self-update cache expiration:** `selfupdate-cache.json` automatically expires after 24 hours and may be deleted directly at any time.
- **Complete local removal:** Deleting the `<UserConfigDir>/Patchwork` and `<UserCacheDir>/Patchwork` directories (and running `pw schedule disable` first if scheduling was enabled) removes all Patchwork-stored local data.

---

## 3. Network Destinations and Purposes

Patchwork uses the following services. The `--offline` flag restricts supported operations to local data or cache-only manager commands. Third-party package scripts run under the operating system's network permissions.

**Optional advisory and age checks.** `pw audit`, `--security`, `--security-only` and `--allow-new-security-fixes` disclose supported package names, ecosystems and versions to `api.osv.dev`. This may include private package names. `--minimum-age` queries public npm, PyPI and crates.io registry metadata. Use a manager filter to limit the scope. Scheduled checks do not enable these options automatically.

Saved plans and locked profiles contain package inventories. Schedule state includes a hash of the last notified update list. Patchwork retains adjacent lock files for coordination. See [Upgrade safety and recovery](docs/upgrade-safety.md) for details.

1. **GitHub (`api.github.com`, `github.com`):**
   - Used by `pw self-update` (and `pw self-update --check`) to query Patchwork release metadata, download release binaries and `SHA256SUMS`, and verify Sigstore/SLSA build provenance attestations.
   - Used by the passive 24-hour self-update notice check when no proxy URL is configured (including releases `v0.4.0` and earlier), when `PATCHWORK_UPDATE_CHECK_URL` is set to `off`, `none`, or `github`, or as a fallback if the update-check proxy fails.
2. **Patchwork Update-Check Caching Proxy (`https://patchwork-update-proxy.patchwork-cli.workers.dev`):**
   - Official release builds configured with `PATCHWORK_UPDATE_CHECK_URL` at build time (releases after `v0.4.0`) query this Cloudflare Worker edge cache (`GET /v1/latest?channel=stable|prerelease`) at most once every 24 hours during interactive CLI runs to avoid unauthenticated GitHub API rate limits. See Section 4 for details on aggregate metrics recorded by this endpoint.
3. **Public Package Registry Metadata APIs (Direct Queries):**
   - When checking outdated packages for specific ecosystems, Patchwork queries public package registry metadata endpoints using `User-Agent: Patchwork-CLI (+https://github.com/karan-banwasi/Patchwork)`:
     - `https://registry.npmjs.org/<package>` (Bun global packages)
     - `https://crates.io/api/v1/crates/<crate>` (Cargo crates)
     - `https://pypi.org/pypi/<package>/json` (`uv` and `pipx` Python tools)
     - `https://marketplace.visualstudio.com/_apis/public/gallery/extensionquery` and `https://open-vsx.org/api/<publisher>/<name>` (VS Code extensions)
   - `pw check --changelog` generates public package/release web URLs locally without making additional network requests.
4. **Local Third-Party Package Manager CLIs:**
   - Commands such as `pw check`, `pw upgrade`, `pw cleanup`, `pw rollback`, `pw export`, `pw import`, and `pw schedule run` invoke the package managers already installed on your system (`winget`, `scoop`, `choco`, `psresource`, `brew`, `mas`, `apt`, `dnf`, `pacman`, `zypper`, `flatpak`, `snap`, `npm`, `pnpm`, `dotnet`, `gem`, `rustup`, `mise`, `asdf`, etc.). Those tools communicate with their own configured repositories and registries according to their respective privacy policies, including during background runs if you enable `pw schedule`.

---

## 4. Telemetry, Publisher Reporting, and Opt-Out Controls

- **No personal or behavioral telemetry:** Patchwork does not collect crash reports, command telemetry, installed package inventories, usernames, hostnames, or persistent device/installation UUIDs, and does not send data to third-party analytics providers.
- **Aggregate update-check proxy metrics (Cloudflare Worker):**
  - When an official build configured with `PATCHWORK_UPDATE_CHECK_URL` performs the passive 24-hour update check against `https://patchwork-update-proxy.patchwork-cli.workers.dev/v1/latest`, Patchwork sends only the `channel` query parameter (`stable` or `prerelease`) and a `User-Agent: patchwork/<version> (<os>/<arch>)` header.
  - The Worker records an aggregate event in Cloudflare Workers Analytics Engine (`patchwork_update_checks`) containing: allowlisted Patchwork `version`, `os`, `arch`, `channel`, a count (`1`), and a 16-hex-character truncated `HMAC-SHA256` derived from a daily-rotating secret (`HMAC(DAILY_SALT_SECRET, YYYY-MM-DD)`) over `CF-Connecting-IP | User-Agent` solely for same-day active installation deduplication.
  - **IP handling & unlinkability:** Raw IP addresses are processed transiently at the Cloudflare edge to serve the HTTPS request and compute the daily hash; the Worker never logs or persists raw IP addresses, and hashes from different UTC days cannot be linked.
  - **Retention:** Cloudflare Workers Analytics Engine retains aggregate data points for up to 90 days.
- **Opt-out and bypass controls:**
  - Set `PATCHWORK_NO_UPDATE_CHECK=1`, `DO_NOT_TRACK=1`, `PATCHWORK_OFFLINE=1`, or `CI=true` (or pass `--offline`, `--json`, `--quiet`, or `--bar`) to disable passive update checks completely.
  - Set `PATCHWORK_UPDATE_CHECK_URL=off` (or `none` or `github`) to bypass the Cloudflare Worker and query `api.github.com` directly.
  - Pass `--offline` or set `PATCHWORK_OFFLINE=1` to disable all network activity in Patchwork.

---

## 5. Changes and Contact

Updates to this Privacy Policy are published in this repository's Git history. If you have privacy questions or requests regarding Patchwork, please open an issue at [github.com/karan-banwasi/Patchwork/issues](https://github.com/karan-banwasi/Patchwork/issues).
