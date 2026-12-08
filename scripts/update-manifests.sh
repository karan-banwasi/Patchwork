#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: update-manifests.sh --version <ver> (--sha256sums <file> | --sha-x64 <sha256> --sha-arm64 <sha256> --sha-darwin-arm64 <sha256> --sha-darwin-amd64 <sha256> --sha-linux-arm64 <sha256> --sha-linux-amd64 <sha256>) [options]

Required:
  --version <ver>            Package version (e.g. 0.4.0)
  --sha256sums <file>        Path to SHA256SUMS file used to populate any unset --sha-* values
  --sha-x64 <sha256>         64-bit Windows binary (pw.exe) SHA-256 hex digest
  --sha-arm64 <sha256>       ARM64 Windows binary (pw-arm64.exe) SHA-256 hex digest
  --sha-darwin-arm64 <sha>   macOS ARM64 binary (pw-darwin-arm64) SHA-256 hex digest
  --sha-darwin-amd64 <sha>   macOS AMD64 binary (pw-darwin-amd64) SHA-256 hex digest
  --sha-linux-arm64 <sha>    Linux ARM64 binary (pw-linux-arm64) SHA-256 hex digest
  --sha-linux-amd64 <sha>    Linux AMD64 binary (pw-linux-amd64) SHA-256 hex digest

Optional:
  --tag <tag>                Release git tag (default: v<version>)
  --repo <owner/repo>        GitHub repository slug (default: karan-banwasi/Patchwork)
  --root <dir>               Repository root containing Formula/, bucket/, winget/, flake.nix (default: .)
  --tarball-sha <sha>        Deprecated; accepted for compatibility and validated if provided
  -h, --help                 Show this help message
EOF
}

VERSION=""
TAG=""
SHA_X64=""
SHA_ARM64=""
SHA_DARWIN_ARM64=""
SHA_DARWIN_AMD64=""
SHA_LINUX_ARM64=""
SHA_LINUX_AMD64=""
SHA256SUMS_FILE=""
TARBALL_SHA=""
REPO="karan-banwasi/Patchwork"
ROOT="."

while [ "$#" -gt 0 ]; do
  case "$1" in
    --version)
      [ "$#" -ge 2 ] || { echo "Error: --version requires a value." >&2; exit 1; }
      VERSION="$2"
      shift 2
      ;;
    --tag)
      [ "$#" -ge 2 ] || { echo "Error: --tag requires a value." >&2; exit 1; }
      TAG="$2"
      shift 2
      ;;
    --sha-x64)
      [ "$#" -ge 2 ] || { echo "Error: --sha-x64 requires a value." >&2; exit 1; }
      SHA_X64="$2"
      shift 2
      ;;
    --sha-arm64)
      [ "$#" -ge 2 ] || { echo "Error: --sha-arm64 requires a value." >&2; exit 1; }
      SHA_ARM64="$2"
      shift 2
      ;;
    --sha-darwin-arm64)
      [ "$#" -ge 2 ] || { echo "Error: --sha-darwin-arm64 requires a value." >&2; exit 1; }
      SHA_DARWIN_ARM64="$2"
      shift 2
      ;;
    --sha-darwin-amd64)
      [ "$#" -ge 2 ] || { echo "Error: --sha-darwin-amd64 requires a value." >&2; exit 1; }
      SHA_DARWIN_AMD64="$2"
      shift 2
      ;;
    --sha-linux-arm64)
      [ "$#" -ge 2 ] || { echo "Error: --sha-linux-arm64 requires a value." >&2; exit 1; }
      SHA_LINUX_ARM64="$2"
      shift 2
      ;;
    --sha-linux-amd64)
      [ "$#" -ge 2 ] || { echo "Error: --sha-linux-amd64 requires a value." >&2; exit 1; }
      SHA_LINUX_AMD64="$2"
      shift 2
      ;;
    --sha256sums)
      [ "$#" -ge 2 ] || { echo "Error: --sha256sums requires a value." >&2; exit 1; }
      SHA256SUMS_FILE="$2"
      shift 2
      ;;
    --tarball-sha)
      [ "$#" -ge 2 ] || { echo "Error: --tarball-sha requires a value." >&2; exit 1; }
      TARBALL_SHA="$2"
      shift 2
      ;;
    --repo)
      [ "$#" -ge 2 ] || { echo "Error: --repo requires a value." >&2; exit 1; }
      REPO="$2"
      shift 2
      ;;
    --root)
      [ "$#" -ge 2 ] || { echo "Error: --root requires a value." >&2; exit 1; }
      ROOT="$2"
      shift 2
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

