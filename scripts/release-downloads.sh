#!/usr/bin/env bash
set -euo pipefail

usage() {
  cat <<'EOF'
Usage: release-downloads.sh [options]

Aggregate GitHub Release binary download counts for Patchwork.

Options:
  --repo <owner/repo>      GitHub repository slug (default: karan-banwasi/Patchwork)
  --input <json-file>      Read releases JSON from a file instead of querying GitHub
  --format <fmt>           Stdout format: table, markdown, or json (default: table)
  --out-json <path>        Write aggregated JSON summary to path
  --out-markdown <path>    Write Markdown report to path
  -h, --help               Show this help message
EOF
}

REPO="karan-banwasi/Patchwork"
INPUT_FILE=""
FORMAT="table"
OUT_JSON=""
OUT_MARKDOWN=""

while [ "$#" -gt 0 ]; do
  case "$1" in
    --repo)
      [ "$#" -ge 2 ] || { echo "Error: --repo requires a value." >&2; exit 1; }
      REPO="$2"
      shift 2
      ;;
    --input)
      [ "$#" -ge 2 ] || { echo "Error: --input requires a value." >&2; exit 1; }
      INPUT_FILE="$2"
      shift 2
      ;;
    --format)
      [ "$#" -ge 2 ] || { echo "Error: --format requires a value." >&2; exit 1; }
      FORMAT="$2"
      shift 2
      ;;
    --out-json)
      [ "$#" -ge 2 ] || { echo "Error: --out-json requires a value." >&2; exit 1; }
      OUT_JSON="$2"
      shift 2
      ;;
    --out-markdown)
      [ "$#" -ge 2 ] || { echo "Error: --out-markdown requires a value." >&2; exit 1; }
      OUT_MARKDOWN="$2"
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

repo_re='^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$'
if [[ ! "$REPO" =~ $repo_re ]]; then
  echo "Error: Invalid --repo '$REPO' (expected owner/repo)." >&2
  exit 1
fi

case "$FORMAT" in
  table|markdown|json)
    ;;
  *)
    echo "Error: Invalid --format '$FORMAT' (must be table, markdown, or json)." >&2
    exit 1
    ;;
esac

TMP_FILES=()
cleanup() {
  local f
  for f in "${TMP_FILES[@]+"${TMP_FILES[@]}"}"; do
    rm -f "$f"
  done
}
trap cleanup EXIT

if [ -n "$INPUT_FILE" ]; then
  if [ ! -f "$INPUT_FILE" ]; then
    echo "Error: Input file '$INPUT_FILE' does not exist." >&2
    exit 1
  fi
  RAW_JSON="$INPUT_FILE"
else
  RAW_JSON="$(mktemp "${TMPDIR:-/tmp}/patchwork-releases.XXXXXX")"
  TMP_FILES+=("$RAW_JSON")
  fetched=0
  if command -v gh >/dev/null 2>&1; then
    if gh api --paginate --slurp "repos/${REPO}/releases?per_page=100" > "$RAW_JSON" 2>/dev/null; then
      fetched=1
    fi
  fi
  if [ "$fetched" -eq 0 ]; then
    if ! command -v curl >/dev/null 2>&1; then
      echo "Error: Either an authenticated 'gh' CLI or 'curl' is required to query GitHub releases." >&2
      exit 1
    fi
    curl_args=(-fsSL -H "Accept: application/vnd.github+json" -H "User-Agent: patchwork-release-stats")
    token="${GH_TOKEN:-${GITHUB_TOKEN:-}}"
    if [ -n "$token" ]; then
      curl_args+=(-H "Authorization: Bearer ${token}")
    fi
    curl "${curl_args[@]}" "https://api.github.com/repos/${REPO}/releases?per_page=100" > "$RAW_JSON"
  fi
fi

