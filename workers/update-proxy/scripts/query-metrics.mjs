import path from "node:path";
import { pathToFileURL } from "node:url";

const DEFAULT_DATASET = "patchwork_update_checks";
const DATASET_REGEX = /^[A-Za-z0-9_]+$/;
const VALID_QUERIES = new Set(["dau", "platforms", "versions", "all"]);

export function parseMetricsArgs(argv) {
  const opts = {
    days: 30,
    query: "all",
    dataset: DEFAULT_DATASET,
    json: false,
    help: false,
  };

  function readValue(flag, idx) {
    if (idx + 1 >= argv.length || argv[idx + 1].startsWith("-")) {
      throw new Error(`Missing value for ${flag}.`);
    }
    return argv[idx + 1];
  }

  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    switch (arg) {
      case "-h":
      case "--help":
        opts.help = true;
        break;
      case "--days": {
        const raw = readValue("--days", i).trim();
        if (!/^\d+$/.test(raw)) {
          throw new Error(`Invalid --days "${raw}": must be an integer between 1 and 90.`);
        }
        const n = Number.parseInt(raw, 10);
        if (n < 1 || n > 90) {
          throw new Error(`Invalid --days "${raw}": must be between 1 and 90.`);
        }
        opts.days = n;
        i++;
        break;
      }
      case "--query": {
        const q = readValue("--query", i).trim().toLowerCase();
        if (!VALID_QUERIES.has(q)) {
          throw new Error(
            `Invalid --query "${q}": must be one of dau, platforms, versions, or all.`
          );
        }
        opts.query = q;
        i++;
        break;
      }
      case "--dataset": {
        const ds = readValue("--dataset", i).trim();
        if (!DATASET_REGEX.test(ds)) {
          throw new Error(
            `Invalid --dataset "${ds}": must contain only letters, digits, and underscores.`
          );
        }
        opts.dataset = ds;
        i++;
        break;
      }
      case "--json":
        opts.json = true;
        break;
      default:
        throw new Error(`Unknown argument "${arg}". Run with --help for usage.`);
    }
  }

  return opts;
}

export function buildMetricsQueries(days = 30, dataset = DEFAULT_DATASET) {
  if (!Number.isInteger(days) || days < 1 || days > 90) {
    throw new Error(`Invalid days "${days}": must be an integer between 1 and 90.`);
  }
  if (!DATASET_REGEX.test(dataset)) {
    throw new Error(`Invalid dataset "${dataset}".`);
  }

  return {
    dau: `SELECT
  toStartOfDay(timestamp) AS day,
  COUNT(DISTINCT blob5) AS approx_daily_active_installs,
  SUM(_sample_interval * double1) AS total_checks
FROM ${dataset}
WHERE timestamp >= NOW() - INTERVAL '${days}' DAY
  AND blob5 != ''
GROUP BY day
ORDER BY day DESC`,
    platforms: `SELECT
  blob2 AS os,
  blob3 AS arch,
  SUM(_sample_interval * double1) AS checks,
  COUNT(DISTINCT blob5) AS unique_daily_hashes
FROM ${dataset}
WHERE timestamp >= NOW() - INTERVAL '${days}' DAY
GROUP BY os, arch
ORDER BY checks DESC`,
    versions: `SELECT
  blob1 AS version,
  blob4 AS channel,
  SUM(_sample_interval * double1) AS checks
FROM ${dataset}
WHERE timestamp >= NOW() - INTERVAL '${days}' DAY
GROUP BY version, channel
ORDER BY checks DESC`,
  };
}

function printUsage() {
  process.stdout.write(`Usage: node scripts/query-metrics.mjs [options]

Query Cloudflare Workers Analytics Engine for Patchwork update-check metrics.

Required environment variables:
  CLOUDFLARE_ACCOUNT_ID    Your 32-character Cloudflare Account ID
  CLOUDFLARE_API_TOKEN     API token with "Account Analytics: Read" permission

Options:
  --days <1..90>           Lookback window in days (default: 30)
  --query <name>           dau | platforms | versions | all (default: all)
  --dataset <name>         Analytics Engine dataset (default: ${DEFAULT_DATASET})
  --json                   Output raw JSON results
  -h, --help               Show this help message
`);
}

function formatTable(rows, meta) {
  if (!Array.isArray(rows) || rows.length === 0) {
    return "(no rows)";
  }
  const cols =
    Array.isArray(meta) && meta.length > 0
      ? meta.map((m) => m.name)
      : Object.keys(rows[0]);

  const widths = cols.map((col) =>
    Math.max(col.length, ...rows.map((r) => String(r[col] ?? "").length))
  );
  const renderRow = (cells) =>
    cells.map((v, idx) => String(v ?? "").padEnd(widths[idx], " ")).join("  ");

  return [
    renderRow(cols),
    renderRow(widths.map((w) => "-".repeat(w))),
    ...rows.map((r) => renderRow(cols.map((c) => r[c] ?? ""))),
  ].join("\n");
}

async function runQuery(accountId, apiToken, sql) {
  const endpoint = `https://api.cloudflare.com/client/v4/accounts/${accountId}/analytics_engine/sql`;
  const resp = await fetch(endpoint, {
    method: "POST",
    headers: {
      Authorization: `Bearer ${apiToken}`,
      "Content-Type": "text/plain",
    },
    body: sql,
  });
  const text = await resp.text();
  if (!resp.ok) {
    throw new Error(`Cloudflare SQL API returned HTTP ${resp.status}: ${text}`);
  }
  return JSON.parse(text);
}

async function main() {
  const opts = parseMetricsArgs(process.argv.slice(2));
  if (opts.help) {
    printUsage();
    return;
  }

  const accountId = (process.env.CLOUDFLARE_ACCOUNT_ID || "").trim();
  const apiToken = (process.env.CLOUDFLARE_API_TOKEN || "").trim();
  if (!accountId || !apiToken) {
    throw new Error(
      "Missing CLOUDFLARE_ACCOUNT_ID or CLOUDFLARE_API_TOKEN.\n" +
        "Set both environment variables (using an API token with 'Account Analytics: Read') and retry."
    );
  }

  const allQueries = buildMetricsQueries(opts.days, opts.dataset);
  const selectedNames =
    opts.query === "all" ? ["dau", "platforms", "versions"] : [opts.query];

  const results = {};
  for (const name of selectedNames) {
    results[name] = await runQuery(accountId, apiToken, allQueries[name]);
  }

  if (opts.json) {
    process.stdout.write(`${JSON.stringify(results, null, 2)}\n`);
    return;
  }

  const titles = {
    dau: `Daily Active Installations (last ${opts.days} days)`,
    platforms: `OS & Architecture Breakdown (last ${opts.days} days)`,
    versions: `Version Adoption (last ${opts.days} days)`,
  };

  for (const name of selectedNames) {
    const payload = results[name] || {};
    console.log(`\n=== ${titles[name]} ===`);
    console.log(formatTable(payload.data || [], payload.meta));
  }
}

const isEntrypoint =
  Boolean(process.argv[1]) &&
  import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href;

if (isEntrypoint) {
  main().catch((err) => {
    console.error(`Error: ${err.message}`);
    process.exit(1);
  });
}