if [ -z "$VERSION" ]; then
  echo "Error: --version is required." >&2
  exit 1
fi
VERSION="${VERSION#v}"
ver_re='^[0-9]+(\.[0-9]+)*([+-][0-9A-Za-z.-]+)?$'
if [[ ! "$VERSION" =~ $ver_re ]]; then
  echo "Error: Invalid --version '$VERSION'." >&2
  exit 1
fi

if [ -z "$TAG" ]; then
  TAG="v${VERSION}"
fi
tag_re='^[A-Za-z0-9._+-]+$'
if [[ ! "$TAG" =~ $tag_re ]]; then
  echo "Error: Invalid --tag '$TAG'." >&2
  exit 1
fi

repo_re='^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$'
if [[ ! "$REPO" =~ $repo_re ]]; then
  echo "Error: Invalid --repo '$REPO' (expected owner/repo)." >&2
  exit 1
fi

validate_sha256() {
  local name="$1"
  local val="$2"
  local sha_re='^[0-9a-fA-F]{64}$'
  if [ -z "$val" ]; then
    echo "Error: $name is required." >&2
    exit 1
  fi
  if [[ ! "$val" =~ $sha_re ]]; then
    echo "Error: Invalid $name '$val' (expected 64 hex characters)." >&2
    exit 1
  fi
}

if [ -n "$SHA256SUMS_FILE" ]; then
  if [ ! -f "$SHA256SUMS_FILE" ]; then
    echo "Error: SHA256SUMS file '$SHA256SUMS_FILE' does not exist." >&2
    exit 1
  fi
  while IFS= read -r raw_line || [ -n "$raw_line" ]; do
    line="${raw_line%$'\r'}"
    case "$line" in
      ""|\#*)
        continue
        ;;
    esac
    if [[ "$line" =~ ^([0-9a-fA-F]{64})[[:space:]]+\*?(\./|\.\\)?(.+)$ ]]; then
      sum_hash="${BASH_REMATCH[1]}"
      sum_name="${BASH_REMATCH[3]}"
      sum_name="${sum_name##*/}"
      sum_name="${sum_name##*\\}"
      case "$sum_name" in
        pw.exe)
          [ -n "$SHA_X64" ] || SHA_X64="$sum_hash"
          ;;
        pw-arm64.exe)
          [ -n "$SHA_ARM64" ] || SHA_ARM64="$sum_hash"
          ;;
        pw-darwin-arm64)
          [ -n "$SHA_DARWIN_ARM64" ] || SHA_DARWIN_ARM64="$sum_hash"
          ;;
        pw-darwin-amd64)
          [ -n "$SHA_DARWIN_AMD64" ] || SHA_DARWIN_AMD64="$sum_hash"
          ;;
        pw-linux-arm64)
          [ -n "$SHA_LINUX_ARM64" ] || SHA_LINUX_ARM64="$sum_hash"
          ;;
        pw-linux-amd64)
          [ -n "$SHA_LINUX_AMD64" ] || SHA_LINUX_AMD64="$sum_hash"
          ;;
      esac
    fi
  done < "$SHA256SUMS_FILE"
fi

validate_sha256 "--sha-x64" "$SHA_X64"
validate_sha256 "--sha-arm64" "$SHA_ARM64"
validate_sha256 "--sha-darwin-arm64" "$SHA_DARWIN_ARM64"
validate_sha256 "--sha-darwin-amd64" "$SHA_DARWIN_AMD64"
validate_sha256 "--sha-linux-arm64" "$SHA_LINUX_ARM64"
validate_sha256 "--sha-linux-amd64" "$SHA_LINUX_AMD64"
if [ -n "$TARBALL_SHA" ]; then
  validate_sha256 "--tarball-sha" "$TARBALL_SHA"
