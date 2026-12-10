#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: sync-nix-vendor-hash.sh [options]

Computes the expected Nix vendorHash for flake.nix by running nix build
against a placeholder hash and parsing the resulting fixed-output hash mismatch.

Options:
  --root <dir>       Repository root containing flake.nix (default: .)
  --attr <attr>      Flake attribute for goModules derivation (default: .#default.goModules)
  --write            Update vendorHash in flake.nix when it differs from expected
  --verify           With --write, re-run nix build after updating flake.nix (rolls back on failure)
  --check            Exit 1 if vendorHash is out of date (when --write is not set)
  --summary          Append Markdown summary to $GITHUB_STEP_SUMMARY (and emit ::notice in Actions)
  --github-output    Write current_hash, expected_hash, and changed to $GITHUB_OUTPUT
  -h, --help         Show this help message

Environment:
  NIX_CMD            Nix executable to invoke (default: nix)
  PR_NUMBER          Optional PR number used in workflow run hints
EOF
}

PLACEHOLDER_HASH="sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
ROOT_DIR="."
ATTR=".#default.goModules"
WRITE=0
VERIFY=0
CHECK=0
SUMMARY=0
WRITE_GITHUB_OUTPUT=0
NIX_CMD="${NIX_CMD:-nix}"

while [ "$#" -gt 0 ]; do
  case "$1" in
    --root)
      [ "$#" -ge 2 ] || { echo "Error: --root requires a value." >&2; exit 1; }
      ROOT_DIR="$2"
      shift 2
      ;;
    --attr)
      [ "$#" -ge 2 ] || { echo "Error: --attr requires a value." >&2; exit 1; }
      ATTR="$2"
      shift 2
      ;;
    --write)
      WRITE=1
      shift
      ;;
    --verify)
      VERIFY=1
      shift
      ;;
    --check)
      CHECK=1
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

if [ "$VERIFY" -eq 1 ] && [ "$WRITE" -ne 1 ]; then
  echo "Error: --verify requires --write." >&2
  exit 1
fi

if [ -z "$ROOT_DIR" ] || [ ! -d "$ROOT_DIR" ]; then
  echo "Error: Repository root '$ROOT_DIR' does not exist." >&2
  exit 1
fi

if [ -z "$ATTR" ]; then
  echo "Error: --attr must not be empty." >&2
  exit 1
fi

case "$NIX_CMD" in
  */*)
    if [ ! -x "$NIX_CMD" ]; then
      echo "Error: NIX_CMD '$NIX_CMD' is not executable." >&2
      exit 1
    fi
    case "$NIX_CMD" in
      /*) ;;
      *)
        NIX_CMD="$(cd "$(dirname "$NIX_CMD")" && pwd)/$(basename "$NIX_CMD")"
        ;;
    esac
    ;;
  *)
    if ! command -v "$NIX_CMD" >/dev/null 2>&1; then
      echo "Error: Nix command '$NIX_CMD' is not available." >&2
      exit 1
    fi
    ;;
esac

FLAKE_FILE="${ROOT_DIR%/}/flake.nix"
if [ ! -f "$FLAKE_FILE" ]; then
  echo "Error: '$FLAKE_FILE' does not exist." >&2
  exit 1
fi

CURRENT_HASH="$(tr -d '\r' < "$FLAKE_FILE" | awk '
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

BACKUP_FILE=""
AWK_TMP=""
NIX_LOG=""
VERIFY_LOG=""
RESTORE_BACKUP=0

cleanup() {
  local rc=$?
  if [ "$RESTORE_BACKUP" -eq 1 ] && [ -n "$BACKUP_FILE" ] && [ -f "$BACKUP_FILE" ]; then
    cp "$BACKUP_FILE" "$FLAKE_FILE" || true
  fi
  rm -f "${BACKUP_FILE:-}" "${AWK_TMP:-}" "${NIX_LOG:-}" "${VERIFY_LOG:-}" || true
  return "$rc"
}
trap cleanup EXIT

BACKUP_FILE="$(mktemp)"
NIX_LOG="$(mktemp)"
cp "$FLAKE_FILE" "$BACKUP_FILE"
RESTORE_BACKUP=1

replace_vendor_hash() {
  local new_hash="$1"
  AWK_TMP="$(mktemp)"
  tr -d '\r' < "$FLAKE_FILE" | awk -v new_hash="$new_hash" '
    {
      if (!replaced && $0 ~ /^[[:space:]]*vendorHash[[:space:]]*=[[:space:]]*"[^"]*";[[:space:]]*$/) {
        match($0, /^[[:space:]]*/)
        print substr($0, 1, RLENGTH) "vendorHash = \"" new_hash "\";"
        replaced = 1
        next
      }
      print
    }
    END {
      if (!replaced) {
        exit 2
      }
    }
  ' > "$AWK_TMP"
  cp "$AWK_TMP" "$FLAKE_FILE"
  rm -f "$AWK_TMP"
  AWK_TMP=""
}