if command -v node >/dev/null 2>&1 && node -e 'process.exit(0)' >/dev/null 2>&1; then
  node -e '
    const fs = require("fs");
    const path = require("path");

    const [repo, format, outJsonPath, outMarkdownPath] = process.argv.slice(1);
    const rawText = fs.readFileSync(0, "utf8").replace(/^\uFEFF/, "").trim();
    const parsed = rawText ? JSON.parse(rawText) : [];

    if (!Array.isArray(parsed)) {
      throw new Error("Expected GitHub releases payload to be a JSON array.");
    }

    const rawReleases = [];
    for (const item of parsed) {
      if (Array.isArray(item)) {
        for (const inner of item) {
          if (inner && typeof inner === "object" && !Array.isArray(inner)) {
            rawReleases.push(inner);
          }
        }
      } else if (item && typeof item === "object") {
        rawReleases.push(item);
      }
    }

    const PLATFORMS = [
      "windows/amd64",
      "windows/arm64",
      "darwin/arm64",
      "darwin/amd64",
      "linux/amd64",
      "linux/arm64",
    ];
    const ASSET_TO_PLATFORM = {
      "pw.exe": "windows/amd64",
      "pw-windows-amd64.exe": "windows/amd64",
      "pw-arm64.exe": "windows/arm64",
      "pw-windows-arm64.exe": "windows/arm64",
      "pw-darwin-arm64": "darwin/arm64",
      "pw-darwin-amd64": "darwin/amd64",
      "pw-linux-amd64": "linux/amd64",
      "pw-linux-arm64": "linux/arm64",
    };

    const newPlatformMap = () => ({
      "windows/amd64": 0,
      "windows/arm64": 0,
      "darwin/arm64": 0,
      "darwin/amd64": 0,
      "linux/amd64": 0,
      "linux/arm64": 0,
    });

    const byOS = { windows: 0, darwin: 0, linux: 0 };
    const byPlatform = newPlatformMap();
    let totalBinaryDownloads = 0;
    const releases = [];

    for (const rel of rawReleases) {
      if (rel.draft === true) continue;
      const tag = typeof rel.tag_name === "string" ? rel.tag_name : "";
      if (!tag) continue;

      const publishedAt = typeof rel.published_at === "string" && rel.published_at
        ? rel.published_at
        : (typeof rel.created_at === "string" ? rel.created_at : "");
      const prerelease = Boolean(rel.prerelease);
      const platforms = newPlatformMap();
      let relTotal = 0;

      const assets = Array.isArray(rel.assets) ? rel.assets : [];
      for (const asset of assets) {
        if (!asset || typeof asset.name !== "string") continue;
        const plat = ASSET_TO_PLATFORM[asset.name];
        if (!plat) continue;
        const count = Number.isFinite(Number(asset.download_count)) && Number(asset.download_count) > 0
          ? Math.trunc(Number(asset.download_count))
          : 0;
        platforms[plat] += count;
        byPlatform[plat] += count;
        const osName = plat.split("/")[0];
        byOS[osName] += count;
        relTotal += count;
        totalBinaryDownloads += count;
      }

      releases.push({
        tag,
        published_at: publishedAt,
        prerelease,
        total_downloads: relTotal,
        platforms,
      });
    }

    const summary = {
      generated_at: new Date().toISOString().replace(/\.\d{3}Z$/, "Z"),
      repo,
      total_binary_downloads: totalBinaryDownloads,
      by_os: byOS,
      by_platform: byPlatform,
      releases,
    };

    function renderMarkdown(data) {
      const lines = [
        "# Patchwork Release Binary Downloads",
        "",
        `- **Repository:** \`${data.repo}\``,
        `- **Generated:** \`${data.generated_at}\``,
        `- **Total Binary Downloads:** ${data.total_binary_downloads}`,
        "",
        "## By Operating System",
        "",
        "| OS | Downloads |",
        "| :--- | ---: |",
        `| Windows | ${data.by_os.windows} |`,
        `| macOS | ${data.by_os.darwin} |`,
        `| Linux | ${data.by_os.linux} |`,
        "",
        "## By Platform",
        "",
        "| Platform | Downloads |",
        "| :--- | ---: |",
      ];
      for (const p of PLATFORMS) {
        lines.push(`| \`${p}\` | ${data.by_platform[p]} |`);
      }
      lines.push(
        "",
        "## By Release",
        "",
        "| Release | Published | Type | Total | win/x64 | win/arm64 | mac/arm64 | mac/x64 | linux/x64 | linux/arm64 |",
        "| :--- | :--- | :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |"
      );
      if (data.releases.length === 0) {
        lines.push("| _(none)_ | - | - | 0 | 0 | 0 | 0 | 0 | 0 | 0 |");
      } else {
        for (const r of data.releases) {
          const pub = r.published_at ? r.published_at.slice(0, 10) : "-";
          const kind = r.prerelease ? "prerelease" : "stable";
          lines.push(
            `| \`${r.tag}\` | ${pub} | ${kind} | ${r.total_downloads} | ${r.platforms["windows/amd64"]} | ${r.platforms["windows/arm64"]} | ${r.platforms["darwin/arm64"]} | ${r.platforms["darwin/amd64"]} | ${r.platforms["linux/amd64"]} | ${r.platforms["linux/arm64"]} |`
          );
        }
      }
      return lines.join("\n") + "\n";
    }

    function formatGrid(headers, rows, rightAlignCols) {
      const widths = headers.map((h, i) =>
        Math.max(h.length, ...rows.map((r) => String(r[i]).length))
      );
      const formatRow = (row) =>
        row
          .map((cell, i) => {
            const s = String(cell);
            return rightAlignCols.has(i) ? s.padStart(widths[i], " ") : s.padEnd(widths[i], " ");
          })
          .join("  ");
      return [formatRow(headers), ...rows.map(formatRow)].join("\n");
    }

    function renderTable(data) {
      const lines = [
        `Patchwork Release Binary Downloads (${data.repo})`,
        `Generated: ${data.generated_at}`,
        `Total Binary Downloads: ${data.total_binary_downloads}`,
        "",
        "By Operating System:",
        formatGrid(
          ["OS", "Downloads"],
          [
            ["windows", data.by_os.windows],
            ["darwin", data.by_os.darwin],
            ["linux", data.by_os.linux],
          ],
          new Set([1])
        ),
        "",
        "By Platform:",
        formatGrid(
          ["Platform", "Downloads"],
          PLATFORMS.map((p) => [p, data.by_platform[p]]),
          new Set([1])
        ),
        "",
        "By Release:",
        formatGrid(
          ["Tag", "Published", "Type", "Total", "win/x64", "win/arm64", "mac/arm64", "mac/x64", "linux/x64", "linux/arm64"],
          data.releases.length === 0
            ? [["(none)", "-", "-", 0, 0, 0, 0, 0, 0, 0]]
            : data.releases.map((r) => [
                r.tag,
                r.published_at ? r.published_at.slice(0, 10) : "-",
                r.prerelease ? "prerelease" : "stable",
                r.total_downloads,
                r.platforms["windows/amd64"],
                r.platforms["windows/arm64"],
                r.platforms["darwin/arm64"],
                r.platforms["darwin/amd64"],
                r.platforms["linux/amd64"],
                r.platforms["linux/arm64"],
              ]),
          new Set([3, 4, 5, 6, 7, 8, 9])
        ),
      ];
      return lines.join("\n") + "\n";
    }

    const jsonOutput = JSON.stringify(summary, null, 2) + "\n";
    const markdownOutput = renderMarkdown(summary);

    function writeLF(targetPath, content) {
      if (!targetPath) return;
      const dir = path.dirname(targetPath);
      if (dir && dir !== ".") {
        fs.mkdirSync(dir, { recursive: true });
      }
      fs.writeFileSync(targetPath, content, "utf8");
    }

    writeLF(outJsonPath, jsonOutput);
    writeLF(outMarkdownPath, markdownOutput);

    if (format === "json") {
      process.stdout.write(jsonOutput);
    } else if (format === "markdown") {
      process.stdout.write(markdownOutput);
    } else {
      process.stdout.write(renderTable(summary));
    }
  ' "$REPO" "$FORMAT" "$OUT_JSON" "$OUT_MARKDOWN" < "$RAW_JSON"