fi

if [ -z "$ROOT" ]; then
  echo "Error: --root must not be empty." >&2
  exit 1
fi
if [ "$ROOT" != "/" ]; then
  ROOT="${ROOT%/}"
fi
if [ ! -d "$ROOT" ]; then
  echo "Error: Root directory '$ROOT' does not exist." >&2
  exit 1
fi
if [ "$ROOT" = "/" ]; then
  PREFIX=""
else
  PREFIX="$ROOT"
fi

FORMULA_FILE="${PREFIX}/Formula/pw.rb"
SCOOP_FILE="${PREFIX}/bucket/pw.json"
WINGET_VER_FILE="${PREFIX}/winget/KaranBanwasi.Patchwork.yaml"
WINGET_LOCALE_FILE="${PREFIX}/winget/KaranBanwasi.Patchwork.locale.en-US.yaml"
WINGET_INST_FILE="${PREFIX}/winget/KaranBanwasi.Patchwork.installer.yaml"
FLAKE_FILE="${PREFIX}/flake.nix"

for target in \
  "$FORMULA_FILE" \
  "$SCOOP_FILE" \
  "$WINGET_VER_FILE" \
  "$WINGET_LOCALE_FILE" \
  "$WINGET_INST_FILE" \
  "$FLAKE_FILE"; do
  if [ ! -f "$target" ]; then
    echo "Error: Required manifest file '$target' does not exist." >&2
    exit 1
  fi
done

TMP_FILES=()
cleanup() {
  local f
  for f in "${TMP_FILES[@]+"${TMP_FILES[@]}"}"; do
    rm -f "$f"
  done
}
trap cleanup EXIT

make_tmp() {
  local target="$1"
  local tmp
  tmp="$(mktemp "${target}.tmp.XXXXXX")"
  TMP_FILES+=("$tmp")
  printf '%s' "$tmp"
}

commit_tmp() {
  local tmp="$1"
  local target="$2"
  chmod 0644 "$tmp"
  mv -f "$tmp" "$target"
}

URL_X64="https://github.com/${REPO}/releases/download/${TAG}/pw.exe"
URL_ARM64="https://github.com/${REPO}/releases/download/${TAG}/pw-arm64.exe"
URL_DARWIN_ARM64="https://github.com/${REPO}/releases/download/${TAG}/pw-darwin-arm64"
URL_DARWIN_AMD64="https://github.com/${REPO}/releases/download/${TAG}/pw-darwin-amd64"
URL_LINUX_ARM64="https://github.com/${REPO}/releases/download/${TAG}/pw-linux-arm64"
URL_LINUX_AMD64="https://github.com/${REPO}/releases/download/${TAG}/pw-linux-amd64"
SHA_X64_LOWER="$(printf '%s' "$SHA_X64" | tr '[:upper:]' '[:lower:]')"
SHA_ARM64_LOWER="$(printf '%s' "$SHA_ARM64" | tr '[:upper:]' '[:lower:]')"
SHA_DARWIN_ARM64_LOWER="$(printf '%s' "$SHA_DARWIN_ARM64" | tr '[:upper:]' '[:lower:]')"
SHA_DARWIN_AMD64_LOWER="$(printf '%s' "$SHA_DARWIN_AMD64" | tr '[:upper:]' '[:lower:]')"
SHA_LINUX_ARM64_LOWER="$(printf '%s' "$SHA_LINUX_ARM64" | tr '[:upper:]' '[:lower:]')"
SHA_LINUX_AMD64_LOWER="$(printf '%s' "$SHA_LINUX_AMD64" | tr '[:upper:]' '[:lower:]')"
SHA_X64_UPPER="$(printf '%s' "$SHA_X64" | tr '[:lower:]' '[:upper:]')"
SHA_ARM64_UPPER="$(printf '%s' "$SHA_ARM64" | tr '[:lower:]' '[:upper:]')"
RELEASE_NOTES_URL="https://github.com/${REPO}/releases/tag/${TAG}"

