# Cloudflare Worker Setup & Operations Runbook

Use this guide to deploy and configure `patchwork-update-proxy` from any Windows, macOS, or Linux machine using the automated setup script in [`scripts/setup.mjs`](scripts/setup.mjs).

---

## 1. Prerequisites on the Setup Machine

- **Git** (`git`)
- **Node.js 20+** (`node` & `npx` — no `npm install` required; zero dependencies)
- **GitHub CLI (`gh`)** *(optional — only needed if passing `--set-gh-var` or setting `PATCHWORK_UPDATE_CHECK_URL` from the CLI)*

---

## 2. Navigate to the Worker Directory

```bash
git clone https://github.com/karan-banwasi/Patchwork.git
cd Patchwork/workers/update-proxy
```

*(If the repository is already cloned locally, run `cd workers/update-proxy` from the repository root.)*

---

## 3. One-Time Cloudflare Dashboard Prep

Before running the script on a Cloudflare account for the first time:

1. Log into [dash.cloudflare.com](https://dash.cloudflare.com).
2. **Enable Analytics Engine:** Open **Workers & Pages → Analytics Engine** and enable it if prompted. *(You do **not** need to create the `patchwork_update_checks` dataset manually — `wrangler deploy` provisions it on first write.)*
3. **Choose hosting domain:**
   - **Custom Domain (recommended if you already have a zone on Cloudflare DNS):** Decide on a subdomain such as `updates.yourdomain.com`. Binding a custom domain gives you a branded hostname and guaranteed zone-level edge caching via Cloudflare's Cache API (`caches.default`).
   - **Free `*.workers.dev` subdomain:** Under **Workers & Pages**, claim your `*.workers.dev` subdomain if you haven't already. This works out of the box (and stays well within GitHub API rate limits when a read-only `GITHUB_TOKEN` is configured, even if edge cache behavior varies by POP).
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

## 5. Post-Deployment Steps

- If you passed `--domain`, [`wrangler.toml`](wrangler.toml) was updated locally with your custom domain `[[routes]]` block. Review and commit that change to your repository:
  ```bash
  git add workers/update-proxy/wrangler.toml
  git commit -m "chore(worker): configure custom domain route"
  ```
- If you did not pass `--set-gh-var`, set `PATCHWORK_UPDATE_CHECK_URL` in GitHub **Settings → Secrets and variables → Actions → Variables** (or run the `gh variable set` command printed at the end of setup) so release builds inject the Worker URL automatically.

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
