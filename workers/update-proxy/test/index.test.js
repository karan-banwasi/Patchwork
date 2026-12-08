import test from "node:test";
import assert from "node:assert/strict";
import {
  parseUserAgent,
  computeDailyClientHash,
  compareSemver,
  selectLatestRelease,
  handleRequest,
} from "../src/index.js";

function createMockCache() {
  const store = new Map();
  return {
    async match(req) {
      const hit = store.get(req.url);
      return hit ? hit.clone() : undefined;
    },
    async put(req, resp) {
      store.set(req.url, resp.clone());
    },
  };
}

function createMockContext() {
  const tasks = [];
  return {
    waitUntil(promise) {
      tasks.push(Promise.resolve(promise));
    },
    async flush() {
      await Promise.all(tasks);
    },
  };
}

test("parseUserAgent extracts valid values and sanitizes invalid/high-cardinality inputs", () => {
  assert.deepEqual(parseUserAgent("patchwork/v0.4.0 (windows/amd64)"), {
    version: "v0.4.0",
    os: "windows",
    arch: "amd64",
  });
  assert.deepEqual(parseUserAgent("Patchwork/0.5.0-rc.1 (Darwin/ARM64)"), {
    version: "0.5.0-rc.1",
    os: "darwin",
    arch: "arm64",
  });
  assert.deepEqual(parseUserAgent("patchwork/not-semver (solaris/sparc)"), {
    version: "unknown",
    os: "unknown",
    arch: "unknown",
  });
  assert.deepEqual(parseUserAgent("curl/8.5.0"), {
    version: "unknown",
    os: "unknown",
    arch: "unknown",
  });
  assert.deepEqual(parseUserAgent(undefined), {
    version: "unknown",
    os: "unknown",
    arch: "unknown",
  });
});

test("computeDailyClientHash is deterministic per day, rotates across days, and returns empty without secret/IP", async () => {
  assert.equal(await computeDailyClientHash("", "2026-12-08", "1.2.3.4", "patchwork/v0.4.0 (linux/amd64)"), "");
  assert.equal(await computeDailyClientHash("top-secret", "2026-12-08", "", "patchwork/v0.4.0 (linux/amd64)"), "");

  const h1 = await computeDailyClientHash("top-secret", "2026-12-08", "203.0.113.5", "patchwork/v0.4.0 (linux/amd64)");
  const h2 = await computeDailyClientHash("top-secret", "2026-12-08", "203.0.113.5", "patchwork/v0.4.0 (linux/amd64)");
  const hNextDay = await computeDailyClientHash("top-secret", "2026-12-09", "203.0.113.5", "patchwork/v0.4.0 (linux/amd64)");
  const hOtherIP = await computeDailyClientHash("top-secret", "2026-12-08", "203.0.113.6", "patchwork/v0.4.0 (linux/amd64)");

  assert.match(h1, /^[0-9a-f]{16}$/);
  assert.equal(h1, h2);
  assert.notEqual(h1, hNextDay);
  assert.notEqual(h1, hOtherIP);
});

test("compareSemver and selectLatestRelease pick highest eligible release per channel", () => {
  assert.equal(compareSemver("v0.4.0", "v0.4.1"), -1);
  assert.equal(compareSemver("v0.5.0-rc.1", "v0.5.0"), -1);
  assert.equal(compareSemver("v0.5.0-beta.2", "v0.5.0-rc.1"), -1);

  const releases = [
    { tag_name: "v0.6.0-draft", draft: true, prerelease: false, html_url: "u0" },
    { tag_name: "v0.5.0-rc.1", draft: false, prerelease: true, html_url: "u1", published_at: "2026-12-01T00:00:00Z" },
    { tag_name: "v0.4.0", draft: false, prerelease: false, html_url: "u2", published_at: "2026-11-01T00:00:00Z" },
    { tag_name: "v0.3.9", draft: false, prerelease: false, html_url: "u3" },
  ];

  assert.deepEqual(selectLatestRelease(releases, "stable"), {
    tag_name: "v0.4.0",
    html_url: "u2",
    channel: "stable",
    prerelease: false,
    published_at: "2026-11-01T00:00:00Z",
  });
  assert.deepEqual(selectLatestRelease(releases, "prerelease"), {
    tag_name: "v0.5.0-rc.1",
    html_url: "u1",
    channel: "prerelease",
    prerelease: true,
    published_at: "2026-12-01T00:00:00Z",
  });
});

