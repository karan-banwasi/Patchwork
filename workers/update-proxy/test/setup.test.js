import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

import {
  normalizeDomain,
  parseSetupArgs,
  upsertCustomDomainRoute,
  extractDeployedUrl,
  parseSecretNames,
  validateWinCmdArg,
} from "../scripts/setup.mjs";
import {
  parseMetricsArgs,
  buildMetricsQueries,
} from "../scripts/query-metrics.mjs";

const WORKER_DIR = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

test("normalizeDomain strips schemes/slashes, lowercases, and rejects invalid hostnames", () => {
  assert.equal(normalizeDomain("Updates.Example.COM/"), "updates.example.com");
  assert.equal(normalizeDomain("https://pw-updates.my-domain.io///"), "pw-updates.my-domain.io");
  assert.equal(normalizeDomain("http://sub.a.co"), "sub.a.co");

  assert.throws(() => normalizeDomain(""), /Invalid --domain/);
  assert.throws(() => normalizeDomain("localhost"), /Invalid --domain/);
  assert.throws(() => normalizeDomain("updates.example.com/path"), /Invalid --domain/);
  assert.throws(() => normalizeDomain("bad host.com"), /Invalid --domain/);
});

test("parseSetupArgs parses defaults, flags, and rejects malformed inputs", () => {
  assert.deepEqual(parseSetupArgs([]), {
    domain: "",
    repo: "karan-banwasi/Patchwork",
    githubTokenEnv: "",
    setGhVar: false,
    rotateSalt: false,
    skipSalt: false,
    skipLogin: false,
    skipSmokeTest: false,
    dryRun: false,
    help: false,
  });

  const parsed = parseSetupArgs([
    "--domain",
    "https://updates.example.com/",
    "--repo",
    "octo/patchwork",
    "--github-token-env",
    "WORKER_GITHUB_TOKEN",
    "--set-gh-var",
    "--rotate-salt",
    "--skip-login",
    "--skip-smoke-test",
    "--dry-run",
  ]);
  assert.equal(parsed.domain, "updates.example.com");
  assert.equal(parsed.repo, "octo/patchwork");
  assert.equal(parsed.githubTokenEnv, "WORKER_GITHUB_TOKEN");
  assert.equal(parsed.setGhVar, true);
  assert.equal(parsed.rotateSalt, true);
  assert.equal(parsed.skipLogin, true);
  assert.equal(parsed.skipSmokeTest, true);
  assert.equal(parsed.dryRun, true);

  assert.throws(() => parseSetupArgs(["--repo", "bad-repo"]), /Invalid --repo/);
  assert.throws(
    () => parseSetupArgs(["--github-token-env", "ghp_123456"]),
    /Invalid --github-token-env/
  );
  assert.throws(
    () => parseSetupArgs(["--github-token-env", "bad-env-name"]),
    /Invalid --github-token-env/
  );
  assert.throws(() => parseSetupArgs(["--domain"]), /Missing value/);
  assert.throws(() => parseSetupArgs(["--rotate-salt", "--skip-salt"]), /Cannot combine/);
  assert.throws(() => parseSetupArgs(["--unknown-flag"]), /Unknown argument/);
});

