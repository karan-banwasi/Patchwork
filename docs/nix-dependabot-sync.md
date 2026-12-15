# Automated Nix `vendorHash` Sync for Dependabot PRs

Dependabot `gomod` pull requests update `go.mod` and `go.sum` without updating `vendorHash` in [`flake.nix`](../flake.nix), causing `Nix CI` (`Determinate Nix CI`) to fail until `vendorHash` is recalculated and pushed.

This repository automates that sync safely without exposing privileged credentials to untrusted pull request code or triggering OpenSSF Scorecard `Dangerous-Workflow` / CodeQL alerts.

---

## Architecture & Pipeline

1. **Unprivileged PR validation ([`.github/workflows/nix.yml`](../.github/workflows/nix.yml))**:
   - Runs `Determinate Nix CI` on `pull_request` with read-only `GITHUB_TOKEN`.
   - On failure on `ubuntu-latest`, computes and prints the expected `vendorHash` hint in the job summary via [`scripts/sync-nix-vendor-hash.sh`](../scripts/sync-nix-vendor-hash.sh).
2. **Privileged post-run automation ([`.github/workflows/auto-sync-nix-vendor-hash.yml`](../.github/workflows/auto-sync-vendor-hash.yml))**:
   - Triggers on `workflow_run` (`workflows: ["Nix CI"]`, `types: [completed]`) when `event == 'pull_request'`, `conclusion == 'failure'`, `head_repository.full_name == github.repository`, and `actor.login == 'dependabot[bot]'`.
   - Checks out **only** the trusted default branch (`main`) with `persist-credentials: false` (never `actions/checkout` with a PR ref).
   - Runs [`scripts/validate-dependabot-nix-sync.sh`](../scripts/validate-dependabot-nix-sync.sh) to resolve the open PR via `commits/<head_sha>/pulls` (handling empty `workflow_run.pull_requests` arrays) and enforce all eligibility gates.
   - Downloads **only** the validated `go.mod` and `go.sum` Git blob SHAs via the GitHub Git Blobs API, verifies each file byte-for-byte with `git hash-object`, and overlays only those two files onto the trusted `main` checkout.
   - Runs `bash ./scripts/sync-nix-vendor-hash.sh --root . --write --verify --summary --github-output` to compute and verify the new `vendorHash` inside `flake.nix`.
   - Mints a short-lived installation token scoped strictly to `contents: write` on this repository via `actions/create-github-app-token` (or falls back to `secrets.NIX_SYNC_TOKEN`), then invokes [`scripts/push-nix-vendor-hash.sh`](../scripts/push-nix-vendor-hash.sh) to verify the `git diff` touches only `vendorHash` in `flake.nix` and commit/fast-forward push via the GitHub Git Data API (`blobs` → `trees` → `commits` → `PATCH /git/refs/heads/...`).
   - Because the commit is pushed using the GitHub App token (not `secrets.GITHUB_TOKEN`), GitHub Actions automatically re-triggers PR CI workflows on the updated branch.

---

## Security & Scorecard Compliance

| Control | Implementation |
|---------|----------------|
| **No untrusted code execution** | Never checks out PR refs (`pull_request_target` or `actions/checkout` with PR `ref:`), never executes PR workflows, scripts, or arbitrary Nix expressions from the PR branch. |
| **Strict PR & diff gating** | Requires `state == "open"`, `user.login == "dependabot[bot]"`, same-repo `head` & `base`, matching `head.sha`, `changed_files <= 2`, and `pulls/<num>/files` + `compare` strictly within `{go.mod, go.sum}` (`flake.nix`, `flake.lock`, and `.github/workflows/**` untouched). |
| **Loop prevention** | Once `flake.nix` is pushed to the PR branch, `flake.nix` enters the PR diff, so subsequent runs skip automatically. |
| **Base-branch drift protection** | If `main` modified `flake.nix`, `flake.lock`, `go.mod`, or `go.sum` since the PR's merge-base, the sync skips and waits for Dependabot to rebase cleanly. |
| **Symlink / mode defense** | Verifies Git tree entries for `flake.nix`, `flake.lock`, `go.mod`, and `go.sum` all have `type == "blob"` and `mode == "100644"` (rejecting `120000` symlinks and `160000` submodules). |
| **Minimal token permissions** | Workflow job `permissions` are read-only (`contents: read`, `pull-requests: read`). The GitHub App installation token is minted only after Nix verification succeeds and is restricted to `repositories: <current repo>` and `permission-contents: write`. |
| **Action pinning & injection hygiene** | Every third-party action is pinned to a 40-character commit SHA and all dynamic values pass through `env:` (no `${{ ... }}` interpolation in `run:` scripts). |

