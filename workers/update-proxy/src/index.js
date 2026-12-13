const DEFAULT_GITHUB_REPO = "karan-banwasi/Patchwork";
const DEFAULT_CACHE_TTL_SECONDS = 600;
const CLIENT_CACHE_MAX_AGE_SECONDS = 300;

const ALLOWED_OS = new Set([
  "windows",
  "darwin",
  "linux",
  "freebsd",
  "openbsd",
  "netbsd",
]);

const ALLOWED_ARCH = new Set([
  "amd64",
  "arm64",
  "386",
  "arm",
  "riscv64",
  "ppc64le",
  "s390x",
]);

const UA_REGEX = /^patchwork\/([^\s()]+)\s+\(([^/\s()]+)\/([^/\s()]+)\)$/i;
const SEMVER_REGEX = /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]{1,32}))?(?:\+[0-9A-Za-z.-]{1,32})?$/;

const textEncoder = new TextEncoder();

/**
 * Parse `patchwork/<version> (<os>/<arch>)` and sanitize against strict allowlists
 * to prevent high-cardinality values in analytics datasets.
 */
export function parseUserAgent(ua) {
  const fallback = { version: "unknown", os: "unknown", arch: "unknown" };
  if (typeof ua !== "string") {
    return fallback;
  }
  const match = UA_REGEX.exec(ua.trim());
  if (!match) {
    return fallback;
  }

  const rawVersion = match[1].trim();
  const rawOS = match[2].trim().toLowerCase();
  const rawArch = match[3].trim().toLowerCase();

  const version =
    rawVersion.length <= 64 && SEMVER_REGEX.test(rawVersion) ? rawVersion : "unknown";
  const os = ALLOWED_OS.has(rawOS) ? rawOS : "unknown";
  const arch = ALLOWED_ARCH.has(rawArch) ? rawArch : "unknown";

  return { version, os, arch };
}

/**
 * Derive a daily-rotating, truncated HMAC-SHA256 hash for same-day DAU deduplication.
 * Raw IPs are never persisted or logged, and changing the date yields an unrelated key.
 */
export async function computeDailyClientHash(secret, dateYYYYMMDD, ip, ua) {
  if (!secret || !ip) {
    return "";
  }
  const subtle = globalThis.crypto?.subtle;
  if (!subtle) {
    return "";
  }

  const rootKey = await subtle.importKey(
    "raw",
    textEncoder.encode(String(secret)),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"]
  );
  const dailyKeyRaw = await subtle.sign(
    "HMAC",
    rootKey,
    textEncoder.encode(String(dateYYYYMMDD))
  );
  const dailyKey = await subtle.importKey(
    "raw",
    dailyKeyRaw,
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"]
  );
  const sig = await subtle.sign(
    "HMAC",
    dailyKey,
    textEncoder.encode(`${ip}|${ua || ""}`)
  );

  const bytes = new Uint8Array(sig);
  let hex = "";
  for (let i = 0; i < 8; i++) {
    hex += bytes[i].toString(16).padStart(2, "0");
  }
  return hex;
}

function parseSemverParts(tag) {
  if (typeof tag !== "string") return null;
  const m = SEMVER_REGEX.exec(tag.trim());
  if (!m) return null;
  return {
    major: Number(m[1]),
    minor: Number(m[2]),
    patch: Number(m[3]),
    prerelease: m[4] ? m[4].split(".") : [],
  };
}

/**
 * Compare two semver tags (`-1` if a < b, `0` if equal, `1` if a > b, `null` if unparseable).
 */
