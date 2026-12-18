# Environment Variables Reference

This document lists all environment variables recognized, inspected, or honored by Patchwork across supported platforms.

---

## 1. Core Patchwork Configuration & Cache

| Variable | Type | Default Value | Description |
| :--- | :--- | :--- | :--- |
| `PATCHWORK_CONFIG` | Path | `%APPDATA%\Patchwork\config.json` (Windows)<br>`~/Library/Application Support/Patchwork/config.json` (macOS)<br>`~/.config/Patchwork/config.json` (Linux) | Overrides the location of the primary configuration file (used for persistent package pins and options). |
| `PATCHWORK_CACHE` | Path | `%LOCALAPPDATA%\Patchwork\updates-cache.json` (Windows)<br>`~/Library/Caches/Patchwork/updates-cache.json` (macOS)<br>`~/.cache/Patchwork/updates-cache.json` (Linux) | Overrides the location of the short-lived update check completion cache (and determines the parent cache directory used for `pw self-update` per-binary locks under `locks/`). |
| `PATCHWORK_HISTORY` | Path | `%APPDATA%\Patchwork\history.jsonl` (Windows)<br>`~/Library/Application Support/Patchwork/history.jsonl` (macOS)<br>`~/.config/Patchwork/history.jsonl` (Linux) | Overrides the location of the upgrade history JSONL log used by `pw history` and `pw rollback`. |
| `PATCHWORK_SCHEDULE_STATE` | Path | `%APPDATA%\Patchwork\schedule.json` (Windows)<br>`~/Library/Application Support/Patchwork/schedule.json` (macOS)<br>`~/.config/Patchwork/schedule.json` (Linux) | Overrides the location of the scheduled check state file used by `pw schedule`. |
| `PATCHWORK_SELFUPDATE_CACHE` | Path | `%LOCALAPPDATA%\Patchwork\selfupdate-cache.json` (Windows)<br>`~/Library/Caches/Patchwork/selfupdate-cache.json` (macOS)<br>`~/.cache/Patchwork/selfupdate-cache.json` (Linux) | Overrides the location of the 24-hour passive self-update check cache. |
| `PATCHWORK_NO_UPDATE_CHECK` | Boolean (`1`, `true`) | Unset | When set to `1` or `true`, disables passive background self-update checks and notices. |
| `PATCHWORK_UPDATE_CHECK_URL` | URL or `off` | Build default (or `api.github.com`) | Overrides the passive 24-hour update-check endpoint. Set to `off`, `none`, or `github` to bypass any configured proxy and query `api.github.com` directly. |
| `PATCHWORK_OFFLINE` | Boolean (`1`, `true`) | Unset | When set to `1` or `true`, forces offline mode equivalent to passing the `--offline` CLI flag. |
| `DO_NOT_TRACK` | Boolean (`1`, `true`) | Unset | Standard telemetry opt-out; disables passive background self-update checks. |
| `CI` | Boolean (`1`, `true`) | Unset | Automatically suppresses passive background self-update checks in CI environments. |

---

## 2. GitHub API Authentication (Self-Update)

| Variable | Type | Default Value | Description |
| :--- | :--- | :--- | :--- |
| `GH_TOKEN` | Secret String | Unset | GitHub CLI token environment variable checked first by `pw self-update` to query releases against `api.github.com`. Increases API rate limit from 60 requests/hr (unauthenticated) to 5,000 requests/hr. |
| `GITHUB_TOKEN` | Secret String | Unset | Fallback GitHub Personal Access Token checked by `pw self-update` when `GH_TOKEN` is unset. |

---

## 3. Network Proxy Configuration

Patchwork's HTTP client (`internal/httputil`) and Go's standard networking library honor standard proxy environment variables:

| Variable | Type | Description |
| :--- | :--- | :--- |
| `HTTP_PROXY` / `http_proxy` | URL | Proxy server URL for unencrypted HTTP traffic (e.g. `http://proxy.corp.internal:8080`). |
| `HTTPS_PROXY` / `https_proxy` | URL | Proxy server URL for secure HTTPS traffic (e.g. `http://proxy.corp.internal:8443`). |
| `NO_PROXY` / `no_proxy` | Comma-separated list | Comma-separated hostnames or IP ranges exempt from proxy routing (e.g. `localhost,127.0.0.1,.internal.net`). |

---

## 4. Operating System & Manager Discovery

Patchwork and its underlying package manager drivers inspect standard operating system environment variables during discovery and execution:

| Variable | Target Platform | Description |
| :--- | :--- | :--- |
| `PATH` | All | Scanned by `exec.LookPath` to determine availability and resolve absolute binary locations across all 24 supported package manager CLIs and system helpers (such as `sudo` on Linux). Also verified by `pw doctor`. |
| `EDITOR` / `VISUAL` | All | Preferred text editor invoked by `pw config edit` (checks `EDITOR`, then `VISUAL`, falling back to `notepad` on Windows or `nano` on macOS/Linux). |
| `SCOOP` | Windows | Root directory of user Scoop installation (default: `%USERPROFILE%\scoop`). |
| `SCOOP_GLOBAL` | Windows | Root directory of global Scoop installation (default: `C:\ProgramData\scoop`). |
| `USERPROFILE` | Windows | User home directory used to resolve Scoop fallback paths and user go bin directory. |
| `ProgramData` | Windows | System program data directory used to locate Chocolatey executable fallback (`C:\ProgramData\chocolatey\bin\choco.exe`). |
| `HOME` | macOS & Linux | User home directory used to locate Homebrew / Linuxbrew user installations (`~/.linuxbrew`, `~/homebrew`). |
| `XDG_CONFIG_HOME` | Linux | Base directory relative to which configuration, history, and schedule state files are stored (via `os.UserConfigDir()`) when `PATCHWORK_CONFIG`, `PATCHWORK_HISTORY`, or `PATCHWORK_SCHEDULE_STATE` are unset. |
| `XDG_CACHE_HOME` | Linux | Base directory relative to which cache files are stored (via `os.UserCacheDir()`) when `PATCHWORK_CACHE` or `PATCHWORK_SELFUPDATE_CACHE` are unset. |
| `LOCALAPPDATA` | Windows | Local application data directory used for default cache location and winget isolation. |
| `APPDATA` | Windows | Roaming application data directory used for default configuration storage (`%APPDATA%\Patchwork\config.json`). |
| `SystemRoot` | Windows | Windows system root (typically `C:\Windows`) preserved when executing elevated or isolated subprocesses. |

---

## 5. Security Best Practices

- **Token Safety**: When using `GITHUB_TOKEN` or `GH_TOKEN`, ensure the token only has read access to public repositories. Never grant write access or administrator permissions to tokens used solely for self-updating.
- **Path Tampering**: Never include untrusted directories in your system `PATH` to avoid binary hijacking.
