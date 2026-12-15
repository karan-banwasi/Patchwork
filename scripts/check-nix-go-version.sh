#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: check-nix-go-version.sh [options]

Checks whether NixOS/nixpkgs on the channel configured in flake.nix has a
newer Go version in the current major.minor series than go.mod.

Options:
  --root <dir>       Repository root containing go.mod and flake.nix (default: .)
  --channel <ref>    Nixpkgs branch/ref override (default: parsed from flake.nix)
  --nix-expr <path>  Read local Nix expression file instead of fetching from GitHub
  --check            Exit 1 when a newer Go version is available in Nixpkgs
  --summary          Append Markdown summary to $GITHUB_STEP_SUMMARY
  --github-output    Write version check outputs to $GITHUB_OUTPUT
  -h, --help         Show this help message
EOF
}

ROOT_DIR="."
CHANNEL_OVERRIDE=""
NIX_EXPR_FILE=""
CHECK=0
SUMMARY=0
WRITE_GITHUB_OUTPUT=0

while [ "$#" -gt 0 ]; do
  case "$1" in
    --root)
      [ "$#" -ge 2 ] || { echo "Error: --root requires a value." >&2; exit 1; }
      ROOT_DIR="$2"
      shift 2
      ;;
    --channel)
      [ "$#" -ge 2 ] || { echo "Error: --channel requires a value." >&2; exit 1; }
      CHANNEL_OVERRIDE="$2"
      shift 2
      ;;
    --nix-expr)
      [ "$#" -ge 2 ] || { echo "Error: --nix-expr requires a value." >&2; exit 1; }
      NIX_EXPR_FILE="$2"
      shift 2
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

if [ -z "$ROOT_DIR" ] || [ ! -d "$ROOT_DIR" ]; then
  echo "Error: Repository root '$ROOT_DIR' does not exist." >&2
  exit 1
fi

GO_MOD_FILE="${ROOT_DIR%/}/go.mod"
if [ ! -f "$GO_MOD_FILE" ]; then
  echo "Error: '$GO_MOD_FILE' does not exist." >&2
  exit 1
fi

CURRENT_VERSION="$(tr -d '\r' < "$GO_MOD_FILE" | awk '
  /^go[[:space:]]+[0-9]+\.[0-9]+(\.[0-9]+)?([[:space:]]|$)/ {
    print $2
    found = 1
    exit
  }
  END {
    if (!found) {
      exit 2
    }
  }
')" || {
  echo "Error: failed to parse Go version from '$GO_MOD_FILE'." >&2
  exit 1
}

if ! printf '%s' "$CURRENT_VERSION" | grep -Eq '^[0-9]+\.[0-9]+(\.[0-9]+)?$'; then
  echo "Error: invalid Go version '$CURRENT_VERSION' in '$GO_MOD_FILE'." >&2
  exit 1
fi

GO_SERIES="$(printf '%s' "$CURRENT_VERSION" | awk -F. '{ print $1 "." $2 }')"

if [ -n "$CHANNEL_OVERRIDE" ]; then
  NIXPKGS_CHANNEL="$CHANNEL_OVERRIDE"
else
  FLAKE_FILE="${ROOT_DIR%/}/flake.nix"
  if [ ! -f "$FLAKE_FILE" ]; then
    echo "Error: '$FLAKE_FILE' does not exist." >&2
    exit 1
  fi
  NIXPKGS_CHANNEL="$(tr -d '\r' < "$FLAKE_FILE" | awk '
    {
      if (match($0, /github:NixOS\/nixpkgs\/[A-Za-z0-9._\/-]+/)) {
        s = substr($0, RSTART, RLENGTH)
        sub(/^github:NixOS\/nixpkgs\//, "", s)
        print s
        found = 1
        exit
      }
    }
    END {
      if (!found) {
        exit 2
      }
    }
  ')" || {
    echo "Error: failed to parse Nixpkgs channel from '$FLAKE_FILE'." >&2
    exit 1
  }
fi

if [ -z "$NIXPKGS_CHANNEL" ] || ! printf '%s' "$NIXPKGS_CHANNEL" | grep -Eq '^[A-Za-z0-9._/-]+$'; then
  echo "Error: Invalid Nixpkgs channel '$NIXPKGS_CHANNEL'." >&2
  exit 1
fi