elif command -v python3 >/dev/null 2>&1 && python3 -c 'import json' >/dev/null 2>&1; then
  python3 -c '
import datetime, json, os, sys

repo, fmt, out_json_path, out_markdown_path = sys.argv[1:5]
raw_text = sys.stdin.read().lstrip("\ufeff").strip()
parsed = json.loads(raw_text) if raw_text else []

if not isinstance(parsed, list):
    raise ValueError("Expected GitHub releases payload to be a JSON array.")

raw_releases = []
for item in parsed:
    if isinstance(item, list):
        for inner in item:
            if isinstance(inner, dict):
                raw_releases.append(inner)
    elif isinstance(item, dict):
        raw_releases.append(item)

PLATFORMS = [
    "windows/amd64",
    "windows/arm64",
    "darwin/arm64",
    "darwin/amd64",
    "linux/amd64",
    "linux/arm64",
]
ASSET_TO_PLATFORM = {
    "pw.exe": "windows/amd64",
    "pw-windows-amd64.exe": "windows/amd64",
    "pw-arm64.exe": "windows/arm64",
    "pw-windows-arm64.exe": "windows/arm64",
    "pw-darwin-arm64": "darwin/arm64",
    "pw-darwin-amd64": "darwin/amd64",
    "pw-linux-amd64": "linux/amd64",
    "pw-linux-arm64": "linux/arm64",
}

