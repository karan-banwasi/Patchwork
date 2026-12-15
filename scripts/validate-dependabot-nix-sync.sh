#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: validate-dependabot-nix-sync.sh [options]

Validates that a failed Nix CI pull_request run belongs to an open same-repo
dependabot[bot] PR whose changes are strictly a subset of {go.mod, go.sum}, and
resolves immutable Git tree and blob SHAs for overlaying onto trusted main.

Options:
  --repo <owner/repo>    Target GitHub repository (default: $GH_REPO)
  --head-sha <sha>       PR head commit SHA to validate (default: $HEAD_SHA)
  --head-branch <name>   PR head branch name (default: $HEAD_BRANCH)
  --head-repo <repo>     PR head repository full name (default: $HEAD_REPO)
  --base-branch <name>   Trusted base branch name (default: $BASE_BRANCH or main)
  --pr-number <num>      Optional PR number hint (default: $PR_NUMBER_HINT)
  --root <dir>           Trusted local checkout of base branch (default: .)
  --summary              Append Markdown status to $GITHUB_STEP_SUMMARY
  --github-output        Write gate outputs to $GITHUB_OUTPUT
  -h, --help             Show this help message

Environment:
  GH_CMD                 GitHub CLI executable to invoke (default: gh)
  GIT_CMD                Git executable to invoke (default: git)
EOF
}

GH_REPO="${GH_REPO:-}"
HEAD_SHA="${HEAD_SHA:-}"
HEAD_BRANCH="${HEAD_BRANCH:-}"
HEAD_REPO="${HEAD_REPO:-}"
BASE_BRANCH="${BASE_BRANCH:-main}"
PR_NUMBER_HINT="${PR_NUMBER_HINT:-}"
ROOT_DIR="."
SUMMARY=0
WRITE_GITHUB_OUTPUT=0
GH_CMD="${GH_CMD:-gh}"
GIT_CMD="${GIT_CMD:-git}"

while [ "$#" -gt 0 ]; do
  case "$1" in
    --repo)
      [ "$#" -ge 2 ] || { echo "Error: --repo requires a value." >&2; exit 1; }
      GH_REPO="$2"
      shift 2
      ;;
    --head-sha)
      [ "$#" -ge 2 ] || { echo "Error: --head-sha requires a value." >&2; exit 1; }
      HEAD_SHA="$2"
      shift 2
      ;;
    --head-branch)
      [ "$#" -ge 2 ] || { echo "Error: --head-branch requires a value." >&2; exit 1; }
      HEAD_BRANCH="$2"
      shift 2
      ;;
    --head-repo)
      [ "$#" -ge 2 ] || { echo "Error: --head-repo requires a value." >&2; exit 1; }
      HEAD_REPO="$2"
      shift 2
      ;;
    --base-branch)
      [ "$#" -ge 2 ] || { echo "Error: --base-branch requires a value." >&2; exit 1; }
      BASE_BRANCH="$2"
      shift 2
      ;;
    --pr-number)
      [ "$#" -ge 2 ] || { echo "Error: --pr-number requires a value." >&2; exit 1; }
      PR_NUMBER_HINT="$2"
      shift 2
      ;;
    --root)
      [ "$#" -ge 2 ] || { echo "Error: --root requires a value." >&2; exit 1; }
      ROOT_DIR="$2"
      shift 2
      ;;
    --summary)
      SUMMARY=1
      shift
      ;;
    --github-output)
      WRITE_GITHUB_OUTPUT=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Error: Unknown argument '$1'." >&2
      usage >&2
      exit 1
      ;;
  esac
done