case "$NIXPKGS_CHANNEL" in
  -*|/*|*..*|*/)
    echo "Error: Invalid Nixpkgs channel '$NIXPKGS_CHANNEL'." >&2
    exit 1
    ;;
esac

if [ -n "$NIX_EXPR_FILE" ]; then
  if [ ! -f "$NIX_EXPR_FILE" ]; then
    echo "Error: Nix expression file '$NIX_EXPR_FILE' does not exist." >&2
    exit 1
  fi
  NIX_EXPR_CONTENT="$(tr -d '\r' < "$NIX_EXPR_FILE")"
else
  NIX_URL="https://raw.githubusercontent.com/NixOS/nixpkgs/${NIXPKGS_CHANNEL}/pkgs/development/compilers/go/${GO_SERIES}.nix"
  NIX_EXPR_CONTENT="$(curl -fsSL --retry 3 --retry-delay 2 --max-time 30 "$NIX_URL" | tr -d '\r')" || {
    echo "Error: failed to fetch '$NIX_URL'." >&2
    exit 1
  }
fi

NIX_VERSION="$(printf '%s\n' "$NIX_EXPR_CONTENT" | awk '
  /^[[:space:]]*version[[:space:]]*=[[:space:]]*"[^"]+";/ {
    val = $0
    sub(/^[[:space:]]*version[[:space:]]*=[[:space:]]*"/, "", val)
    sub(/";.*$/, "", val)
    print val
    found = 1
    exit
  }
  END {
    if (!found) {
      exit 2
    }
  }
')" || {
  echo "Error: failed to parse Go version from Nixpkgs expression." >&2
  exit 1
}

if ! printf '%s' "$NIX_VERSION" | grep -Eq '^[0-9]+\.[0-9]+(\.[0-9]+)?$'; then
  echo "Error: invalid Go version '$NIX_VERSION' in Nixpkgs expression." >&2
  exit 1
fi

CMP="$(awk -v nix_ver="$NIX_VERSION" -v cur_ver="$CURRENT_VERSION" '
  BEGIN {
    n1 = split(nix_ver, a, ".")
    n2 = split(cur_ver, b, ".")
    for (i = 1; i <= 3; i++) {
      va = (i <= n1 ? a[i] + 0 : 0)
      vb = (i <= n2 ? b[i] + 0 : 0)
      if (va > vb) {
        print 1
        exit
      }
      if (va < vb) {
        print -1
        exit
      }
    }
    print 0
  }
')"

UPDATE_AVAILABLE="false"
STATUS="up to date"
if [ "$CMP" -eq 1 ]; then
  UPDATE_AVAILABLE="true"
  STATUS="update available"
elif [ "$CMP" -eq -1 ]; then
  STATUS="nixpkgs behind go.mod"
fi

echo "Current go.mod Go version: $CURRENT_VERSION"
echo "Go release series:         $GO_SERIES"
echo "Nixpkgs channel:           $NIXPKGS_CHANNEL"
echo "Nixpkgs Go version:        $NIX_VERSION"
echo "Status:                    $STATUS"

if [ "$WRITE_GITHUB_OUTPUT" -eq 1 ] && [ -n "${GITHUB_OUTPUT:-}" ]; then
  {
    echo "current_version=$CURRENT_VERSION"
    echo "nix_version=$NIX_VERSION"
    echo "go_series=$GO_SERIES"
    echo "nixpkgs_channel=$NIXPKGS_CHANNEL"
    echo "update_available=$UPDATE_AVAILABLE"
  } >> "$GITHUB_OUTPUT"
fi

if [ "$SUMMARY" -eq 1 ] && [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  {
    echo "### Nixpkgs Go Version Check"
    echo ""
    echo "| Field | Value |"
    echo "| --- | --- |"
    echo "| \`go.mod\` version | \`${CURRENT_VERSION}\` |"
    echo "| Go series | \`${GO_SERIES}\` |"
    echo "| Nixpkgs channel | \`${NIXPKGS_CHANNEL}\` |"
    echo "| Nixpkgs version | \`${NIX_VERSION}\` |"
    echo "| Status | ${STATUS} |"
    echo ""
  } >> "$GITHUB_STEP_SUMMARY"
fi

if [ "$CHECK" -eq 1 ] && [ "$UPDATE_AVAILABLE" = "true" ]; then
  exit 1
fi
