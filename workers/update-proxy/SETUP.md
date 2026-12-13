# Cross-Device Cloudflare Setup Runbook

Use this guide to deploy and configure `patchwork-update-proxy` from any Windows, macOS, or Linux machine using the automated setup script in [`scripts/setup.mjs`](scripts/setup.mjs).

---

## 1. Prerequisites on the Setup Machine

- **Git** (`git`)
- **Node.js 20+** (`node` & `npx` — no `npm install` required; zero dependencies)
- **GitHub CLI (`gh`)** *(optional — only needed if passing `--set-gh-var` or setting `PATCHWORK_UPDATE_CHECK_URL` from the CLI)*

---

## 2. Check Out the Branch

```bash
git clone https://github.com/karan-banwasi/Patchwork.git
cd Patchwork
git fetch origin
git checkout feat/install-tracking
git pull --ff-only
cd workers/update-proxy
```

*(If the repo is already cloned on the machine, run `git fetch origin && git checkout feat/install-tracking && git pull --ff-only` and `cd workers/update-proxy`.)*

---

## 3. One-Time Cloudflare Dashboard Prep

Before running the script on a Cloudflare account for the first time:

1. Log into [dash.cloudflare.com](https://dash.cloudflare.com).
2. **Enable Analytics Engine:** Open **Workers & Pages → Analytics Engine** and enable it if prompted. *(You do **not** need to create the `patchwork_update_checks` dataset manually — `wrangler deploy` provisions it on first write.)*
3. **Choose hosting domain:**
   - **Custom Domain (recommended if you already have a zone on Cloudflare DNS):** Decide on a subdomain such as `updates.yourdomain.com`. Binding a custom domain enables Cloudflare edge caching (`caches.default`), so repeat `/v1/latest` requests serve from the edge with `X-Cache: HIT`.
   - **Free `*.workers.dev` subdomain:** Under **Workers & Pages**, claim your `*.workers.dev` subdomain if you haven't already. *(Note: Cloudflare's `caches.default` is a no-op on `*.workers.dev`, so requests will show `X-Cache: MISS` and refresh from GitHub — fine with a read-only `GITHUB_TOKEN`, just uncached.)*
4. **Authentication (pick one):**
   - **Interactive browser OAuth:** Do nothing ahead of time — `npm run setup` launches `npx wrangler login` automatically if you aren't logged in.
   - **Headless / API Token:** Create a Cloudflare API Token with `Workers Scripts: Edit`, `Account Settings: Read`, `Account Analytics: Read` (plus `Zone → Workers Routes: Edit` and `DNS: Edit` if binding a custom domain), then export `CLOUDFLARE_API_TOKEN` before running setup.
5. *(Optional, recommended)* **Read-only GitHub PAT:** Create a fine-grained GitHub PAT with **Public Repositories (read-only)** and export it in an env var (e.g., `WORKER_GITHUB_TOKEN`) so cache refreshes get 5,000 req/hr instead of 60 req/hr.

---

## 4. Run Automated Setup

Always preview first if you want to verify what will happen:

```bash
npm run setup -- --dry-run --skip-smoke-test
```

### Option A: Deploy with a Custom Domain + GitHub Token + Auto-set GitHub Repo Variable

**macOS / Linux (`bash` / `zsh`):**
```bash
export WORKER_GITHUB_TOKEN="github_pat_..."
npm run setup -- --domain updates.yourdomain.com --github-token-env WORKER_GITHUB_TOKEN --set-gh-var
```

**Windows (`PowerShell`):**
```powershell
$env:WORKER_GITHUB_TOKEN = "github_pat_..."
npm run setup -- --domain updates.yourdomain.com --github-token-env WORKER_GITHUB_TOKEN --set-gh-var
```

### Option B: Deploy to `*.workers.dev` (minimal interactive setup)

```bash
npm run setup -- --set-gh-var
```

### What `npm run setup` does automatically
1. Runs the Worker unit test suite (`node --test test`).
2. Checks `wrangler whoami` and runs `wrangler login` interactively if needed (unless `--skip-login` or `CLOUDFLARE_API_TOKEN` is used).
3. If `--domain` is provided, updates [`wrangler.toml`](wrangler.toml) with the `[[routes]]` custom-domain block.
4. Deploys the Worker and binds the `patchwork_update_checks` Analytics Engine dataset.
5. Generates and uploads a random 32-byte `DAILY_SALT_SECRET` (skips if already set unless `--rotate-salt` is passed) and uploads `GITHUB_TOKEN` if `--github-token-env` was given.
6. Smoke-tests `/health` and `/v1/latest?channel=stable` (twice to observe `X-Cache`).
7. Sets the `PATCHWORK_UPDATE_CHECK_URL` GitHub Actions repository variable when `--set-gh-var` is passed (or prints the exact `gh variable set` command).

---

## 5. Commit Custom Domain Change & Open the PR

If you passed `--domain`, [`wrangler.toml`](wrangler.toml) was updated locally. Commit and push it to `feat/install-tracking`:

```bash
git add workers/update-proxy/wrangler.toml
git commit -m "chore(worker): configure custom domain route"
git push origin feat/install-tracking
```

*(If you did not set `PATCHWORK_UPDATE_CHECK_URL` with `--set-gh-var`, set it now in GitHub **Settings → Secrets and variables → Actions → Variables** or via the `gh variable set` command printed at the end of setup.)*

Once Cloudflare is verified, open a pull request from `feat/install-tracking` to `main` (e.g., `gh pr create --base main --head feat/install-tracking`).

---

## 6. Querying Install Metrics Later

From any machine, using a Cloudflare API token with **Account Analytics → Read**:

**macOS / Linux:**
```bash
export CLOUDFLARE_ACCOUNT_ID="<32-char-account-id>"
export CLOUDFLARE_API_TOKEN="<analytics-read-token>"
npm run metrics -- --days 30
```

**Windows (PowerShell):**
```powershell
$env:CLOUDFLARE_ACCOUNT_ID = "<32-char-account-id>"
$env:CLOUDFLARE_API_TOKEN = "<analytics-read-token>"
npm run metrics -- --days 30
```

Options: `--query dau|platforms|versions|all`, `--days <1..90>`, `--json`.