export function compareSemver(a, b) {
  const pa = parseSemverParts(a);
  const pb = parseSemverParts(b);
  if (!pa || !pb) return null;

  if (pa.major !== pb.major) return pa.major < pb.major ? -1 : 1;
  if (pa.minor !== pb.minor) return pa.minor < pb.minor ? -1 : 1;
  if (pa.patch !== pb.patch) return pa.patch < pb.patch ? -1 : 1;

  const preA = pa.prerelease;
  const preB = pb.prerelease;
  if (preA.length === 0 && preB.length === 0) return 0;
  if (preA.length === 0) return 1;
  if (preB.length === 0) return -1;

  const len = Math.max(preA.length, preB.length);
  for (let i = 0; i < len; i++) {
    if (i >= preA.length) return -1;
    if (i >= preB.length) return 1;
    const idA = preA[i];
    const idB = preB[i];
    if (idA === idB) continue;

    const numA = /^\d+$/.test(idA);
    const numB = /^\d+$/.test(idB);
    if (numA && numB) {
      const nA = Number(idA);
      const nB = Number(idB);
      if (nA !== nB) return nA < nB ? -1 : 1;
    } else if (numA !== numB) {
      return numA ? -1 : 1;
    } else {
      return idA < idB ? -1 : 1;
    }
  }
  return 0;
}

/**
 * Select the highest eligible release for the requested channel and trim to public metadata.
 */
export function selectLatestRelease(releasesPayload, channel) {
  const candidates = Array.isArray(releasesPayload)
    ? releasesPayload
    : releasesPayload && typeof releasesPayload === "object"
      ? [releasesPayload]
      : [];

  let best = null;
  for (const rel of candidates) {
    if (!rel || typeof rel !== "object") continue;
    if (rel.draft === true || typeof rel.tag_name !== "string" || !rel.tag_name.trim()) {
      continue;
    }
    if (channel === "stable" && rel.prerelease === true) {
      continue;
    }
    if (!best) {
      best = rel;
      continue;
    }
    const cmp = compareSemver(best.tag_name, rel.tag_name);
    if (cmp !== null && cmp < 0) {
      best = rel;
    }
  }

  if (!best) {
    return null;
  }

  return {
    tag_name: best.tag_name.trim(),
    html_url: typeof best.html_url === "string" ? best.html_url : "",
    channel,
    prerelease: Boolean(best.prerelease),
    published_at:
      typeof best.published_at === "string" && best.published_at
        ? best.published_at
        : typeof best.created_at === "string"
          ? best.created_at
          : "",
  };
}

function jsonResponse(body, status = 200, extraHeaders = {}, isHead = false) {
  const headers = new Headers({
    "Content-Type": "application/json; charset=utf-8",
    "X-Content-Type-Options": "nosniff",
    ...extraHeaders,
  });
  return new Response(isHead ? null : JSON.stringify(body), { status, headers });
}

async function recordMetric({ env, uaHeader, clientIP, channel, now }) {
  try {
    const dataset = env?.INSTALL_METRICS;
    if (!dataset || typeof dataset.writeDataPoint !== "function") {
      return;
    }
    const { version, os, arch } = parseUserAgent(uaHeader);
    const dateYYYYMMDD = now().toISOString().slice(0, 10);
    const dailyHash = await computeDailyClientHash(
      env?.DAILY_SALT_SECRET,
      dateYYYYMMDD,
      clientIP,
      uaHeader
    );
    dataset.writeDataPoint({
      blobs: [version, os, arch, channel, dailyHash],
      doubles: [1],
      indexes: [channel],
    });
  } catch {
    // Analytics must never interrupt update checks.
  }
}