# 1. Update Homebrew Formula (Formula/pw.rb)
formula_tmp="$(make_tmp "$FORMULA_FILE")"
tr -d '\r' < "$FORMULA_FILE" | awk \
  -v ver="$VERSION" \
  -v url_darwin_arm64="$URL_DARWIN_ARM64" \
  -v sha_darwin_arm64="$SHA_DARWIN_ARM64_LOWER" \
  -v url_darwin_amd64="$URL_DARWIN_AMD64" \
  -v sha_darwin_amd64="$SHA_DARWIN_AMD64_LOWER" \
  -v url_linux_arm64="$URL_LINUX_ARM64" \
  -v sha_linux_arm64="$SHA_LINUX_ARM64_LOWER" \
  -v url_linux_amd64="$URL_LINUX_AMD64" \
  -v sha_linux_amd64="$SHA_LINUX_AMD64_LOWER" '
  {
    if (!found_ver && $0 ~ /^[[:space:]]*version[[:space:]]+"/) {
      match($0, /^[[:space:]]*/)
      print substr($0, 1, RLENGTH) "version \"" ver "\""
      found_ver = 1
      next
    }
    if ($0 ~ /^[[:space:]]*on_macos[[:space:]]+do([[:space:]]|$)/) {
      os = "macos"
      arch = ""
      print
      next
    }
    if ($0 ~ /^[[:space:]]*on_linux[[:space:]]+do([[:space:]]|$)/) {
      os = "linux"
      arch = ""
      print
      next
    }
    if ($0 ~ /^[[:space:]]*on_arm[[:space:]]+do([[:space:]]|$)/) {
      arch = "arm"
      print
      next
    }
    if ($0 ~ /^[[:space:]]*on_intel[[:space:]]+do([[:space:]]|$)/) {
      arch = "intel"
      print
      next
    }
    if ($0 ~ /^[[:space:]]*(head|def)[[:space:]]+/) {
      os = ""
      arch = ""
      print
      next
    }
    if (os != "" && arch != "" && $0 ~ /^[[:space:]]*url[[:space:]]+"/) {
      match($0, /^[[:space:]]*/)
      indent = substr($0, 1, RLENGTH)
      if (os == "macos" && arch == "arm") {
        print indent "url \"" url_darwin_arm64 "\", using: :nounzip"
        found_url_macos_arm = 1
        next
      }
      if (os == "macos" && arch == "intel") {
        print indent "url \"" url_darwin_amd64 "\", using: :nounzip"
        found_url_macos_intel = 1
        next
      }
      if (os == "linux" && arch == "arm") {
        print indent "url \"" url_linux_arm64 "\", using: :nounzip"
        found_url_linux_arm = 1
        next
      }
      if (os == "linux" && arch == "intel") {
        print indent "url \"" url_linux_amd64 "\", using: :nounzip"
        found_url_linux_intel = 1
        next
      }
    }
    if (os != "" && arch != "" && $0 ~ /^[[:space:]]*sha256[[:space:]]+"/) {
      match($0, /^[[:space:]]*/)
      indent = substr($0, 1, RLENGTH)
      if (os == "macos" && arch == "arm") {
        print indent "sha256 \"" sha_darwin_arm64 "\""
        found_sha_macos_arm = 1
        next
      }
      if (os == "macos" && arch == "intel") {
        print indent "sha256 \"" sha_darwin_amd64 "\""
        found_sha_macos_intel = 1
        next
      }
      if (os == "linux" && arch == "arm") {
        print indent "sha256 \"" sha_linux_arm64 "\""
        found_sha_linux_arm = 1
        next
      }
      if (os == "linux" && arch == "intel") {
        print indent "sha256 \"" sha_linux_amd64 "\""
        found_sha_linux_intel = 1
        next
      }
    }
    print
  }
  END {
    if (!found_ver ||
        !found_url_macos_arm || !found_sha_macos_arm ||
        !found_url_macos_intel || !found_sha_macos_intel ||
        !found_url_linux_arm || !found_sha_linux_arm ||
        !found_url_linux_intel || !found_sha_linux_intel) {
      exit 2
    }
  }
' > "$formula_tmp" || {
  echo "Error: Failed to update version/url/sha256 entries in '$FORMULA_FILE'." >&2
  exit 1
}
commit_tmp "$formula_tmp" "$FORMULA_FILE"

