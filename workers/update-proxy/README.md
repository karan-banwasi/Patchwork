# Patchwork Update Check Proxy (Cloudflare Worker)

A minimal, zero-dependency Cloudflare Worker that fronts Patchwork's passive 24-hour update check (`GET /v1/latest`). It caches GitHub Release metadata at the edge so users never hit GitHub's unauthenticated API rate limit, while recording aggregate version/OS/arch counts in Cloudflare Workers Analytics Engine without storing IP addresses or persistent client IDs.

## Privacy Guarantees

- **No persistent device IDs**: `pw` never generates or sends an installation UUID.
- **No command or package data**: Only a standard `User-Agent: patchwork/<version> (<os>/<arch>)` header and `?channel=stable|prerelease` query parameter are sent.
- **No raw IPs stored**: When `DAILY_SALT_SECRET` is configured, the Worker derives a daily-rotating `HMAC-SHA256` key (`HMAC(secret, YYYY-MM-DD)`) and computes a 16-hex-char hash of `IP | User-Agent` purely for same-day DAU deduplication. Previous days' hashes cannot be linked.
- **Respects opt-outs**: `pw` skips passive update checks whenever `PATCHWORK_NO_UPDATE_CHECK=1`, `DO_NOT_TRACK=1`, `CI=true`, `PATCHWORK_OFFLINE=1`, `--offline`, `--json`, `--quiet`, or `--bar` is active, and users can bypass the proxy via `PATCHWORK_UPDATE_CHECK_URL=off`.

## Setup & Deployment

1. **Run unit tests locally** (Node 20+):
   ```bash
   cd workers/update-proxy
   npm test
   ```

2. **Deploy to Cloudflare Workers**:
   ```bash
   npx wrangler login
   npx wrangler deploy
   ```
   Note the deployed URL (for example, `https://patchwork-update-proxy.<subdomain>.workers.dev` or a custom route like `https://updates.yourdomain.com`).

3. **Optional secrets** (recommended):
   - Add a read-only GitHub token (`public_repo` or no scopes for public repos) so cache refreshes never hit GitHub's 60 req/hr limit:
     ```bash
     npx wrangler secret put GITHUB_TOKEN
     ```
   - Add a random secret to enable daily-rotating DAU estimation:
     ```bash
     npx wrangler secret put DAILY_SALT_SECRET
     ```

4. **Enable in Patchwork release builds**:
   In your GitHub repository **Settings → Secrets and variables → Actions → Variables**, create:
   - `PATCHWORK_UPDATE_CHECK_URL` = `https://your-worker-url`

   `.github/workflows/release.yml` automatically injects this URL into official release binaries via `-ldflags`. If omitted, `pw` queries `api.github.com` directly, and if the proxy ever errors, `pw` falls back to `api.github.com` automatically.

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