def new_platform_map():
    return {p: 0 for p in PLATFORMS}

by_os = {"windows": 0, "darwin": 0, "linux": 0}
by_platform = new_platform_map()
total_binary_downloads = 0
releases = []

for rel in raw_releases:
    if rel.get("draft") is True:
        continue
    tag = rel.get("tag_name")
    if not isinstance(tag, str) or not tag:
        continue

    published_at = rel.get("published_at") or rel.get("created_at") or ""
    if not isinstance(published_at, str):
        published_at = ""
    prerelease = bool(rel.get("prerelease"))
    platforms = new_platform_map()
    rel_total = 0

    for asset in (rel.get("assets") or []):
        if not isinstance(asset, dict):
            continue
        name = asset.get("name")
        if not isinstance(name, str) or name not in ASSET_TO_PLATFORM:
            continue
        plat = ASSET_TO_PLATFORM[name]
        try:
            count = int(asset.get("download_count") or 0)
        except (TypeError, ValueError):
            count = 0
        if count < 0:
            count = 0
        platforms[plat] += count
        by_platform[plat] += count
        by_os[plat.split("/")[0]] += count
        rel_total += count
        total_binary_downloads += count

    releases.append({
        "tag": tag,
        "published_at": published_at,
        "prerelease": prerelease,
        "total_downloads": rel_total,
        "platforms": platforms,
    })

summary = {
    "generated_at": datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
    "repo": repo,
    "total_binary_downloads": total_binary_downloads,
    "by_os": by_os,
    "by_platform": by_platform,
    "releases": releases,
}

def render_markdown(data):
    repo_val = data["repo"]
    gen_val = data["generated_at"]
    total_val = data["total_binary_downloads"]
    os_win = data["by_os"]["windows"]
    os_mac = data["by_os"]["darwin"]
    os_lin = data["by_os"]["linux"]
    lines = [
        "# Patchwork Release Binary Downloads",
        "",
        f"- **Repository:** `{repo_val}`",
        f"- **Generated:** `{gen_val}`",
        f"- **Total Binary Downloads:** {total_val}",
        "",
        "## By Operating System",
        "",
        "| OS | Downloads |",
        "| :--- | ---: |",
        f"| Windows | {os_win} |",
        f"| macOS | {os_mac} |",
        f"| Linux | {os_lin} |",
        "",
        "## By Platform",
        "",
        "| Platform | Downloads |",
        "| :--- | ---: |",
    ]
    for p in PLATFORMS:
        p_cnt = data["by_platform"][p]
        lines.append(f"| `{p}` | {p_cnt} |")
    lines.extend([
        "",
        "## By Release",
        "",
        "| Release | Published | Type | Total | win/x64 | win/arm64 | mac/arm64 | mac/x64 | linux/x64 | linux/arm64 |",
        "| :--- | :--- | :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |",
    ])
    if not data["releases"]:
        lines.append("| _(none)_ | - | - | 0 | 0 | 0 | 0 | 0 | 0 | 0 |")
    else:
        for r in data["releases"]:
            tag = r["tag"]
            pub = r["published_at"][:10] if r["published_at"] else "-"
            kind = "prerelease" if r["prerelease"] else "stable"
            tot = r["total_downloads"]
            pl = r["platforms"]
            lines.append(
                "| `{}` | {} | {} | {} | {} | {} | {} | {} | {} | {} |".format(
                    tag, pub, kind, tot,
                    pl["windows/amd64"], pl["windows/arm64"],
                    pl["darwin/arm64"], pl["darwin/amd64"],
                    pl["linux/amd64"], pl["linux/arm64"],
                )
            )
    return "\n".join(lines) + "\n"