function resolveCacheTTL(env) {
  const parsed = Number.parseInt(String(env?.CACHE_TTL_SECONDS ?? ""), 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : DEFAULT_CACHE_TTL_SECONDS;
}

export async function handleRequest(request, env = {}, ctx = {}, deps = {}) {
  const method = (request.method || "GET").toUpperCase();
  if (method !== "GET" && method !== "HEAD") {
    return jsonResponse(
      { error: "method not allowed" },
      405,
      { Allow: "GET, HEAD", "Cache-Control": "no-store" }
    );
  }

  const isHead = method === "HEAD";
  const url = new URL(request.url);

  if (url.pathname === "/health") {
    return jsonResponse({ ok: true }, 200, { "Cache-Control": "no-store" }, isHead);
  }

  if (url.pathname !== "/v1/latest") {
    return jsonResponse({ error: "not found" }, 404, { "Cache-Control": "no-store" }, isHead);
  }

  const channel = (url.searchParams.get("channel") || "stable").trim().toLowerCase();
  if (channel !== "stable" && channel !== "prerelease") {
    return jsonResponse(
      { error: "invalid channel; expected stable or prerelease" },
      400,
      { "Cache-Control": "no-store" },
      isHead
    );
  }

  const fetchImpl = deps.fetch ?? globalThis.fetch;
  const cache = deps.cache !== undefined ? deps.cache : globalThis.caches?.default ?? null;
  const now = deps.now ?? (() => new Date());

  const uaHeader = request.headers.get("User-Agent") || "";
  const clientIP = request.headers.get("CF-Connecting-IP") || "";

  const metricPromise = recordMetric({ env, uaHeader, clientIP, channel, now });
  if (ctx && typeof ctx.waitUntil === "function") {
    ctx.waitUntil(metricPromise);
  } else {
    await metricPromise;
  }

  const cacheKey = new Request(`https://patchwork-cache.internal/v1/latest?channel=${channel}`);
  if (cache) {
    const cachedResp = await cache.match(cacheKey);
    if (cachedResp) {
      const bodyText = isHead ? null : await cachedResp.text();
      return new Response(bodyText, {
        status: 200,
        headers: {
          "Content-Type": "application/json; charset=utf-8",
          "Cache-Control": `public, max-age=${CLIENT_CACHE_MAX_AGE_SECONDS}`,
          "X-Cache": "HIT",
          "X-Content-Type-Options": "nosniff",
        },
      });
    }
  }

  const repo = (env?.GITHUB_REPO || DEFAULT_GITHUB_REPO).trim();
  const upstreamURL =
    channel === "prerelease"
      ? `https://api.github.com/repos/${repo}/releases?per_page=10`
      : `https://api.github.com/repos/${repo}/releases/latest`;

  const upstreamHeaders = {
    Accept: "application/vnd.github+json",
    "User-Agent": "patchwork-update-proxy",
  };
  if (env?.GITHUB_TOKEN) {
    upstreamHeaders.Authorization = `Bearer ${env.GITHUB_TOKEN}`;
  }

  let upstreamResp;
  try {
    upstreamResp = await fetchImpl(upstreamURL, { headers: upstreamHeaders });
  } catch {
    return jsonResponse(
      { error: "failed to reach upstream release metadata" },
      502,
      { "Cache-Control": "no-store" },
      isHead
    );
  }

  if (!upstreamResp.ok) {
    return jsonResponse(
      { error: `upstream GitHub API returned status ${upstreamResp.status}` },
      502,
      { "Cache-Control": "no-store" },
      isHead
    );
  }

  let rawReleasePayload;
  try {
    rawReleasePayload = await upstreamResp.json();
  } catch {
    return jsonResponse(
      { error: "invalid JSON from upstream GitHub API" },
      502,
      { "Cache-Control": "no-store" },
      isHead
    );
  }

  const selected = selectLatestRelease(rawReleasePayload, channel);
  if (!selected) {
    return jsonResponse(
      { error: "no eligible release found" },
      502,
      { "Cache-Control": "no-store" },
      isHead
    );
  }

  const payloadText = JSON.stringify(selected);
  const ttlSeconds = resolveCacheTTL(env);

  if (cache) {
    const cacheableResp = new Response(payloadText, {
      status: 200,
      headers: {
        "Content-Type": "application/json; charset=utf-8",
        "Cache-Control": `public, max-age=${ttlSeconds}`,
      },
    });
    const putPromise = cache.put(cacheKey, cacheableResp.clone());
    if (ctx && typeof ctx.waitUntil === "function") {
      ctx.waitUntil(putPromise);
    } else {
      await putPromise;
    }
  }

  return new Response(isHead ? null : payloadText, {
    status: 200,
    headers: {
      "Content-Type": "application/json; charset=utf-8",
      "Cache-Control": `public, max-age=${CLIENT_CACHE_MAX_AGE_SECONDS}`,
      "X-Cache": "MISS",
      "X-Content-Type-Options": "nosniff",
    },
  });
}

export default {
  async fetch(request, env, ctx) {
    return handleRequest(request, env, ctx);
  },
};