test("GET /health returns 200 without recording analytics", async () => {
  let writes = 0;
  const ctx = createMockContext();
  const resp = await handleRequest(
    new Request("https://updates.example.com/health"),
    { INSTALL_METRICS: { writeDataPoint() { writes++; } } },
    ctx
  );
  await ctx.flush();
  assert.equal(resp.status, 200);
  assert.deepEqual(await resp.json(), { ok: true });
  assert.equal(writes, 0);
});

test("GET /v1/latest caches upstream response and records metrics on both cache MISS and HIT", async () => {
  const cache = createMockCache();
  const dataPoints = [];
  let fetchCalls = 0;
  let seenAuth = "";

  const mockFetch = async (url, init) => {
    fetchCalls++;
    seenAuth = init?.headers?.Authorization || "";
    assert.equal(url, "https://api.github.com/repos/karan-banwasi/Patchwork/releases/latest");
    return new Response(
      JSON.stringify({
        tag_name: "v0.4.0",
        html_url: "https://github.com/karan-banwasi/Patchwork/releases/tag/v0.4.0",
        draft: false,
        prerelease: false,
        published_at: "2026-11-01T00:00:00Z",
        assets: [{ name: "should-be-trimmed" }],
      }),
      { status: 200, headers: { "Content-Type": "application/json" } }
    );
  };

  const env = {
    GITHUB_REPO: "karan-banwasi/Patchwork",
    GITHUB_TOKEN: "gh-pat-test",
    DAILY_SALT_SECRET: "daily-secret",
    CACHE_TTL_SECONDS: "600",
    INSTALL_METRICS: {
      writeDataPoint(dp) {
        dataPoints.push(dp);
      },
    },
  };

  const deps = {
    fetch: mockFetch,
    cache,
    now: () => new Date("2026-12-08T12:00:00Z"),
  };

  // First request: MISS
  const ctx1 = createMockContext();
  const resp1 = await handleRequest(
    new Request("https://updates.example.com/v1/latest?channel=stable", {
      headers: {
        "User-Agent": "patchwork/v0.3.9 (darwin/arm64)",
        "CF-Connecting-IP": "198.51.100.10",
      },
    }),
    env,
    ctx1,
    deps
  );
  await ctx1.flush();

  assert.equal(resp1.status, 200);
  assert.equal(resp1.headers.get("X-Cache"), "MISS");
  assert.equal(resp1.headers.get("X-Content-Type-Options"), "nosniff");
  assert.equal(seenAuth, "Bearer gh-pat-test");
  const body1 = await resp1.json();
  assert.deepEqual(body1, {
    tag_name: "v0.4.0",
    html_url: "https://github.com/karan-banwasi/Patchwork/releases/tag/v0.4.0",
    channel: "stable",
    prerelease: false,
    published_at: "2026-11-01T00:00:00Z",
  });
  assert.equal(fetchCalls, 1);

  // Second request: HIT (GitHub NOT called again, metrics STILL recorded)
  const ctx2 = createMockContext();
  const resp2 = await handleRequest(
    new Request("https://updates.example.com/v1/latest", {
      headers: {
        "User-Agent": "patchwork/v0.4.0 (windows/amd64)",
        "CF-Connecting-IP": "198.51.100.11",
      },
    }),
    env,
    ctx2,
    deps
  );
  await ctx2.flush();

  assert.equal(resp2.status, 200);
  assert.equal(resp2.headers.get("X-Cache"), "HIT");
  assert.deepEqual(await resp2.json(), body1);
  assert.equal(fetchCalls, 1);

  assert.equal(dataPoints.length, 2);
  assert.equal(dataPoints[0].blobs[0], "v0.3.9");
  assert.equal(dataPoints[0].blobs[1], "darwin");
  assert.equal(dataPoints[0].blobs[2], "arm64");
  assert.equal(dataPoints[0].blobs[3], "stable");
  assert.match(dataPoints[0].blobs[4], /^[0-9a-f]{16}$/);
  assert.deepEqual(dataPoints[0].doubles, [1]);
  assert.deepEqual(dataPoints[0].indexes, ["stable"]);
  assert.equal(dataPoints[1].blobs[0], "v0.4.0");
  assert.equal(dataPoints[1].blobs[1], "windows");
  assert.equal(dataPoints[1].blobs[2], "amd64");
  assert.notEqual(dataPoints[0].blobs[4], dataPoints[1].blobs[4]);
});

