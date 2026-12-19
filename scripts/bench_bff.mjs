#!/usr/bin/env node

const GO_URL = (process.env.GO_URL || "http://127.0.0.1:18080").replace(/\/+$/, "");
const BFF_URL = (process.env.BFF_URL || "http://127.0.0.1:13000").replace(/\/+$/, "");
const APP_ORIGIN = process.env.APP_ORIGIN || BFF_URL;
const USERNAME = process.env.BENCH_USER || "sv02";
const PASSWORD = process.env.BENCH_PASSWORD || "Student@12345";
const CONCURRENCY = Number(process.env.BENCH_CONCURRENCY || "10");
const READ_ITERATIONS = Number(process.env.BENCH_READ_ITERATIONS || "100");
const WRITE_ITERATIONS = Number(process.env.BENCH_WRITE_ITERATIONS || "20");

function percentile(sorted, p) {
  if (sorted.length === 0) return 0;
  const idx = Math.min(sorted.length - 1, Math.ceil((p / 100) * sorted.length) - 1);
  return sorted[Math.max(0, idx)];
}

async function runPool(count, concurrency, requestsPerIter, fn) {
  const latencies = [];
  let cursor = 0;
  const startAll = performance.now();
  async function worker() {
    while (true) {
      const idx = cursor++;
      if (idx >= count) return;
      const t0 = performance.now();
      await fn(idx);
      latencies.push(performance.now() - t0);
    }
  }
  await Promise.all(Array.from({ length: Math.min(concurrency, count) }, () => worker()));
  const totalMs = performance.now() - startAll;
  const sorted = latencies.slice().sort((a, b) => a - b);
  const iterPerSec = count / (totalMs / 1000);
  return {
    count,
    requestsPerIter,
    totalMs,
    iterPerSec: iterPerSec.toFixed(1),
    httpRps: (iterPerSec * requestsPerIter).toFixed(1),
    p50: percentile(sorted, 50).toFixed(2),
    p95: percentile(sorted, 95).toFixed(2),
    p99: percentile(sorted, 99).toFixed(2),
  };
}

async function loginGo() {
  const res = await fetch(`${GO_URL}/api/v1/login`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ username: USERNAME, password: PASSWORD }),
  });
  if (!res.ok) throw new Error(`Go login failed: ${res.status}`);
  const data = await res.json();
  return data.access_token;
}

async function loginBff() {
  const res = await fetch(`${BFF_URL}/api/auth/login`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      Origin: APP_ORIGIN,
      "X-CSRF-Protection": "1",
    },
    body: JSON.stringify({ username: USERNAME, password: PASSWORD }),
  });
  if (!res.ok) throw new Error(`BFF login failed: ${res.status}`);
  const setCookie = res.headers.get("set-cookie");
  if (!setCookie) throw new Error("BFF login missing Set-Cookie");
  return setCookie.split(";")[0];
}

async function assertOk(res, label, consumeBody = false) {
  if (!res.ok) {
    throw new Error(`${label} failed with HTTP ${res.status}: ${await res.text()}`);
  }
  if (consumeBody && res.status !== 204 && res.status !== 205) {
    await res.arrayBuffer();
  }
  return res;
}

