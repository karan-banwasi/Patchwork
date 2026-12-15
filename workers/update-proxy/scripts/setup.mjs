import crypto from "node:crypto";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const DEFAULT_REPO = "karan-banwasi/Patchwork";
const DOMAIN_REGEX =
  /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$/;
const REPO_REGEX = /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/;
const ENV_VAR_REGEX = /^[A-Za-z_][A-Za-z0-9_]*$/;

export function normalizeDomain(raw) {
  if (typeof raw !== "string") {
    throw new Error("Invalid --domain: expected a hostname string.");
  }
  let cleaned = raw.trim().replace(/^https?:\/\//i, "");
  cleaned = cleaned.replace(/\/+$/, "").toLowerCase();
  if (!cleaned || cleaned.length > 253 || !DOMAIN_REGEX.test(cleaned)) {
    throw new Error(
      `Invalid --domain "${raw}": expected a valid hostname like updates.example.com.`
    );
  }
  return cleaned;
}

export function parseSetupArgs(argv) {
  const opts = {
    domain: "",
    repo: DEFAULT_REPO,
    githubTokenEnv: "",
    setGhVar: false,
    rotateSalt: false,
    skipSalt: false,
    skipLogin: false,
    skipSmokeTest: false,
    dryRun: false,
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
      case "--domain":
        opts.domain = normalizeDomain(readValue("--domain", i));
        i++;
        break;
      case "--repo": {
        const repo = readValue("--repo", i).trim();
        if (!REPO_REGEX.test(repo)) {
          throw new Error(`Invalid --repo "${repo}": expected owner/repo.`);
        }
        opts.repo = repo;
        i++;
        break;
      }
      case "--github-token-env": {
        const envName = readValue("--github-token-env", i).trim();
        if (!ENV_VAR_REGEX.test(envName) || /^(ghp|gho|ghs|ghu|github_pat)_/i.test(envName)) {
          throw new Error(
            `Invalid --github-token-env "${envName}": pass an environment variable name (e.g. WORKER_GITHUB_TOKEN), not a raw token.`
          );
        }
        opts.githubTokenEnv = envName;
        i++;
        break;
      }
      case "--set-gh-var":
        opts.setGhVar = true;
        break;
      case "--rotate-salt":
        opts.rotateSalt = true;
        break;
      case "--skip-salt":
        opts.skipSalt = true;
        break;
      case "--skip-login":
        opts.skipLogin = true;
        break;
      case "--skip-smoke-test":
        opts.skipSmokeTest = true;
        break;
      case "--dry-run":
        opts.dryRun = true;
        break;
      default:
        throw new Error(`Unknown argument "${arg}". Run with --help for usage.`);
    }
  }

  if (opts.rotateSalt && opts.skipSalt) {
    throw new Error("Cannot combine --rotate-salt and --skip-salt.");
  }

  return opts;
}

