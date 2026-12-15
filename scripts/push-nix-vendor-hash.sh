#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: push-nix-vendor-hash.sh [options]

Commits and pushes an updated flake.nix to a target branch via the GitHub
Git Data API (blob -> tree -> commit -> fast-forward ref update) without
checking out or executing code from the target branch.

Options:
  --root <dir>             Repository root containing flake.nix (default: .)
  --repo <owner/repo>      Target GitHub repository (default: $GH_REPO)
  --branch <name>          Target branch name (default: $HEAD_BRANCH)
  --parent-sha <sha>       Expected parent commit SHA of target branch (default: $HEAD_SHA)
  --base-tree <sha>        Base tree SHA of parent commit (default: $HEAD_TREE_SHA)
  --flake <path>           Path to updated flake.nix (default: <root>/flake.nix)
  --expected-hash <hash>   Expected vendorHash value (default: $EXPECTED_HASH)
  --message <msg>          Commit message (default: chore(nix): sync vendorHash in flake.nix)
  --verify-git-diff        Verify git diff in --root only changed vendorHash in flake.nix
  --summary                Append Markdown summary to $GITHUB_STEP_SUMMARY
  --github-output          Write commit_sha to $GITHUB_OUTPUT
  -h, --help               Show this help message

Environment:
  GH_CMD                   GitHub CLI executable to invoke (default: gh)
  GIT_CMD                  Git executable to invoke (default: git)
EOF
}

ROOT_DIR="."
GH_REPO="${GH_REPO:-}"
HEAD_BRANCH="${HEAD_BRANCH:-}"
HEAD_SHA="${HEAD_SHA:-}"
HEAD_TREE_SHA="${HEAD_TREE_SHA:-}"
FLAKE_FILE=""
EXPECTED_HASH="${EXPECTED_HASH:-}"
COMMIT_MSG="chore(nix): sync vendorHash in flake.nix"
VERIFY_GIT_DIFF=0
SUMMARY=0
WRITE_GITHUB_OUTPUT=0
GH_CMD="${GH_CMD:-gh}"
GIT_CMD="${GIT_CMD:-git}"

while [ "$#" -gt 0 ]; do
  case "$1" in
    --root)
      [ "$#" -ge 2 ] || { echo "Error: --root requires a value." >&2; exit 1; }
      ROOT_DIR="$2"
      shift 2
      ;;
    --repo)
      [ "$#" -ge 2 ] || { echo "Error: --repo requires a value." >&2; exit 1; }
      GH_REPO="$2"
      shift 2
      ;;
    --branch)
      [ "$#" -ge 2 ] || { echo "Error: --branch requires a value." >&2; exit 1; }
      HEAD_BRANCH="$2"
      shift 2
      ;;
    --parent-sha)
      [ "$#" -ge 2 ] || { echo "Error: --parent-sha requires a value." >&2; exit 1; }
      HEAD_SHA="$2"
      shift 2
      ;;
    --base-tree)
      [ "$#" -ge 2 ] || { echo "Error: --base-tree requires a value." >&2; exit 1; }
      HEAD_TREE_SHA="$2"
      shift 2
      ;;
    --flake)
      [ "$#" -ge 2 ] || { echo "Error: --flake requires a value." >&2; exit 1; }
      FLAKE_FILE="$2"
      shift 2
      ;;
    --expected-hash)
      [ "$#" -ge 2 ] || { echo "Error: --expected-hash requires a value." >&2; exit 1; }
      EXPECTED_HASH="$2"
      shift 2
      ;;
    --message)
      [ "$#" -ge 2 ] || { echo "Error: --message requires a value." >&2; exit 1; }
      COMMIT_MSG="$2"
      shift 2
      ;;
    --verify-git-diff)
      VERIFY_GIT_DIFF=1
      shift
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

if [ -z "$FLAKE_FILE" ]; then
  FLAKE_FILE="${ROOT_DIR%/}/flake.nix"
fi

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
if ! command -v base64 >/dev/null 2>&1; then
  echo "Error: base64 is not available." >&2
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