# 2. Update Scoop bucket manifest (bucket/pw.json)
scoop_tmp="$(make_tmp "$SCOOP_FILE")"
if command -v jq >/dev/null 2>&1; then
  jq --indent 4 \
    --arg ver "$VERSION" \
    --arg url64 "$URL_X64" \
    --arg hash64 "$SHA_X64_LOWER" \
    --arg urlarm "$URL_ARM64" \
    --arg hasharm "$SHA_ARM64_LOWER" \
    '.version = $ver | .architecture["64bit"].url = $url64 | .architecture["64bit"].hash = $hash64 | .architecture.arm64.url = $urlarm | .architecture.arm64.hash = $hasharm' \
    < "$SCOOP_FILE" | tr -d '\r' > "$scoop_tmp"
elif command -v node >/dev/null 2>&1 && node -e 'process.exit(0)' >/dev/null 2>&1; then
  node -e '
    const fs = require("fs");
    const [ver, url64, hash64, urlArm, hashArm] = process.argv.slice(1);
    const data = JSON.parse(fs.readFileSync(0, "utf8").replace(/^\uFEFF/, ""));
    if (!data.architecture || !data.architecture["64bit"] || !data.architecture.arm64) {
      throw new Error("missing architecture keys in Scoop manifest");
    }
    data.version = ver;
    data.architecture["64bit"].url = url64;
    data.architecture["64bit"].hash = hash64;
    data.architecture.arm64.url = urlArm;
    data.architecture.arm64.hash = hashArm;
    process.stdout.write(JSON.stringify(data, null, 4) + "\n");
  ' "$VERSION" "$URL_X64" "$SHA_X64_LOWER" "$URL_ARM64" "$SHA_ARM64_LOWER" < "$SCOOP_FILE" | tr -d '\r' > "$scoop_tmp"
elif command -v python3 >/dev/null 2>&1 && python3 -c 'import json' >/dev/null 2>&1; then
  python3 -c '
import json, sys
ver, url64, hash64, url_arm, hash_arm = sys.argv[1:6]
data = json.load(sys.stdin)
data["version"] = ver
data["architecture"]["64bit"]["url"] = url64
data["architecture"]["64bit"]["hash"] = hash64
data["architecture"]["arm64"]["url"] = url_arm
data["architecture"]["arm64"]["hash"] = hash_arm
sys.stdout.buffer.write((json.dumps(data, indent=4) + "\n").encode("utf-8"))
' "$VERSION" "$URL_X64" "$SHA_X64_LOWER" "$URL_ARM64" "$SHA_ARM64_LOWER" < "$SCOOP_FILE" | tr -d '\r' > "$scoop_tmp"
else
  echo "Error: A working JSON processor ('jq', 'node', or 'python3') is required to update '$SCOOP_FILE'." >&2
  exit 1
fi
commit_tmp "$scoop_tmp" "$SCOOP_FILE"

# 3. Update Winget version manifest (winget/KaranBanwasi.Patchwork.yaml)
winget_ver_tmp="$(make_tmp "$WINGET_VER_FILE")"
tr -d '\r' < "$WINGET_VER_FILE" | awk -v ver="$VERSION" '
  {
    if (!found_ver && $0 ~ /^PackageVersion:[[:space:]]*/) {
      print "PackageVersion: " ver
      found_ver = 1
      next
    }
    print
  }
  END {
    if (!found_ver) {
      exit 2
    }
  }
' > "$winget_ver_tmp" || {
  echo "Error: Failed to update PackageVersion in '$WINGET_VER_FILE'." >&2
  exit 1
}
commit_tmp "$winget_ver_tmp" "$WINGET_VER_FILE"

# 4. Update Winget defaultLocale manifest (winget/KaranBanwasi.Patchwork.locale.en-US.yaml)
winget_locale_tmp="$(make_tmp "$WINGET_LOCALE_FILE")"
tr -d '\r' < "$WINGET_LOCALE_FILE" | awk -v ver="$VERSION" -v notes="$RELEASE_NOTES_URL" '
  {
    if (!found_ver && $0 ~ /^PackageVersion:[[:space:]]*/) {
      print "PackageVersion: " ver
      found_ver = 1
      next
    }
    if (!found_notes && $0 ~ /^ReleaseNotesUrl:[[:space:]]*/) {
      print "ReleaseNotesUrl: " notes
      found_notes = 1
      next
    }
    print
  }
  END {
    if (!found_ver || !found_notes) {
      exit 2
    }
  }