export function upsertCustomDomainRoute(tomlText, domain) {
  const normalizedDomain = normalizeDomain(domain);
  const lines = String(tomlText).replace(/\r\n/g, "\n").split("\n");

  const sectionHeaderRe = /^\s*\[(?:\[)?[^\]]+\](?:\])?\s*(?:#.*)?$/;
  const routesHeaderRe = /^\s*\[\[routes\]\]\s*(?:#.*)?$/;
  const customDomainTrueRe = /^\s*custom_domain\s*=\s*true\s*(?:#.*)?$/;
  const patternLineRe = /^(\s*)pattern\s*=\s*"[^"]*"(\s*(?:#.*)?)$/;
  const varsHeaderRe = /^\s*\[vars\]\s*(?:#.*)?$/;

  const sections = [];
  for (let i = 0; i < lines.length; i++) {
    if (sectionHeaderRe.test(lines[i])) {
      sections.push({ header: lines[i], start: i, end: lines.length });
      if (sections.length > 1) {
        sections[sections.length - 2].end = i;
      }
    }
  }

  for (const sec of sections) {
    if (!routesHeaderRe.test(sec.header)) continue;
    const body = lines.slice(sec.start + 1, sec.end);
    if (!body.some((l) => customDomainTrueRe.test(l))) continue;

    let replaced = false;
    for (let i = sec.start + 1; i < sec.end; i++) {
      const m = patternLineRe.exec(lines[i]);
      if (m) {
        lines[i] = `${m[1]}pattern = "${normalizedDomain}"${m[2]}`;
        replaced = true;
        break;
      }
    }
    if (!replaced) {
      lines.splice(sec.start + 1, 0, `pattern = "${normalizedDomain}"`);
    }
    return lines.join("\n").replace(/\n*$/, "\n");
  }

  const routeBlock = [
    "[[routes]]",
    `pattern = "${normalizedDomain}"`,
    "custom_domain = true",
  ];

  const varsSection = sections.find((s) => varsHeaderRe.test(s.header));
  if (varsSection) {
    let insertAt = varsSection.end;
    while (insertAt > varsSection.start + 1 && lines[insertAt - 1].trim() === "") {
      insertAt--;
    }
    const before = lines.slice(0, insertAt);
    const after = lines.slice(varsSection.end);
    const merged = [...before, "", ...routeBlock, ...(after.length ? ["", ...after] : [])];
    return merged.join("\n").replace(/\n*$/, "\n");
  }

  const trimmed = lines.join("\n").replace(/\n*$/, "");
  return `${trimmed}\n\n${routeBlock.join("\n")}\n`;
}

export function extractDeployedUrl(output, customDomain = "") {
  if (customDomain) {
    return `https://${normalizeDomain(customDomain)}`;
  }
  if (typeof output !== "string") {
    return "";
  }
  const m = /https:\/\/[A-Za-z0-9-]+\.[A-Za-z0-9.-]+\.workers\.dev\b/i.exec(output);
  return m ? m[0] : "";
}

export function parseSecretNames(stdout) {
  const names = new Set();
  if (typeof stdout !== "string" || !stdout.trim()) {
    return names;
  }
  try {
    const parsed = JSON.parse(stdout);
    if (Array.isArray(parsed)) {
      for (const item of parsed) {
        if (item && typeof item.name === "string" && item.name.trim()) {
          names.add(item.name.trim());
        }
      }
    }
  } catch {
    return names;
  }
  return names;
}

const SAFE_WIN_CMD_ARG_REGEX = /^[A-Za-z0-9_./:=+-]+$/;

export function validateWinCmdArg(arg) {
  const value = String(arg);
  if (!SAFE_WIN_CMD_ARG_REGEX.test(value)) {
    throw new Error(
      `Refusing to pass unsafe argument to Windows shell wrapper: ${JSON.stringify(value)}`
    );
  }
  return value;
}

function runProcess(cmd, args, { cwd, input, inherit = false } = {}) {
  const isWinCmdWrapper = process.platform === "win32" && cmd === "npx";
  const stdio = inherit ? "inherit" : ["pipe", "pipe", "pipe"];
  const commonOpts = {
    cwd,
    input,
    encoding: "utf8",
    stdio,
  };

  const result = isWinCmdWrapper
    ? spawnSync([cmd, ...args.map(validateWinCmdArg)].join(" "), { ...commonOpts, shell: true })
    : spawnSync(cmd, args, { ...commonOpts, shell: false });

  if (result.error) {
    throw new Error(`Failed to execute ${cmd}: ${result.error.message}`);
  }
  return {
    status: result.status ?? 1,
    stdout: result.stdout || "",
    stderr: result.stderr || "",
  };
}

function sleep(ms) {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function printUsage() {
  process.stdout.write(`Usage: node scripts/setup.mjs [options]

Deploy the Patchwork update-check Cloudflare Worker from any machine.

Options:
  --domain <hostname>           Bind a Cloudflare custom domain (e.g. updates.example.com)
  --repo <owner/repo>           GitHub repository (default: ${DEFAULT_REPO})
  --github-token-env <ENV_VAR>  Env var holding a read-only GitHub PAT to store as GITHUB_TOKEN
  --set-gh-var                  Run \`gh variable set PATCHWORK_UPDATE_CHECK_URL\` automatically
  --rotate-salt                 Overwrite existing DAILY_SALT_SECRET with a new random 32-byte key
  --skip-salt                   Skip configuring DAILY_SALT_SECRET
  --skip-login                  Fail instead of launching interactive \`wrangler login\`
  --skip-smoke-test             Skip live HTTP checks after deploying
  --dry-run                     Print actions without modifying files, Cloudflare, or GitHub
  -h, --help                    Show this help message
`);
}

async function smokeTestWorker(baseUrl) {
  const maxAttempts = 4;
  let lastError = null;

  for (let attempt = 1; attempt <= maxAttempts; attempt++) {
    try {
      const healthResp = await fetch(`${baseUrl}/health`);
      if (healthResp.status !== 200) {
        throw new Error(`/health returned HTTP ${healthResp.status}`);
      }
      const healthJson = await healthResp.json();
      if (!healthJson || healthJson.ok !== true) {
        throw new Error(`/health returned unexpected payload: ${JSON.stringify(healthJson)}`);
      }

      const headers = { "User-Agent": "patchwork/v0.4.0 (linux/amd64)" };
      const r1 = await fetch(`${baseUrl}/v1/latest?channel=stable`, { headers });
      if (r1.status !== 200) {
        throw new Error(`/v1/latest (1st call) returned HTTP ${r1.status}`);
      }
      const body1 = await r1.json();
      if (!body1 || !body1.tag_name) {
        throw new Error(`/v1/latest returned empty tag_name: ${JSON.stringify(body1)}`);
      }
      const cache1 = r1.headers.get("X-Cache") || "unknown";

      const r2 = await fetch(`${baseUrl}/v1/latest?channel=stable`, { headers });
      if (r2.status !== 200) {
        throw new Error(`/v1/latest (2nd call) returned HTTP ${r2.status}`);
      }
      await r2.text();
      const cache2 = r2.headers.get("X-Cache") || "unknown";

      console.log(
        `Smoke test passed: latest=${body1.tag_name}, X-Cache: ${cache1} -> ${cache2}`
      );
      return;
    } catch (err) {
      lastError = err;
      if (attempt < maxAttempts) {
        console.log(
          `Smoke test attempt ${attempt}/${maxAttempts} failed (${err.message}); retrying in 3s...`
        );
        await sleep(3000);
      }
    }
  }

  throw new Error(`Smoke test failed against ${baseUrl}: ${lastError?.message || lastError}`);
}

export async function runSetup(opts) {
  const scriptDir = path.dirname(fileURLToPath(import.meta.url));
  const workerDir = path.resolve(scriptDir, "..");
  const wranglerPath = path.join(workerDir, "wrangler.toml");

  if (opts.githubTokenEnv && !(process.env[opts.githubTokenEnv] || "").trim()) {
    throw new Error(
      `Environment variable ${opts.githubTokenEnv} is unset or empty.`
    );
  }

  console.log("1/6 Running Worker unit tests...");
  if (opts.dryRun) {
    console.log("[dry-run] Would run: node --test");
  } else {
    const testRes = runProcess(process.execPath, ["--test"], {
      cwd: workerDir,
      inherit: true,
    });
    if (testRes.status !== 0) {
      throw new Error("Worker unit tests failed; aborting setup.");
    }
  }

  console.log("2/6 Checking Cloudflare authentication...");
  let whoami = opts.dryRun
    ? { status: 1, stdout: "", stderr: "" }
    : runProcess("npx", ["--yes", "wrangler", "whoami"], { cwd: workerDir });
  if (whoami.status !== 0) {
    if (opts.dryRun) {
      console.log(
        opts.skipLogin
          ? "[dry-run] Skipping Cloudflare auth check (--skip-login)."
          : "[dry-run] Would check `npx --yes wrangler whoami` and run `wrangler login` if needed."
      );
    } else if ((process.env.CLOUDFLARE_API_TOKEN || "").trim()) {
      throw new Error(
        `CLOUDFLARE_API_TOKEN is set, but \`wrangler whoami\` failed:\n${whoami.stderr || whoami.stdout}`
      );
    } else if (opts.skipLogin) {
      throw new Error(
        "Not logged into Cloudflare. Run `npx wrangler login` or set CLOUDFLARE_API_TOKEN."
      );
    } else {
      const login = runProcess("npx", ["--yes", "wrangler", "login"], {
        cwd: workerDir,
        inherit: true,
      });
      if (login.status !== 0) {
        throw new Error("`wrangler login` did not succeed.");
      }
      whoami = runProcess("npx", ["--yes", "wrangler", "whoami"], { cwd: workerDir });
      if (whoami.status !== 0) {
        throw new Error("Still unauthenticated after `wrangler login`.");
      }
    }
  }

  let tomlModified = false;
  if (opts.domain) {
    console.log(`3/6 Configuring custom domain (${opts.domain}) in wrangler.toml...`);
    const originalToml = fs.readFileSync(wranglerPath, "utf8");
    const updatedToml = upsertCustomDomainRoute(originalToml, opts.domain);
    if (opts.dryRun) {
      console.log(
        `[dry-run] Would update ${wranglerPath} with custom domain "${opts.domain}".`
      );
    } else if (updatedToml !== originalToml) {
      fs.writeFileSync(wranglerPath, updatedToml, "utf8");
      tomlModified = true;
      console.log(`Updated ${wranglerPath}.`);
    } else {
      console.log("wrangler.toml already contains this custom domain route.");
    }
  } else {
    console.log("3/6 No --domain provided; deploying to *.workers.dev.");
  }

  console.log("4/6 Deploying Worker via Wrangler...");
  let deployOutput = "";
  if (opts.dryRun) {
    console.log("[dry-run] Would run: npx --yes wrangler deploy");
  } else {
    const deploy = runProcess("npx", ["--yes", "wrangler", "deploy"], {
      cwd: workerDir,
    });
    if (deploy.stdout) process.stdout.write(deploy.stdout);
    if (deploy.stderr) process.stderr.write(deploy.stderr);
    deployOutput = `${deploy.stdout}\n${deploy.stderr}`;
    if (deploy.status !== 0) {
      if (/10089|10090|analytics\s*engine/i.test(deployOutput)) {
        console.error(
          "\nHint: Cloudflare requires enabling Workers Analytics Engine once per account.\n" +
            "Open Cloudflare Dashboard -> Workers & Pages -> Analytics Engine, enable it, and re-run `npm run setup`."
        );
      }
      throw new Error("`wrangler deploy` failed.");
    }
  }

  const deployedUrl = opts.dryRun
    ? opts.domain
      ? `https://${opts.domain}`
      : "https://patchwork-update-proxy.<your-subdomain>.workers.dev"
    : extractDeployedUrl(deployOutput, opts.domain);
  if (!deployedUrl) {
    throw new Error(
      "Deploy succeeded, but could not determine Worker URL from `wrangler deploy` output."
    );
  }

  console.log("5/6 Checking Worker secrets...");
  let existingSecrets = new Set();
  if (!opts.dryRun) {
    const secretList = runProcess(
      "npx",
      ["--yes", "wrangler", "secret", "list", "--format", "json"],
      { cwd: workerDir }
    );
    if (secretList.status === 0) {
      existingSecrets = parseSecretNames(secretList.stdout);
    }
  }

  if (opts.skipSalt) {
    console.log("Skipping DAILY_SALT_SECRET (--skip-salt).");
  } else if (!opts.dryRun && existingSecrets.has("DAILY_SALT_SECRET") && !opts.rotateSalt) {
    console.log("DAILY_SALT_SECRET is already configured (pass --rotate-salt to overwrite).");
  } else if (opts.dryRun) {
    console.log(
      "[dry-run] Would generate a random 32-byte hex secret and upload DAILY_SALT_SECRET."
    );
  } else {
    const salt = crypto.randomBytes(32).toString("hex");
    const putSalt = runProcess(
      "npx",
      ["--yes", "wrangler", "secret", "put", "DAILY_SALT_SECRET"],
      { cwd: workerDir, input: `${salt}\n` }
    );
    if (putSalt.status !== 0) {
      throw new Error(
        `Failed to upload DAILY_SALT_SECRET:\n${putSalt.stderr || putSalt.stdout}`
      );
    }
    console.log("Uploaded DAILY_SALT_SECRET.");
  }

  if (opts.githubTokenEnv) {
    const tokenVal = (process.env[opts.githubTokenEnv] || "").trim();
    if (opts.dryRun) {
      console.log(
        `[dry-run] Would upload GITHUB_TOKEN from $${opts.githubTokenEnv}.`
      );
    } else {
      const putToken = runProcess(
        "npx",
        ["--yes", "wrangler", "secret", "put", "GITHUB_TOKEN"],
        { cwd: workerDir, input: `${tokenVal}\n` }
      );
      if (putToken.status !== 0) {
        throw new Error(
          `Failed to upload GITHUB_TOKEN:\n${putToken.stderr || putToken.stdout}`
        );
      }
      console.log(`Uploaded GITHUB_TOKEN from $${opts.githubTokenEnv}.`);
    }
  }

  console.log("6/6 Smoke-testing Worker & wiring GitHub Actions variable...");
  if (opts.skipSmokeTest || opts.dryRun) {
    console.log(
      opts.dryRun
        ? `[dry-run] Would smoke-test ${deployedUrl}/health and ${deployedUrl}/v1/latest`
        : "Skipping smoke test (--skip-smoke-test)."
    );
  } else {
    await smokeTestWorker(deployedUrl);
  }

  if (opts.setGhVar) {
    if (opts.dryRun) {
      console.log(
        `[dry-run] Would run: gh variable set PATCHWORK_UPDATE_CHECK_URL --repo ${opts.repo} --body ${deployedUrl}`
      );
    } else {
      const ghRes = runProcess(
        "gh",
        [
          "variable",
          "set",
          "PATCHWORK_UPDATE_CHECK_URL",
          "--repo",
          opts.repo,
          "--body",
          deployedUrl,
        ],
        { cwd: workerDir }
      );
      if (ghRes.status !== 0) {
        throw new Error(
          `Failed to set GitHub variable PATCHWORK_UPDATE_CHECK_URL:\n${ghRes.stderr || ghRes.stdout}`
        );
      }
      console.log(`Set GitHub Actions variable PATCHWORK_UPDATE_CHECK_URL=${deployedUrl}.`);
    }
  }

  console.log("\n=== Cloudflare Worker Setup Complete ===");
  console.log(`Worker URL: ${deployedUrl}`);
  if (!opts.setGhVar) {
    console.log("\nNext, set the GitHub Actions repository variable:");
    console.log(
      `  gh variable set PATCHWORK_UPDATE_CHECK_URL --repo ${opts.repo} --body "${deployedUrl}"`
    );
  }
  if (tomlModified) {
    console.log(
      "\nNote: workers/update-proxy/wrangler.toml was updated with your custom domain route.\n" +
        "Remember to commit and push that change to your repository."
    );
  }
}

async function main() {
  const opts = parseSetupArgs(process.argv.slice(2));
  if (opts.help) {
    printUsage();
    return;
  }
  await runSetup(opts);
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
