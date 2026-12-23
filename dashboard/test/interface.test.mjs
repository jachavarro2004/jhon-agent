import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { setImmediate } from "node:timers/promises";
import test from "node:test";

const urls = ["/api/sessions", "/api/coverage", "/api/telemetry?days=1", "/api/integrations"];
const nav = ["home", "sessions", "changes", "usage", "memory", "telemetry"];
const element = () => ({ innerHTML: "", addEventListener() {}, querySelector: () => null, querySelectorAll: () => [] });

// Load the production browser entry point; only the DOM, history and HTTP boundaries are stubbed.
async function mount(t, answers, embedded) {
  const events = new Map(), requests = [], root = element(), detail = element();
  const ready = nav.map((page) => ({ dataset: { page }, setAttribute(_, value) { this.current = value; } }));
  const location = { hash: "#/" };
  root.classList = { add: (name) => { root.mode = name; } };
  const globals = {
    location,
    localStorage: { getItem: () => null },
    document: {
      getElementById: (id) => ({ detail, app: root, session: embedded && { textContent: JSON.stringify(embedded) } })[id],
      querySelector: (s) => (["[data-copy]", "[data-help]"].includes(s) ? element() : null),
      querySelectorAll: (s) => (s === ".nav a" ? ready : []),
      addEventListener() {},
    },
    window: { addEventListener: (type, fn) => events.set(type, fn) },
    setInterval: () => {},
    fetch: async (url) => {
      requests.push(url);
      if (!answers.has(url)) throw new Error(`Unexpected request: ${url}`);
      const data = answers.get(url);
      return data instanceof Error ? { ok: false, status: 503, text: async () => data.message } : { ok: true, json: async () => data };
    },
  };
  for (const [key, value] of Object.entries(globals)) {
    const previous = Object.getOwnPropertyDescriptor(globalThis, key);
    Object.defineProperty(globalThis, key, { configurable: true, writable: true, value });
    t.after(() => previous ? Object.defineProperty(globalThis, key, previous) : Reflect.deleteProperty(globalThis, key));
  }
  await import(`../app.js?${encodeURIComponent(t.name)}`);
  await setImmediate();
  return { detail, requests, root, current: () => ready.find((link) => link.current === "true")?.dataset.page,
    navigate: (hash) => { location.hash = hash; return events.get("hashchange")(); } };
}

const defaults = (sessions) => new Map([
  [urls[0], sessions], [urls[1], { listed: 80, capped: true }], [urls[2], { events: 0 }],
  [urls[3], [{ display: "Engram", state: "off", reason: "disabled" }]],
]);