is_valid_target_branch() {
  local branch="$1"
  [ -n "$branch" ] || return 1
  if [ "$branch" = "main" ] || [ "$branch" = "master" ]; then
    return 1
  fi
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

# 1. Validate inputs before reading files or making API calls.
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

if ! is_valid_target_branch "$HEAD_BRANCH"; then
  echo "Error: invalid or protected target branch '$HEAD_BRANCH'." >&2
  exit 1
fi

if ! is_hex40 "$HEAD_SHA"; then
  echo "Error: --parent-sha must be a 40-character lowercase hex SHA, got '$HEAD_SHA'." >&2
  exit 1
fi

if ! is_hex40 "$HEAD_TREE_SHA"; then
  echo "Error: --base-tree must be a 40-character lowercase hex SHA, got '$HEAD_TREE_SHA'." >&2
  exit 1
fi

case "$EXPECTED_HASH" in
  *$'\n'*|*$'\r'*)
    echo "Error: --expected-hash must be a valid sha256 SRI hash, got '$EXPECTED_HASH'." >&2
    exit 1
    ;;
esac
if ! grep -Eq '^sha256-[A-Za-z0-9+/]{43}=$' <<< "$EXPECTED_HASH"; then
  echo "Error: --expected-hash must be a valid sha256 SRI hash, got '$EXPECTED_HASH'." >&2
  exit 1
fi

if [ -z "$COMMIT_MSG" ]; then
  echo "Error: --message must not be empty." >&2
  exit 1
fi

# 2. Validate flake.nix regular file and exact vendorHash match.
if [ -L "$FLAKE_FILE" ] || [ ! -f "$FLAKE_FILE" ]; then
  echo "Error: '$FLAKE_FILE' must be an existing regular file (not a symlink)." >&2
  exit 1
fi

