# Patchwork Update Check Proxy (Cloudflare Worker)

A minimal, zero-dependency Cloudflare Worker that fronts Patchwork's passive 24-hour update check (`GET /v1/latest`). It caches GitHub Release metadata at the edge so users never hit GitHub's unauthenticated API rate limit, while recording aggregate version/OS/arch counts in Cloudflare Workers Analytics Engine without storing IP addresses or persistent client IDs.

## Privacy Guarantees

- **No persistent device IDs**: `pw` never generates or sends an installation UUID.
- **No command or package data**: Only a standard `User-Agent: patchwork/<version> (<os>/<arch>)` header and `?channel=stable|prerelease` query parameter are sent.
- **No raw IPs stored**: When `DAILY_SALT_SECRET` is configured, the Worker derives a daily-rotating `HMAC-SHA256` key (`HMAC(secret, YYYY-MM-DD)`) and computes a 16-hex-char hash of `IP | User-Agent` purely for same-day DAU deduplication. Previous days' hashes cannot be linked.
- **Respects opt-outs**: `pw` skips passive update checks whenever `PATCHWORK_NO_UPDATE_CHECK=1`, `DO_NOT_TRACK=1`, `CI=true`, `PATCHWORK_OFFLINE=1`, `--offline`, `--json`, `--quiet`, or `--bar` is active, and users can bypass the proxy via `PATCHWORK_UPDATE_CHECK_URL=off`.

## Setup & Deployment

> **Full deployment & operations runbook:** See [SETUP.md](SETUP.md) for Cloudflare prerequisites, setup flags, and metrics queries.

1. **Run unit tests locally** (Node 20+):
   ```bash
   cd workers/update-proxy
   npm test
   ```

2. **Automated setup & deploy (recommended):**
   ```bash
   # Preview actions without making changes
   npm run setup -- --dry-run --skip-smoke-test

   # Deploy (interactive Wrangler login if needed, generate DAILY_SALT_SECRET, smoke-test, set GitHub variable)
   npm run setup -- --domain updates.yourdomain.com --set-gh-var
   ```
   See [SETUP.md](SETUP.md) for all flags (`--github-token-env`, deploying to `*.workers.dev` without `--domain`, `--rotate-salt`) and one-time Cloudflare Dashboard prerequisites.

3. **Manual deployment (alternative):**
   ```bash
   npx wrangler login
   npx wrangler deploy
   npx wrangler secret put DAILY_SALT_SECRET
   npx wrangler secret put GITHUB_TOKEN   # optional read-only GitHub PAT
   ```
   Then set GitHub repository variable `PATCHWORK_UPDATE_CHECK_URL` = `https://your-worker-url` under **Settings → Secrets and variables → Actions → Variables**.
   `.github/workflows/release.yml` automatically injects this URL into official release binaries via `-ldflags`. If omitted, `pw` queries `api.github.com` directly, and if the proxy ever errors, `pw` falls back to `api.github.com` automatically.

4. **Query metrics from any machine:**
   ```bash
   CLOUDFLARE_ACCOUNT_ID=... CLOUDFLARE_API_TOKEN=... npm run metrics -- --days 30
   ```

## Analytics Engine SQL Queries

Data points are written to dataset `patchwork_update_checks` with:
- `blob1`: `version` (e.g. `v0.4.0`)
- `blob2`: `os` (`windows`, `darwin`, `linux`)
- `blob3`: `arch` (`amd64`, `arm64`, etc.)
- `blob4`: `channel` (`stable`, `prerelease`)
- `blob5`: `daily_hash` (16-hex-char same-day hash when `DAILY_SALT_SECRET` is set, else empty)
- `double1`: `1` (request count)

### Daily Active Installations (DAU — last 30 days)
```sql
SELECT
  toStartOfDay(timestamp) AS day,
  COUNT(DISTINCT blob5) AS approx_daily_active_installs,
  SUM(_sample_interval * double1) AS total_checks
FROM patchwork_update_checks
WHERE timestamp >= NOW() - INTERVAL '30' DAY
  AND blob5 != ''
GROUP BY day
ORDER BY day DESC
```

### OS & Architecture Breakdown (last 7 days)
```sql
SELECT
  blob2 AS os,
  blob3 AS arch,
  SUM(_sample_interval * double1) AS checks,
  COUNT(DISTINCT blob5) AS unique_daily_hashes
FROM patchwork_update_checks
WHERE timestamp >= NOW() - INTERVAL '7' DAY
GROUP BY os, arch
ORDER BY checks DESC
```

### Version Adoption (last 7 days)
```sql
SELECT
  blob1 AS version,
  blob4 AS channel,
  SUM(_sample_interval * double1) AS checks
FROM patchwork_update_checks
WHERE timestamp >= NOW() - INTERVAL '7' DAY
GROUP BY version, channel
ORDER BY checks DESC
```