test("the Astro shell keeps the six real destinations and the offline inlining tags", () => {
  const shell = readFileSync(new URL("../src/pages/index.astro", import.meta.url), "utf8").replaceAll(" is:inline", "");
  const css = '<link rel="stylesheet" href="app.css">';
  const palette = '<link rel="stylesheet" href="palette.css">';
  const script = '<script type="module" src="app.js"></script>';
  for (const tag of [css, palette, script]) assert.equal(shell.split(tag).length, 2, tag);
  assert.ok(shell.indexOf(css) < shell.indexOf(palette));
  for (const route of ["#/", ...nav.slice(1).map((page) => `#/${page}`)]) assert.ok(shell.includes(`"${route}"`), route);
  assert.doesNotMatch(shell, /#\/live|running now|https?:\/\//i);
});

test("the Home journal uses audited work and leads from a review to its session audit", async (t) => {
  const when = new Date().toISOString();
  const session = (id, name, title, summary) => ({ id, name, project: name, title, runtime: "pi", modified: when, summary });
  const a = session("a1", "North", "An audited <request>", { status: "findings", change: "export", violation: 1,
    changes: ["export", "notes"], processed: 1500, active_ms: 120000, checks: [{ title: "Not tested", violation: 1 }],
    usage: { rows: [{ model: "recorded", total: 1500, cost: 1.24 }] } });
  const b = session("b2", "South", "Same change name in another project", { status: "clean", change: "export" });
  const c = session("c3", "North", "Waiting for audit", null);
  const answers = defaults([a, b, c]);
  answers.set("/api/session/a1", { session: a, view: { status: "findings", summary: { findings: { violation: 1 } } } });
  const app = await mount(t, answers);
  assert.equal(app.current(), "home");
  assert.deepEqual(app.requests, urls);
  assert.ok(app.detail.innerHTML.includes("Work journal"), "Home has a work journal");
  assert.match(app.detail.innerHTML, /href="#\/c\/North\/export"/);
  assert.match(app.detail.innerHTML, /href="#\/c\/South\/export"/);
  assert.match(app.detail.innerHTML, /href="#\/c\/North\/notes"/);
  assert.ok(app.detail.innerHTML.includes("$1.24 recorded"), "shows the latest session's recorded cost");
  assert.match(app.detail.innerHTML, /not tested/);
  assert.match(app.detail.innerHTML, /Engram · off/);
  assert.match(app.detail.innerHTML, /80 most recent/);
  assert.match(app.detail.innerHTML, /Waiting for audit/);
  assert.match(app.detail.innerHTML, /href="#\/s\/a1"/);
  assert.doesNotMatch(app.detail.innerHTML, /#\/live|running now|<request>|\$0\.00/i);
  await app.navigate("#/s/a1");
  assert.equal(app.current(), "sessions");
  assert.deepEqual(app.requests, [...urls, "/api/session/a1"]);
  assert.match(app.detail.innerHTML, /An audited &#60;request&#62;/);
  assert.match(app.detail.innerHTML, /Re-audit/);
});

async function homeCostCard(t, now, piRows, claudeRows) {
  const session = (id, runtime, processed, rows) => ({
    id, name: "North", project: "North", runtime, modified: now.toISOString(),
    summary: { status: "clean", change: "ship", processed, active_ms: 60000,
      usage: { rows: rows.map((row) => ({ model: "fixture", ...row })) } },
  });
  const { detail, requests } = await mount(t, defaults([
    session("a1", "pi", 2000, piRows), session("b2", "claude-code", 1000, claudeRows),
  ]));
  assert.deepEqual(requests, urls);
  const card = detail.innerHTML.match(/<section[^>]*aria-labelledby="cost-h"[^>]*>[\s\S]*?<\/section>/)?.[0];
  assert.ok(card, "Home has a cost card");
  assert.match(card, /<strong>3K<\/strong> tokens · <strong>2m<\/strong> active/);
  assert.match(card, /href="#\/usage"/);
  return card;
}

const localDayAt = (now, offset) => {
  const day = new Date(now.getFullYear(), now.getMonth(), now.getDate() + offset);
  return `${day.getFullYear()}-${String(day.getMonth() + 1).padStart(2, "0")}-${String(day.getDate()).padStart(2, "0")}`;
};

test("Home's cost card shows recorded money and coverage for undated rows", async (t) => {
  const card = await homeCostCard(t, new Date(), [{ total: 2000, cost: 4.10 }], [{ total: 1000, cost: null }]);
  assert.match(card, /\$4\.10 · pi only/);
});

test("Home excludes old usage rows even when the session was modified today", async (t) => {
  const now = new Date();
  const card = await homeCostCard(t, now, [
    { day: localDayAt(now, 0), total: 1500, cost: 4.10 },
    { day: localDayAt(now, -8), total: 500, cost: 8.25 },
  ], [{ day: localDayAt(now, 0), total: 1000, cost: null }]);
  assert.match(card, /\$4\.10 · pi only/);
});

test("Home includes both range boundaries and bases coverage only on included rows", async (t) => {
  const now = new Date();
  const card = await homeCostCard(t, now, [
    { day: localDayAt(now, -6), total: 600, cost: 2.10 },
    { day: localDayAt(now, 0), total: 700, cost: 2 },
    { day: localDayAt(now, 1), total: 700, cost: 5 },
  ], [{ day: localDayAt(now, -7), total: 1000, cost: null }]);
  assert.match(card, /recorded cost: \$4\.10</);
  assert.doesNotMatch(card, /pi only/);
});

test("empty Home doesn't invent work or a running count", async (t) => {
  const { detail, requests } = await mount(t, defaults([]));
  assert.deepEqual(requests, urls);
  assert.match(detail.innerHTML, /No audited session names a change\./);
  assert.match(detail.innerHTML, /No session yet\./);
  assert.match(detail.innerHTML, /Nothing to review in this range\./);
  assert.match(detail.innerHTML, /No audited usage in this range\./);
  assert.match(detail.innerHTML, /no money recorded/);
  assert.doesNotMatch(detail.innerHTML, /#\/s\/|#\/c\/|#\/live|running now|\$0\.00/i);
});

test("the change dossier uses current evidence and real neighboring change and audit links", async (t) => {
  const modified = new Date().toISOString();
  const changes = [
    { name: "first", project: "One", sessions: [], ldd: null },
    { name: "current", project: "Two", sessions: [{ id: "a1", title: "Recorded session", modified }], ldd: {
      slices: [{ name: "Export step", total: 1, completed: 1 }], completed: 1, total: 1, route: "verified",
      tests: { passed: true, count: 3, at: modified }, artifacts: [{ artifact: "tasks.md", state: "done" }],
    } },
    { name: "last", project: "Three", sessions: [], ldd: null },
  ];
  const answers = defaults([]).set("/api/changes", changes);
  const app = await mount(t, answers);
  await app.navigate("#/c/Two/current");
  assert.equal(app.current(), "changes");
  assert.deepEqual(app.requests, [...urls, "/api/changes"]);
  assert.match(app.detail.innerHTML, /Today/);
  assert.match(app.detail.innerHTML, /Export step/);
  assert.ok(app.detail.innerHTML.includes("Evidence"), "The dossier groups recorded evidence");
  assert.match(app.detail.innerHTML, /✓ passed 3/);
  assert.match(app.detail.innerHTML, /href="#\/c\/One\/first"[^>]*>[^<]*Previous/);
  assert.match(app.detail.innerHTML, /href="#\/c\/Three\/last"[^>]*>[^<]*Next/);
  assert.match(app.detail.innerHTML, /href="#\/s\/a1"/);
  assert.doesNotMatch(app.detail.innerHTML, /Prism|owner wait|#\/live/i);
});

test("offline audit renders the same session without network or a re-audit control", async (t) => {
  const app = await mount(t, new Map(), { session: { title: "Offline report", id: "a1", project: "One" }, view: { status: "clean", summary: { changes: 0, subagents: 0, findings: { violation: 0, suspect: 0 } } } });
  assert.equal(app.root.mode, "single");
  assert.deepEqual(app.requests, []);
  assert.match(app.detail.innerHTML, /Offline report/);
  assert.match(app.detail.innerHTML, /role="tablist"/);
  assert.doesNotMatch(app.detail.innerHTML, /Re-audit/);
});