' > "$winget_locale_tmp" || {
  echo "Error: Failed to update PackageVersion/ReleaseNotesUrl in '$WINGET_LOCALE_FILE'." >&2
  exit 1
}
commit_tmp "$winget_locale_tmp" "$WINGET_LOCALE_FILE"

# 5. Update Winget installer manifest (winget/KaranBanwasi.Patchwork.installer.yaml)
winget_inst_tmp="$(make_tmp "$WINGET_INST_FILE")"
tr -d '\r' < "$WINGET_INST_FILE" | awk \
  -v ver="$VERSION" \
  -v url_x64="$URL_X64" \
  -v sha_x64="$SHA_X64_UPPER" \
  -v url_arm64="$URL_ARM64" \
  -v sha_arm64="$SHA_ARM64_UPPER" '
  {
    if (!found_ver && $0 ~ /^PackageVersion:[[:space:]]*/) {
      print "PackageVersion: " ver
      found_ver = 1
      next
    }
    if ($0 ~ /^[[:space:]]*-[[:space:]]*Architecture:[[:space:]]*/) {
      if ($0 ~ /Architecture:[[:space:]]*x64([[:space:]]|$)/) {
        arch = "x64"
      } else if ($0 ~ /Architecture:[[:space:]]*arm64([[:space:]]|$)/) {
        arch = "arm64"
      } else {
        arch = ""
      }
      print
      next
    }
    if ($0 ~ /^[[:space:]]*InstallerUrl:[[:space:]]*/) {
      match($0, /^[[:space:]]*/)
      indent = substr($0, 1, RLENGTH)
      if (arch == "x64" && !found_x64_url) {
        print indent "InstallerUrl: " url_x64
        found_x64_url = 1
        next
      }
      if (arch == "arm64" && !found_arm64_url) {
        print indent "InstallerUrl: " url_arm64
        found_arm64_url = 1
        next
      }
    }
    if ($0 ~ /^[[:space:]]*InstallerSha256:[[:space:]]*/) {
      match($0, /^[[:space:]]*/)
      indent = substr($0, 1, RLENGTH)
      if (arch == "x64" && !found_x64_sha) {
        print indent "InstallerSha256: " sha_x64
        found_x64_sha = 1
        next
      }
      if (arch == "arm64" && !found_arm64_sha) {
        print indent "InstallerSha256: " sha_arm64
        found_arm64_sha = 1
        next
      }
    }
    print
  }
  END {
    if (!found_ver || !found_x64_url || !found_x64_sha || !found_arm64_url || !found_arm64_sha) {
      exit 2
    }
  }
' > "$winget_inst_tmp" || {
  echo "Error: Failed to update installer fields in '$WINGET_INST_FILE'." >&2
  exit 1
}
commit_tmp "$winget_inst_tmp" "$WINGET_INST_FILE"

# 6. Update Nix flake package version (flake.nix)
flake_tmp="$(make_tmp "$FLAKE_FILE")"
tr -d '\r' < "$FLAKE_FILE" | awk -v ver="$VERSION" '
  {
    if ($0 ~ /packages[[:space:]]*=[[:space:]]*forAllSystems/) {
      in_packages = 1
    }
    if (in_packages && !found_ver && $0 ~ /^[[:space:]]*version[[:space:]]*=[[:space:]]*"[^"]*";[[:space:]]*$/) {
      match($0, /^[[:space:]]*/)
      print substr($0, 1, RLENGTH) "version = \"" ver "\";"
      found_ver = 1
      next
    }
    print
  }
  END {
    if (!found_ver) {
      exit 2
    }
  }
' > "$flake_tmp" || {
  echo "Error: Failed to update version in '$FLAKE_FILE'." >&2
  exit 1
}
commit_tmp "$flake_tmp" "$FLAKE_FILE"