test("upsertCustomDomainRoute inserts once and updates idempotently with LF endings", () => {
  const original = [
    'name = "patchwork-update-proxy"',
    'main = "src/index.js"',
    'compatibility_date = "2025-12-01"',
    "",
    "[vars]",
    'GITHUB_REPO = "karan-banwasi/Patchwork"',
    'CACHE_TTL_SECONDS = "600"',
    "",
    "[[analytics_engine_datasets]]",
    'binding = "INSTALL_METRICS"',
    'dataset = "patchwork_update_checks"',
    "",
  ].join("\r\n");

  const first = upsertCustomDomainRoute(original, "https://updates.example.com/");
  assert.equal(first.includes("\r\n"), false);
  assert.match(
    first,
    /\[vars\][\s\S]*\[\[routes\]\]\npattern = "updates\.example\.com"\ncustom_domain = true\n\n\[\[analytics_engine_datasets\]\]/
  );

  const second = upsertCustomDomainRoute(first, "pw.example.org");
  assert.equal((second.match(/\[\[routes\]\]/g) || []).length, 1);
  assert.match(second, /pattern = "pw\.example\.org"\ncustom_domain = true/);
  assert.deepEqual(second.match(/^\s*pattern\s*=\s*"[^"]*"/gm), ['pattern = "pw.example.org"']);
});

test("extractDeployedUrl resolves custom domain or workers.dev URL from wrangler output", () => {
  assert.equal(
    extractDeployedUrl("Published to https://ignored.workers.dev", "updates.example.com"),
    "https://updates.example.com"
  );
  assert.equal(
    extractDeployedUrl(
      "Uploaded patchwork-update-proxy\n  https://patchwork-update-proxy.karan.workers.dev\nCurrent Version ID: abc"
    ),
    "https://patchwork-update-proxy.karan.workers.dev"
  );
  assert.equal(extractDeployedUrl("no url here"), "");
});

test("parseSecretNames extracts configured secret names safely", () => {
  assert.deepEqual(
    parseSecretNames('[{"name":"DAILY_SALT_SECRET","type":"secret_text"},{"name":"GITHUB_TOKEN"}]'),
    new Set(["DAILY_SALT_SECRET", "GITHUB_TOKEN"])
  );
  assert.deepEqual(parseSecretNames(""), new Set());
  assert.deepEqual(parseSecretNames("not json"), new Set());
});

test("parseMetricsArgs and buildMetricsQueries validate options and build SQL", () => {
  assert.deepEqual(parseMetricsArgs([]), {
    days: 30,
    query: "all",
    dataset: "patchwork_update_checks",
    json: false,
    help: false,
  });

  const opts = parseMetricsArgs(["--days", "7", "--query", "dau", "--dataset", "custom_ds", "--json"]);
  assert.deepEqual(opts, {
    days: 7,
    query: "dau",
    dataset: "custom_ds",
    json: true,
    help: false,
  });

  assert.throws(() => parseMetricsArgs(["--days", "0"]), /Invalid --days/);
  assert.throws(() => parseMetricsArgs(["--days", "91"]), /Invalid --days/);
  assert.throws(() => parseMetricsArgs(["--query", "invalid"]), /Invalid --query/);
  assert.throws(() => parseMetricsArgs(["--dataset", "bad-name;"]), /Invalid --dataset/);

  const queries = buildMetricsQueries(14, "patchwork_update_checks");
  assert.match(queries.dau, /FROM patchwork_update_checks/);
  assert.match(queries.dau, /INTERVAL '14' DAY/);
  assert.match(queries.platforms, /GROUP BY os, arch/);
  assert.match(queries.versions, /GROUP BY version, channel/);
});

test("setup.mjs --help and --dry-run exit 0 without modifying wrangler.toml", () => {
  const wranglerPath = path.join(WORKER_DIR, "wrangler.toml");
  const beforeToml = fs.readFileSync(wranglerPath, "utf8");

  const helpRes = spawnSync(process.execPath, ["scripts/setup.mjs", "--help"], {
    cwd: WORKER_DIR,
    encoding: "utf8",
  });
  assert.equal(helpRes.status, 0, helpRes.stderr);
  assert.match(helpRes.stdout, /Usage: node scripts\/setup\.mjs/);

  const dryRes = spawnSync(
    process.execPath,
    [
      "scripts/setup.mjs",
      "--domain",
      "updates.example.com",
      "--set-gh-var",
      "--skip-login",
      "--skip-smoke-test",
      "--dry-run",
    ],
    {
      cwd: WORKER_DIR,
      encoding: "utf8",
      env: { ...process.env, CLOUDFLARE_API_TOKEN: "" },
    }
  );
  assert.equal(dryRes.status, 0, dryRes.stdout + "\n" + dryRes.stderr);
  assert.match(dryRes.stdout, /\[dry-run\] Would run: npx --yes wrangler deploy/);
  assert.match(dryRes.stdout, /Worker URL: https:\/\/updates\.example\.com/);

  const afterToml = fs.readFileSync(wranglerPath, "utf8");
  assert.equal(afterToml, beforeToml);
});

test("validateWinCmdArg allows safe static tokens and rejects shell metacharacters", () => {
  for (const safe of ["--yes", "wrangler", "DAILY_SALT_SECRET", "--format", "foo/bar.baz:1=2+3"]) {
    assert.equal(validateWinCmdArg(safe), safe);
  }

  for (const unsafe of [
    'a"b',
    "a\\b",
    "%PATH%",
    "foo&calc",
    "a|b",
    "a>b",
    "a^b",
    "two words",
    "a\nb",
    "",
  ]) {
    assert.throws(() => validateWinCmdArg(unsafe), /Refusing to pass unsafe argument/);
  }
});