def format_grid(headers, rows, right_align_cols):
    widths = [max([len(headers[i])] + [len(str(r[i])) for r in rows]) for i in range(len(headers))]
    def fmt_row(row):
        parts = []
        for i, cell in enumerate(row):
            s = str(cell)
            parts.append(s.rjust(widths[i]) if i in right_align_cols else s.ljust(widths[i]))
        return "  ".join(parts)
    return "\n".join([fmt_row(headers)] + [fmt_row(r) for r in rows])

def render_table(data):
    repo_val = data["repo"]
    gen_val = data["generated_at"]
    total_val = data["total_binary_downloads"]
    release_rows = (
        [["(none)", "-", "-", 0, 0, 0, 0, 0, 0, 0]]
        if not data["releases"]
        else [
            [
                r["tag"],
                r["published_at"][:10] if r["published_at"] else "-",
                "prerelease" if r["prerelease"] else "stable",
                r["total_downloads"],
                r["platforms"]["windows/amd64"],
                r["platforms"]["windows/arm64"],
                r["platforms"]["darwin/arm64"],
                r["platforms"]["darwin/amd64"],
                r["platforms"]["linux/amd64"],
                r["platforms"]["linux/arm64"],
            ]
            for r in data["releases"]
        ]
    )
    lines = [
        f"Patchwork Release Binary Downloads ({repo_val})",
        f"Generated: {gen_val}",
        f"Total Binary Downloads: {total_val}",
        "",
        "By Operating System:",
        format_grid(
            ["OS", "Downloads"],
            [
                ["windows", data["by_os"]["windows"]],
                ["darwin", data["by_os"]["darwin"]],
                ["linux", data["by_os"]["linux"]],
            ],
            {1},
        ),
        "",
        "By Platform:",
        format_grid(
            ["Platform", "Downloads"],
            [[p, data["by_platform"][p]] for p in PLATFORMS],
            {1},
        ),
        "",
        "By Release:",
        format_grid(
            ["Tag", "Published", "Type", "Total", "win/x64", "win/arm64", "mac/arm64", "mac/x64", "linux/x64", "linux/arm64"],
            release_rows,
            {3, 4, 5, 6, 7, 8, 9},
        ),
    ]
    return "\n".join(lines) + "\n"

json_output = json.dumps(summary, indent=2) + "\n"
markdown_output = render_markdown(summary)

def write_lf(target_path, content):
    if not target_path:
        return
    parent = os.path.dirname(target_path)
    if parent:
        os.makedirs(parent, exist_ok=True)
    with open(target_path, "w", encoding="utf-8", newline="\n") as f:
        f.write(content)

write_lf(out_json_path, json_output)
write_lf(out_markdown_path, markdown_output)

if fmt == "json":
    sys.stdout.write(json_output)
elif fmt == "markdown":
    sys.stdout.write(markdown_output)
else:
    sys.stdout.write(render_table(summary))
' "$REPO" "$FORMAT" "$OUT_JSON" "$OUT_MARKDOWN" < "$RAW_JSON"
else
  echo "Error: A working runtime ('node' or 'python3') is required to aggregate release statistics." >&2
  exit 1
fi