ACTUAL_HASH="$(tr -d '\r' < "$FLAKE_FILE" | awk '
  {
    if ($0 ~ /^[[:space:]]*vendorHash[[:space:]]*=[[:space:]]*"[^"]*";[[:space:]]*$/) {
      count++
      val = $0
      sub(/^[[:space:]]*vendorHash[[:space:]]*=[[:space:]]*"/, "", val)
      sub(/";[[:space:]]*$/, "", val)
      current = val
    }
  }
  END {
    if (count != 1) {
      printf("Error: expected exactly 1 vendorHash line in flake.nix, found %d.\n", count) > "/dev/stderr"
      exit 2
    }
    print current
  }
')" || exit 1

if [ "$ACTUAL_HASH" != "$EXPECTED_HASH" ]; then
  echo "Error: '$FLAKE_FILE' vendorHash ('$ACTUAL_HASH') does not match expected '$EXPECTED_HASH'." >&2
  exit 1
fi

# 3. Optional strict git diff check in --root.
if [ "$VERIFY_GIT_DIFF" -eq 1 ]; then
  if [ -z "$ROOT_DIR" ] || [ ! -d "$ROOT_DIR" ]; then
    echo "Error: Repository root '$ROOT_DIR' does not exist." >&2
    exit 1
  fi

  CHANGED_FILES="$("$GIT_CMD" -C "$ROOT_DIR" diff --name-only | tr -d '\r')"
  SAW_FLAKE=0
  while IFS= read -r file; do
    [ -n "$file" ] || continue
    case "$file" in
      flake.nix)
        SAW_FLAKE=1
        ;;
      go.mod|go.sum)
        ;;
      *)
        echo "Error: unexpected modified tracked file '$file' in '$ROOT_DIR'." >&2
        exit 1
        ;;
    esac
  done <<< "$CHANGED_FILES"

  if [ "$SAW_FLAKE" -ne 1 ]; then
    echo "Error: expected flake.nix to be modified in '$ROOT_DIR'." >&2
    exit 1
  fi

  DIFF_OUT="$("$GIT_CMD" -C "$ROOT_DIR" diff -U0 -- flake.nix | tr -d '\r')"
  if [ -z "$DIFF_OUT" ]; then
    echo "Error: git diff for flake.nix is empty." >&2
    exit 1
  fi

  printf '%s\n' "$DIFF_OUT" | awk -v expected_hash="$EXPECTED_HASH" '
    /^diff --git / || /^index / || /^--- / || /^\+\+\+ / || /^@@ / {
      next
    }
    /^-[[:space:]]*vendorHash[[:space:]]*=[[:space:]]*"[^"]*";[[:space:]]*$/ {
      removed++
      next
    }
    /^\+[[:space:]]*vendorHash[[:space:]]*=[[:space:]]*"[^"]*";[[:space:]]*$/ {
      val = $0
      sub(/^\+[[:space:]]*vendorHash[[:space:]]*=[[:space:]]*"/, "", val)
      sub(/";[[:space:]]*$/, "", val)
      if (val != expected_hash) {
        printf("Error: added vendorHash line (%s) does not match expected (%s).\n", val, expected_hash) > "/dev/stderr"
        bad = 1
        exit 2
      }
      added++
      next
    }
    {
      printf("Error: unexpected diff line in flake.nix: %s\n", $0) > "/dev/stderr"
      bad = 1
      exit 2
    }
    END {
      if (bad) {
        exit 2
      }
      if (removed != 1 || added != 1) {
        printf("Error: expected exactly 1 removed and 1 added vendorHash line in flake.nix, got removed=%d added=%d.\n", removed + 0, added + 0) > "/dev/stderr"
        exit 2
      }
    }
  ' || exit 1
fi

# 4. Create blob, tree, commit, and update branch ref via GitHub Git Data API.
BLOB_PAYLOAD="$(base64 < "$FLAKE_FILE" | jq -Rs '{content: gsub("[\r\n]"; ""), encoding: "base64"}')"
NEW_BLOB_SHA="$(printf '%s' "$BLOB_PAYLOAD" | "$GH_CMD" api --method POST "repos/${GH_REPO}/git/blobs" --input - | jq -r '.sha // ""' | tr -d '\r')"
if ! is_hex40 "$NEW_BLOB_SHA"; then
  echo "Error: failed to create blob for flake.nix (got sha '$NEW_BLOB_SHA')." >&2
  exit 1
fi

TREE_PAYLOAD="$(jq -nc \
  --arg base_tree "$HEAD_TREE_SHA" \
  --arg sha "$NEW_BLOB_SHA" \
  '{base_tree: $base_tree, tree: [{path: "flake.nix", mode: "100644", type: "blob", sha: $sha}]}')"
NEW_TREE_SHA="$(printf '%s' "$TREE_PAYLOAD" | "$GH_CMD" api --method POST "repos/${GH_REPO}/git/trees" --input - | jq -r '.sha // ""' | tr -d '\r')"
if ! is_hex40 "$NEW_TREE_SHA"; then
  echo "Error: failed to create tree (got sha '$NEW_TREE_SHA')." >&2
  exit 1
fi

COMMIT_PAYLOAD="$(jq -nc \
  --arg message "$COMMIT_MSG" \
  --arg tree "$NEW_TREE_SHA" \
  --arg parent "$HEAD_SHA" \
  '{message: $message, tree: $tree, parents: [$parent]}')"
NEW_COMMIT_SHA="$(printf '%s' "$COMMIT_PAYLOAD" | "$GH_CMD" api --method POST "repos/${GH_REPO}/git/commits" --input - | jq -r '.sha // ""' | tr -d '\r')"
if ! is_hex40 "$NEW_COMMIT_SHA"; then
  echo "Error: failed to create commit (got sha '$NEW_COMMIT_SHA')." >&2
  exit 1
fi

ENCODED_BRANCH="$(jq -r -n --arg b "$HEAD_BRANCH" '$b | split("/") | map(@uri) | join("/")' | tr -d '\r')"
REF_PAYLOAD="$(jq -nc --arg sha "$NEW_COMMIT_SHA" '{sha: $sha, force: false}')"
printf '%s' "$REF_PAYLOAD" | "$GH_CMD" api --method PATCH "repos/${GH_REPO}/git/refs/heads/${ENCODED_BRANCH}" --input - >/dev/null

echo "Pushed commit ${NEW_COMMIT_SHA} to ${HEAD_BRANCH} with vendorHash = \"${EXPECTED_HASH}\"."

if [ "$WRITE_GITHUB_OUTPUT" -eq 1 ] && [ -n "${GITHUB_OUTPUT:-}" ]; then
  echo "commit_sha=${NEW_COMMIT_SHA}" >> "$GITHUB_OUTPUT"
fi

if [ "$SUMMARY" -eq 1 ] && [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  {
    echo "Pushed commit \`${NEW_COMMIT_SHA}\` to \`${HEAD_BRANCH}\` with \`vendorHash = \"${EXPECTED_HASH}\"\` via Git Data API."
    echo ""
  } >> "$GITHUB_STEP_SUMMARY"
fi