test("GET /v1/latest?channel=prerelease selects prerelease tag from releases list", async () => {
  const cache = createMockCache();
  const ctx = createMockContext();
  const resp = await handleRequest(
    new Request("https://updates.example.com/v1/latest?channel=prerelease"),
    {},
    ctx,
    {
      cache,
      fetch: async (url) => {
        assert.equal(url, "https://api.github.com/repos/karan-banwasi/Patchwork/releases?per_page=10");
        return new Response(
          JSON.stringify([
            { tag_name: "v0.4.0", prerelease: false, draft: false, html_url: "u4" },
            { tag_name: "v0.5.0-rc.2", prerelease: true, draft: false, html_url: "u5" },
          ]),
          { status: 200 }
        );
      },
    }
  );
  await ctx.flush();
  assert.equal(resp.status, 200);
  const body = await resp.json();
  assert.equal(body.tag_name, "v0.5.0-rc.2");
  assert.equal(body.prerelease, true);
  assert.equal(body.channel, "prerelease");
});

test("handles invalid channel (400), unknown path (404), and disallowed method (405)", async () => {
  const ctx = createMockContext();
  const badChan = await handleRequest(new Request("https://updates.example.com/v1/latest?channel=nightly"), {}, ctx);
  assert.equal(badChan.status, 400);

  const notFound = await handleRequest(new Request("https://updates.example.com/unknown"), {}, ctx);
  assert.equal(notFound.status, 404);

  const badMethod = await handleRequest(new Request("https://updates.example.com/v1/latest", { method: "POST" }), {}, ctx);
  assert.equal(badMethod.status, 405);
  assert.equal(badMethod.headers.get("Allow"), "GET, HEAD");
});

test("returns 502 without caching on upstream error and survives analytics failures", async () => {
  const cache = createMockCache();
  let calls = 0;

  const env = {
    INSTALL_METRICS: {
      writeDataPoint() {
        throw new Error("analytics unavailable");
      },
    },
  };

  const ctx1 = createMockContext();
  const failResp = await handleRequest(
    new Request("https://updates.example.com/v1/latest"),
    env,
    ctx1,
    {
      cache,
      fetch: async () => {
        calls++;
        return new Response("rate limited", { status: 403 });
      },
    }
  );
  await ctx1.flush();
  assert.equal(failResp.status, 502);
  assert.equal(failResp.headers.get("Cache-Control"), "no-store");

  // Subsequent request must hit upstream again (502 was not cached) and succeed despite analytics throwing
  const ctx2 = createMockContext();
  const okResp = await handleRequest(
    new Request("https://updates.example.com/v1/latest"),
    env,
    ctx2,
    {
      cache,
      fetch: async () => {
        calls++;
        return new Response(JSON.stringify({ tag_name: "v0.4.0", html_url: "u" }), { status: 200 });
      },
    }
  );
  await ctx2.flush();
  assert.equal(okResp.status, 200);
  assert.equal(calls, 2);
});