replace_vendor_hash "$PLACEHOLDER_HASH"

NIX_EXIT=0
(cd "$ROOT_DIR" && "$NIX_CMD" build --no-link --no-eval-cache "$ATTR") >"$NIX_LOG" 2>&1 || NIX_EXIT=$?
if [ "$NIX_EXIT" -eq 0 ]; then
  echo "Error: expected hash mismatch from nix build with placeholder vendorHash, but command succeeded." >&2
  exit 1
fi

EXPECTED_HASH="$(awk '
  {
    gsub(/\r/, "")
    if (match($0, /got:[[:space:]]*sha256-[A-Za-z0-9+\/]+=*/)) {
      s = substr($0, RSTART, RLENGTH)
      sub(/^got:[[:space:]]*/, "", s)
      hash = s
    }
  }
  END {
    if (hash != "") {
      print hash
    }
  }
' "$NIX_LOG")"

if ! printf '%s' "$EXPECTED_HASH" | grep -Eq '^sha256-[A-Za-z0-9+/]{43}=$' || [ "$EXPECTED_HASH" = "$PLACEHOLDER_HASH" ]; then
  echo "Error: failed to extract expected vendorHash from nix build output (exit $NIX_EXIT):" >&2
  tail -n 40 "$NIX_LOG" >&2 || true
  exit 1
fi

CHANGED="true"
if [ "$CURRENT_HASH" = "$EXPECTED_HASH" ]; then
  CHANGED="false"
fi

if [ "$WRITE" -eq 1 ] && [ "$CHANGED" = "true" ]; then
  replace_vendor_hash "$EXPECTED_HASH"
  if [ "$VERIFY" -eq 1 ]; then
    VERIFY_LOG="$(mktemp)"
    if ! (cd "$ROOT_DIR" && "$NIX_CMD" build --no-link --no-eval-cache "$ATTR") >"$VERIFY_LOG" 2>&1; then
      echo "Error: verification build failed after updating vendorHash to '$EXPECTED_HASH'; restoring flake.nix:" >&2
      tail -n 40 "$VERIFY_LOG" >&2 || true
      exit 1
    fi
  fi
  RESTORE_BACKUP=0
fi

echo "Current vendorHash:  $CURRENT_HASH"
echo "Expected vendorHash: $EXPECTED_HASH"
if [ "$CHANGED" = "false" ]; then
  echo "Status: up to date"
elif [ "$WRITE" -eq 1 ]; then
  echo "Status: updated $FLAKE_FILE"
else
  echo "Status: out of date"
fi

if [ "$WRITE_GITHUB_OUTPUT" -eq 1 ] && [ -n "${GITHUB_OUTPUT:-}" ]; then
  {
    echo "current_hash=$CURRENT_HASH"
    echo "expected_hash=$EXPECTED_HASH"
    echo "changed=$CHANGED"
  } >> "$GITHUB_OUTPUT"
fi

if [ "$SUMMARY" -eq 1 ]; then
  if [ "$CHANGED" = "true" ]; then
    if [ "${GITHUB_ACTIONS:-}" = "true" ] && [ "$WRITE" -eq 0 ]; then
      echo "::notice file=flake.nix,title=Nix vendorHash out of date::Update vendorHash in flake.nix to \"${EXPECTED_HASH}\" (or run the \"Sync Nix vendorHash\" workflow)."
    fi
    if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
      PR_HINT="${PR_NUMBER:-<PR>}"
      {
        echo "### Nix \`vendorHash\` Sync"
        echo ""
        if [ "$WRITE" -eq 1 ]; then
          echo "Updated \`flake.nix\` \`vendorHash\`:"
        else
          echo "\`flake.nix\` \`vendorHash\` is out of date:"
        fi
        echo ""
        echo "- Current: \`${CURRENT_HASH}\`"
        echo "- Expected: \`${EXPECTED_HASH}\`"
        echo ""
        echo '```nix'
        echo "vendorHash = \"${EXPECTED_HASH}\";"
        echo '```'
        if [ "$WRITE" -eq 0 ]; then
          echo ""
          echo "Run the **Sync Nix vendorHash** workflow or invoke:"
          echo ""
          echo '```sh'
          echo "gh workflow run sync-nix-vendor-hash.yml -f pr_number=${PR_HINT}"
          echo '```'
        fi
        echo ""
      } >> "$GITHUB_STEP_SUMMARY"
    fi
  elif [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
    {
      echo "### Nix \`vendorHash\` Sync"
      echo ""
      echo "\`flake.nix\` \`vendorHash\` is already up to date (\`${CURRENT_HASH}\`)."
      echo ""
    } >> "$GITHUB_STEP_SUMMARY"
  fi
fi

if [ "$CHECK" -eq 1 ] && [ "$WRITE" -eq 0 ] && [ "$CHANGED" = "true" ]; then
  exit 1
fi