resolve_cmd() {
  local name="$1"
  local cmd="$2"
  case "$cmd" in
    */*)
      if [ ! -x "$cmd" ]; then
        echo "Error: ${name} '$cmd' is not executable." >&2
        exit 1
      fi
      case "$cmd" in
        /*)
          printf '%s' "$cmd"
          ;;
        *)
          printf '%s/%s' "$(cd "$(dirname "$cmd")" && pwd)" "$(basename "$cmd")"
          ;;
      esac
      ;;
    *)
      if ! command -v "$cmd" >/dev/null 2>&1; then
        echo "Error: ${name} '$cmd' is not available." >&2
        exit 1
      fi
      printf '%s' "$cmd"
      ;;
  esac
}

GH_CMD="$(resolve_cmd "GH_CMD" "$GH_CMD")"
GIT_CMD="$(resolve_cmd "GIT_CMD" "$GIT_CMD")"
if ! command -v jq >/dev/null 2>&1; then
  echo "Error: jq is not available." >&2
  exit 1
fi

is_hex40() {
  case "$1" in
    *$'\n'*|*$'\r'*)
      return 1
      ;;
  esac
  grep -Eq '^[0-9a-f]{40}$' <<< "$1"
}

is_valid_branch_name() {
  local branch="$1"
  [ -n "$branch" ] || return 1
  case "$branch" in
    *$'\n'*|*$'\r'*)
      return 1
      ;;
  esac
  if grep -Eq '(^-|^refs/|[[:space:]]|\.\.|[~^:?*\\]|\[|\])' <<< "$branch"; then
    return 1
  fi
  "$GIT_CMD" check-ref-format "refs/heads/${branch}" >/dev/null 2>&1
}

emit_skip() {
  local raw_reason="$1"
  local reason
  reason="$(printf '%s' "$raw_reason" | tr '\r\n' '  ' | sed 's/[[:space:]]\{1,\}/ /g; s/^ //; s/ $//')"
  echo "Skip: ${reason}"
  if [ "$WRITE_GITHUB_OUTPUT" -eq 1 ] && [ -n "${GITHUB_OUTPUT:-}" ]; then
    {
      echo "eligible=false"
      echo "skip_reason=${reason}"
    } >> "$GITHUB_OUTPUT"
  fi
  if [ "$SUMMARY" -eq 1 ] && [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
    {
      echo "### Auto-Sync Nix \`vendorHash\` Gate"
      echo ""
      echo "Skipped: ${reason}"
      echo ""
    } >> "$GITHUB_STEP_SUMMARY"
  fi
  exit 0
}

emit_eligible() {
  echo "Eligible: PR #${PR_NUMBER} (${HEAD_BRANCH} @ ${HEAD_SHA}) modifies only {go.mod, go.sum}."
  if [ "$WRITE_GITHUB_OUTPUT" -eq 1 ] && [ -n "${GITHUB_OUTPUT:-}" ]; then
    {
      echo "eligible=true"
      echo "pr_number=${PR_NUMBER}"
      echo "head_ref=${HEAD_BRANCH}"
      echo "head_sha=${HEAD_SHA}"
      echo "head_tree_sha=${HEAD_TREE_SHA}"
      echo "go_mod_blob_sha=${GO_MOD_BLOB_SHA}"
      echo "go_sum_blob_sha=${GO_SUM_BLOB_SHA}"
    } >> "$GITHUB_OUTPUT"
  fi
  if [ "$SUMMARY" -eq 1 ] && [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
    {
      echo "### Auto-Sync Nix \`vendorHash\` Gate"
      echo ""
      echo "Validated Dependabot PR #${PR_NUMBER} (\`${HEAD_BRANCH}\` @ \`${HEAD_SHA}\`) modifies only \`{go.mod, go.sum}\` against trusted \`${BASE_BRANCH}\`."
      echo ""
    } >> "$GITHUB_STEP_SUMMARY"
  fi
  exit 0
}

# 1. Configuration / argument validation (fail-fast with exit 1 on malformed invocation).
case "$GH_REPO" in
  *$'\n'*|*$'\r'*)
    echo "Error: invalid --repo '$GH_REPO'." >&2
    exit 1
    ;;
esac
if ! grep -Eq '^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$' <<< "$GH_REPO"; then
  echo "Error: invalid --repo '$GH_REPO'." >&2
  exit 1
fi

if ! is_hex40 "$HEAD_SHA"; then
  echo "Error: --head-sha must be a 40-character lowercase hex SHA, got '$HEAD_SHA'." >&2
  exit 1
fi

if ! is_valid_branch_name "$BASE_BRANCH"; then
  echo "Error: invalid --base-branch '$BASE_BRANCH'." >&2
  exit 1
fi

PR_NUMBER_HINT="${PR_NUMBER_HINT//[[:space:]]/}"
if [ -n "$PR_NUMBER_HINT" ] && ! grep -Eq '^[0-9]+$' <<< "$PR_NUMBER_HINT"; then
  echo "Error: --pr-number must be numeric, got '$PR_NUMBER_HINT'." >&2
  exit 1
fi

if [ -z "$ROOT_DIR" ] || [ ! -d "$ROOT_DIR" ]; then
  echo "Error: Repository root '$ROOT_DIR' does not exist." >&2
  exit 1
fi

MAIN_SHA="$("$GIT_CMD" -C "$ROOT_DIR" rev-parse HEAD 2>/dev/null | tr -d '\r')" || {
  echo "Error: '$ROOT_DIR' is not a valid git checkout." >&2
  exit 1
}
if ! is_hex40 "$MAIN_SHA"; then
  echo "Error: failed to resolve trusted HEAD SHA in '$ROOT_DIR'." >&2
  exit 1
fi

read_trusted_blob() {
  local path="$1"
  local sha
  sha="$("$GIT_CMD" -C "$ROOT_DIR" rev-parse "HEAD:${path}" 2>/dev/null | tr -d '\r')" || {
    echo "Error: trusted checkout '$ROOT_DIR' is missing HEAD:${path}." >&2
    exit 1
  }
  if ! is_hex40 "$sha"; then
    echo "Error: failed to resolve trusted blob SHA for HEAD:${path}." >&2
    exit 1
  fi
  printf '%s' "$sha"
}

MAIN_FLAKE_BLOB="$(read_trusted_blob "flake.nix")"
MAIN_FLAKE_LOCK_BLOB="$(read_trusted_blob "flake.lock")"
MAIN_GO_MOD_BLOB="$(read_trusted_blob "go.mod")"
MAIN_GO_SUM_BLOB="$(read_trusted_blob "go.sum")"

# 2. Same-repository gate.
if [ -z "$HEAD_REPO" ] || [ "$HEAD_REPO" != "$GH_REPO" ]; then
  emit_skip "PR head repository '${HEAD_REPO:-<empty>}' does not match '${GH_REPO}'."
fi

# 3. Branch name safety gate.
if [ -z "$HEAD_BRANCH" ] || [ "$HEAD_BRANCH" = "$BASE_BRANCH" ] || [ "$HEAD_BRANCH" = "main" ] || [ "$HEAD_BRANCH" = "master" ] || ! is_valid_branch_name "$HEAD_BRANCH"; then
  emit_skip "Unsafe or invalid head branch '${HEAD_BRANCH:-<empty>}'."
fi

# 4. Open PR resolution (workflow_run.pull_requests is often empty for dependabot[bot]).
COMMIT_PULLS_JSON="$("$GH_CMD" api "repos/${GH_REPO}/commits/${HEAD_SHA}/pulls")"

filter_matching_prs() {
  jq -c \
    --arg base_branch "$BASE_BRANCH" \
    --arg repo "$GH_REPO" \
    --arg head_sha "$HEAD_SHA" \
    --arg head_branch "$HEAD_BRANCH" '
      [ .[] | select(
          .state == "open"
          and (.base.ref // "") == $base_branch
          and (.base.repo.full_name // "") == $repo
          and (.head.repo.full_name // "") == $repo
          and (.head.sha // "") == $head_sha
          and (.head.ref // "") == $head_branch
      ) ]
    '
}

MATCHING_PRS="$(printf '%s' "$COMMIT_PULLS_JSON" | filter_matching_prs)"
MATCH_COUNT="$(printf '%s' "$MATCHING_PRS" | jq -r 'length' | tr -d '\r')"

if [ -n "$PR_NUMBER_HINT" ]; then
  if [ "$MATCH_COUNT" -eq 0 ]; then
    HINT_PR_JSON="$("$GH_CMD" api "repos/${GH_REPO}/pulls/${PR_NUMBER_HINT}")"
    MATCHING_PRS="$(printf '%s' "$HINT_PR_JSON" | jq -c '[.]' | filter_matching_prs)"
    MATCH_COUNT="$(printf '%s' "$MATCHING_PRS" | jq -r 'length' | tr -d '\r')"
  else
    MATCHING_PRS="$(printf '%s' "$MATCHING_PRS" | jq -c --arg hint "$PR_NUMBER_HINT" '[ .[] | select(.number == ($hint | tonumber)) ]')"
    MATCH_COUNT="$(printf '%s' "$MATCHING_PRS" | jq -r 'length' | tr -d '\r')"
  fi
fi

if [ "$MATCH_COUNT" -eq 0 ]; then
  emit_skip "No open pull request matching branch '${HEAD_BRANCH}' at '${HEAD_SHA}'."
fi
if [ "$MATCH_COUNT" -ne 1 ]; then
  emit_skip "Expected exactly 1 matching open pull request for '${HEAD_SHA}', found ${MATCH_COUNT}."
fi

PR_NUMBER="$(printf '%s' "$MATCHING_PRS" | jq -r '.[0].number' | tr -d '\r')"
if ! grep -Eq '^[0-9]+$' <<< "$PR_NUMBER"; then
  echo "Error: resolved invalid PR number '$PR_NUMBER'." >&2
  exit 1
fi

# 5. Authoritative PR metadata check (list endpoints omit changed_files).
PR_JSON="$("$GH_CMD" api "repos/${GH_REPO}/pulls/${PR_NUMBER}")"
PR_META_STATUS="$(printf '%s' "$PR_JSON" | jq -r \
  --arg base_branch "$BASE_BRANCH" \
  --arg repo "$GH_REPO" \
  --arg head_sha "$HEAD_SHA" \
  --arg head_branch "$HEAD_BRANCH" '
    if .state != "open" then
      "PR #" + (.number | tostring) + " is not open (state=" + (.state // "") + ")"
    elif (.user.login // "") != "dependabot[bot]" then
      "PR #" + (.number | tostring) + " author is " + (.user.login // "<unknown>") + ", expected dependabot[bot]"
    elif (.base.repo.full_name // "") != $repo then
      "PR #" + (.number | tostring) + " base repo mismatch"
    elif (.head.repo.full_name // "") != $repo then
      "PR #" + (.number | tostring) + " head repo mismatch"
    elif (.base.ref // "") != $base_branch then
      "PR #" + (.number | tostring) + " targets " + (.base.ref // "") + ", expected " + $base_branch
    elif (.head.ref // "") != $head_branch then
      "PR #" + (.number | tostring) + " head branch mismatch"
    elif (.head.sha // "") != $head_sha then
      "PR #" + (.number | tostring) + " head SHA advanced to " + (.head.sha // "<unknown>")
    elif ((.changed_files | type) != "number") or .changed_files < 1 or .changed_files > 2 then
      "PR #" + (.number | tostring) + " changed_files is " + ((.changed_files // "null") | tostring) + " (expected 1 or 2)"
    else
      "ok"
    end
  ' | tr -d '\r')"

if [ "$PR_META_STATUS" != "ok" ]; then
  emit_skip "$PR_META_STATUS"
fi

PR_CHANGED_FILES="$(printf '%s' "$PR_JSON" | jq -r '.changed_files' | tr -d '\r')"

# 6. Strict {go.mod, go.sum}-only PR files check.
PR_FILES_JSON="$("$GH_CMD" api --paginate "repos/${GH_REPO}/pulls/${PR_NUMBER}/files" | jq -s 'add // []')"
PR_FILES_STATUS="$(printf '%s' "$PR_FILES_JSON" | jq -r --argjson expected_count "$PR_CHANGED_FILES" '
  if (type != "array") then
    "unexpected /pulls/files response format"
  elif (length) != $expected_count then
    "PR file count (" + (length | tostring) + ") does not match changed_files (" + ($expected_count | tostring) + ")"
  elif (length) < 1 or (length) > 2 then
    "PR modifies " + (length | tostring) + " files (expected 1 or 2)"
  elif ([.[].filename] | unique | length) != (length) then
    "PR file list contains duplicate filenames"
  elif all(.[]; (
      (.filename == "go.mod" and .status == "modified" and .previous_filename == null)
      or (.filename == "go.sum" and (.status == "modified" or .status == "added") and .previous_filename == null)
    )) then
    "ok"
  else
    "PR modifies files outside allowed {go.mod, go.sum} set: " + ([.[] | (.filename + "(" + (.status // "") + ")")] | join(", "))
  end
' | tr -d '\r')"

if [ "$PR_FILES_STATUS" != "ok" ]; then
  emit_skip "$PR_FILES_STATUS"
fi

# 7. Compare against trusted main + immutable Git tree/blob verification.
COMPARE_JSON="$("$GH_CMD" api "repos/${GH_REPO}/compare/${MAIN_SHA}...${HEAD_SHA}")"
MERGE_BASE_SHA="$(printf '%s' "$COMPARE_JSON" | jq -r '.merge_base_commit.sha // ""' | tr -d '\r')"
MERGE_BASE_TREE_SHA="$(printf '%s' "$COMPARE_JSON" | jq -r '.merge_base_commit.commit.tree.sha // ""' | tr -d '\r')"

if ! is_hex40 "$MERGE_BASE_SHA" || ! is_hex40 "$MERGE_BASE_TREE_SHA"; then
  echo "Error: compare API returned invalid merge_base commit or tree SHA." >&2
  exit 1
fi

COMPARE_FILES_STATUS="$(printf '%s' "$COMPARE_JSON" | jq -r '
  (.files // []) as $files |
  if ($files | type) != "array" or ($files | length) < 1 or ($files | length) > 2 then
    "compare diff file count is " + (($files | length) | tostring) + " (expected 1 or 2)"
  elif ([$files[].filename] | unique | length) != ($files | length) then
    "compare diff contains duplicate filenames"
  elif all($files[]; (
      (.filename == "go.mod" and .status == "modified" and .previous_filename == null)
      or (.filename == "go.sum" and (.status == "modified" or .status == "added") and .previous_filename == null)
    )) then
    "ok"
  else
    "compare diff includes disallowed files: " + ([$files[] | (.filename + "(" + (.status // "") + ")")] | join(", "))
  end
' | tr -d '\r')"

if [ "$COMPARE_FILES_STATUS" != "ok" ]; then
  emit_skip "$COMPARE_FILES_STATUS"
fi

if [ "$MERGE_BASE_SHA" != "$MAIN_SHA" ]; then
  MERGE_BASE_TREE_JSON="$("$GH_CMD" api "repos/${GH_REPO}/git/trees/${MERGE_BASE_TREE_SHA}")"
  BASE_DRIFT_STATUS="$(printf '%s' "$MERGE_BASE_TREE_JSON" | jq -r \
    --arg flake_sha "$MAIN_FLAKE_BLOB" \
    --arg lock_sha "$MAIN_FLAKE_LOCK_BLOB" \
    --arg gomod_sha "$MAIN_GO_MOD_BLOB" \
    --arg gosum_sha "$MAIN_GO_SUM_BLOB" '
      if (.truncated // false) == true then
        "merge-base root tree listing truncated"
      else
        ((.tree // []) | map({key: .path, value: .}) | from_entries) as $entries |
        if ($entries["flake.nix"].type // "") != "blob" or ($entries["flake.nix"].mode // "") != "100644" or ($entries["flake.nix"].sha // "") != $flake_sha then
          "flake.nix changed on base branch since PR branched; waiting for Dependabot rebase"
        elif ($entries["flake.lock"].type // "") != "blob" or ($entries["flake.lock"].mode // "") != "100644" or ($entries["flake.lock"].sha // "") != $lock_sha then
          "flake.lock changed on base branch since PR branched; waiting for Dependabot rebase"
        elif ($entries["go.mod"].type // "") != "blob" or ($entries["go.mod"].mode // "") != "100644" or ($entries["go.mod"].sha // "") != $gomod_sha then
          "go.mod changed on base branch since PR branched; waiting for Dependabot rebase"
        elif ($entries["go.sum"].type // "") != "blob" or ($entries["go.sum"].mode // "") != "100644" or ($entries["go.sum"].sha // "") != $gosum_sha then
          "go.sum changed on base branch since PR branched; waiting for Dependabot rebase"
        else
          "ok"
        end
      end
    ' | tr -d '\r')"

  if [ "$BASE_DRIFT_STATUS" != "ok" ]; then
    emit_skip "$BASE_DRIFT_STATUS"
  fi
fi

HEAD_COMMIT_JSON="$("$GH_CMD" api "repos/${GH_REPO}/git/commits/${HEAD_SHA}")"
HEAD_TREE_SHA="$(printf '%s' "$HEAD_COMMIT_JSON" | jq -r '.tree.sha // ""' | tr -d '\r')"
if ! is_hex40 "$HEAD_TREE_SHA"; then
  echo "Error: head commit API returned invalid tree SHA '$HEAD_TREE_SHA'." >&2
  exit 1
fi

HEAD_TREE_JSON="$("$GH_CMD" api "repos/${GH_REPO}/git/trees/${HEAD_TREE_SHA}")"
HEAD_TREE_RESULT="$(printf '%s' "$HEAD_TREE_JSON" | jq -r \
  --arg flake_sha "$MAIN_FLAKE_BLOB" \
  --arg lock_sha "$MAIN_FLAKE_LOCK_BLOB" '
    if (.truncated // false) == true then
      "skip|PR root tree listing truncated"
    else
      ((.tree // []) | map({key: .path, value: .}) | from_entries) as $entries |
      if ($entries["flake.nix"].type // "") != "blob" or ($entries["flake.nix"].mode // "") != "100644" or ($entries["flake.nix"].sha // "") != $flake_sha then
        "skip|PR flake.nix does not match trusted base branch"
      elif ($entries["flake.lock"].type // "") != "blob" or ($entries["flake.lock"].mode // "") != "100644" or ($entries["flake.lock"].sha // "") != $lock_sha then
        "skip|PR flake.lock does not match trusted base branch"
      elif ($entries["go.mod"].type // "") != "blob" or ($entries["go.mod"].mode // "") != "100644" then
        "skip|PR go.mod is missing or has invalid git mode/type"
      elif ($entries["go.sum"].type // "") != "blob" or ($entries["go.sum"].mode // "") != "100644" then
        "skip|PR go.sum is missing or has invalid git mode/type"
      else
        "ok|" + ($entries["go.mod"].sha // "") + "|" + ($entries["go.sum"].sha // "")
      end
    end
  ' | tr -d '\r')"

case "$HEAD_TREE_RESULT" in
  skip\|*)
    emit_skip "${HEAD_TREE_RESULT#skip|}"
    ;;
  ok\|*)
    REST="${HEAD_TREE_RESULT#ok|}"
    GO_MOD_BLOB_SHA="${REST%%|*}"
    GO_SUM_BLOB_SHA="${REST#*|}"
    ;;
  *)
    echo "Error: unexpected tree validation result '$HEAD_TREE_RESULT'." >&2
    exit 1
    ;;
esac

if ! is_hex40 "$GO_MOD_BLOB_SHA" || ! is_hex40 "$GO_SUM_BLOB_SHA"; then
  echo "Error: extracted invalid blob SHAs for go.mod/go.sum." >&2
  exit 1
fi

if [ "$GO_MOD_BLOB_SHA" = "$MAIN_GO_MOD_BLOB" ] && [ "$GO_SUM_BLOB_SHA" = "$MAIN_GO_SUM_BLOB" ]; then
  emit_skip "PR go.mod and go.sum match trusted base branch; nothing to sync."
fi

emit_eligible