---

## One-Time Repository Setup (GitHub App)

GitHub's built-in `GITHUB_TOKEN` intentionally does not trigger new workflow runs when it pushes commits. To allow the sync commit to automatically re-trigger PR checks with minimal blast radius, create and install a narrow GitHub App:

1. **Create the GitHub App** (GitHub **Settings → Developer settings → GitHub Apps → New GitHub App**):
   - **GitHub App name**: e.g. `patchwork-nix-vendor-sync`
   - **Homepage URL**: `https://github.com/karan-banwasi/Patchwork`
   - **Webhook**: Uncheck **Active** (no webhook URL needed)
   - **Repository permissions**:
     - **Contents**: `Read and write`
     - All other repository, organization, and account permissions: `No access`
   - **Where can this GitHub App be installed?**: `Only on this account`
2. **Generate a private key** on the app's **General** page (`.pem` file) and note the app's **Client ID** (or numeric **App ID**).
3. **Install the App** via **Install App** and select **Only select repositories → `karan-banwasi/Patchwork`**.
4. **Configure repository variable & secret**:
   ```sh
   gh variable set NIX_SYNC_APP_CLIENT_ID --repo karan-banwasi/Patchwork --body "<app-client-id>"
   gh secret set NIX_SYNC_APP_PRIVATE_KEY --repo karan-banwasi/Patchwork < path/to/private-key.pem
   ```
   *(Both `NIX_SYNC_APP_CLIENT_ID` and `NIX_SYNC_APP_ID` are supported, as either repository variables or secrets; using a variable for the non-secret ID and a secret for the private key is recommended.)*

### Alternative: Fine-Grained PAT Fallback

If you prefer a fine-grained Personal Access Token instead of a GitHub App, scope it strictly to **`karan-banwasi/Patchwork`** with **`Contents: Read and write`** only and store it as `NIX_SYNC_TOKEN`:

```sh
gh secret set NIX_SYNC_TOKEN --repo karan-banwasi/Patchwork
```

Both [`auto-sync-nix-vendor-hash.yml`](../.github/workflows/auto-sync-nix-vendor-hash.yml) and the manual [`sync-nix-vendor-hash.yml`](../.github/workflows/sync-nix-vendor-hash.yml) workflow prioritize the GitHub App token first, then `NIX_SYNC_TOKEN`. When neither is configured, the auto-sync workflow computes and logs the verified `vendorHash` without failing, and prints the one-line manual fallback command (`gh workflow run sync-nix-vendor-hash.yml -f pr_number=<PR>`).

---

## End-to-End Verification & Tradeoffs

- **Verifying on a Dependabot `gomod` PR**:
  1. Wait for Dependabot to open a `gomod` PR that alters `go.mod` / `go.sum` enough to invalidate `vendorHash` (or run `gh workflow run sync-nix-vendor-hash.yml -f pr_number=<PR>` manually to test the GitHub App token path immediately).
  2. Observe `Nix CI` fail on the initial Dependabot commit and print the expected `vendorHash` notice.
  3. Confirm `Auto-Sync Nix vendorHash (Dependabot)` runs automatically, validates eligibility, computes and verifies `vendorHash`, and pushes a verified `chore(nix): sync vendorHash in flake.nix` commit to the Dependabot branch.
  4. Confirm PR CI (`Nix CI`, `Build and Release`) automatically re-runs on the new commit and finishes green.
- **Dependabot rebasing tradeoff**: Pushing any commit to a Dependabot PR branch pauses Dependabot's automatic rebase for that PR; comment `@dependabot recreate` if a manual rebase/reset is ever needed.
- **Optional branch ruleset follow-up**: Once automated sync has succeeded on live Dependabot `gomod` PRs, `Determinate Nix CI (ubuntu-latest)` can be added to the `Protect main` repository ruleset as a required status check.