async function main() {
  const token = await loginGo();
  const cookie = await loginBff();

  const goHeaders = { Authorization: `Bearer ${token}` };
  const bffHeaders = {
    Cookie: cookie,
    Origin: APP_ORIGIN,
    "X-CSRF-Protection": "1",
  };

  // Discover seeded semester & MATH101 L02 section (capacity 5, no lab) for write roundtrip.
  const semestersRes = await assertOk(
    await fetch(`${GO_URL}/api/v1/semesters`, { headers: goHeaders }),
    "semesters",
  );
  const semesters = await semestersRes.json();
  const semesterId = semesters.items[0].semester_id;

  const offeringsRes = await assertOk(
    await fetch(`${GO_URL}/api/v1/semesters/${semesterId}/offerings?q=MATH101`, { headers: goHeaders }),
    "offerings",
  );
  const offerings = await offeringsRes.json();
  const mathOfferingId = offerings.items[0].offering_id;

  const sectionsRes = await assertOk(
    await fetch(`${GO_URL}/api/v1/offerings/${mathOfferingId}/sections`, { headers: goHeaders }),
    "sections",
  );
  const sections = await sectionsRes.json();
  const mathL02 = sections.items.find((s) => s.section_code === "L02") || sections.items[0];

  const readGo = await runPool(READ_ITERATIONS, CONCURRENCY, 3, async () => {
    await assertOk(await fetch(`${GO_URL}/api/v1/semesters`, { headers: goHeaders }), "go semesters", true);
    await assertOk(
      await fetch(`${GO_URL}/api/v1/semesters/${semesterId}/offerings?q=CS&page=1&page_size=20`, { headers: goHeaders }),
      "go offerings",
      true,
    );
    await assertOk(
      await fetch(`${GO_URL}/api/v1/enrollments/details?semester_id=${semesterId}`, { headers: goHeaders }),
      "go enrollment details",
      true,
    );
  });

  const readBff = await runPool(READ_ITERATIONS, CONCURRENCY, 3, async () => {
    await assertOk(await fetch(`${BFF_URL}/api/v1/semesters`, { headers: bffHeaders }), "bff semesters", true);
    await assertOk(
      await fetch(`${BFF_URL}/api/v1/semesters/${semesterId}/offerings?q=CS&page=1&page_size=20`, { headers: bffHeaders }),
      "bff offerings",
      true,
    );
    await assertOk(
      await fetch(`${BFF_URL}/api/v1/enrollments/details?semester_id=${semesterId}`, { headers: bffHeaders }),
      "bff enrollment details",
      true,
    );
  });

  // Serial write roundtrip (register + cancel) with per-attempt request_id matching M1.6/00010 flow
  const writeGo = await runPool(WRITE_ITERATIONS, 1, 2, async () => {
    const reg = await assertOk(
      await fetch(`${GO_URL}/api/v1/registrations`, {
        method: "POST",
        headers: { ...goHeaders, "Content-Type": "application/json" },
        body: JSON.stringify({ section_id: mathL02.section_id, request_id: crypto.randomUUID() }),
      }),
      "go register",
    );
    const receipt = await reg.json();
    await assertOk(
      await fetch(`${GO_URL}/api/v1/registrations/cancel`, {
        method: "POST",
        headers: { ...goHeaders, "Content-Type": "application/json" },
        body: JSON.stringify({ enrollment_id: receipt.enrollment_id, request_id: crypto.randomUUID() }),
      }),
      "go cancel",
      true,
    );
  });

  const writeBff = await runPool(WRITE_ITERATIONS, 1, 2, async () => {
    const reg = await assertOk(
      await fetch(`${BFF_URL}/api/v1/registrations`, {
        method: "POST",
        headers: { ...bffHeaders, "Content-Type": "application/json" },
        body: JSON.stringify({ section_id: mathL02.section_id, request_id: crypto.randomUUID() }),
      }),
      "bff register",
    );
    const receipt = await reg.json();
    await assertOk(
      await fetch(`${BFF_URL}/api/v1/registrations/cancel`, {
        method: "POST",
        headers: { ...bffHeaders, "Content-Type": "application/json" },
        body: JSON.stringify({ enrollment_id: receipt.enrollment_id, request_id: crypto.randomUUID() }),
      }),
      "bff cancel",
      true,
    );
  });

  // Cleanup sessions
  await fetch(`${GO_URL}/api/v1/logout`, { method: "POST", headers: goHeaders });
  await fetch(`${BFF_URL}/api/auth/logout`, { method: "POST", headers: bffHeaders });

  console.log(JSON.stringify({ readGo, readBff, writeGo, writeBff }, null, 2));
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
