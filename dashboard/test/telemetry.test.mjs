import assert from "node:assert/strict";
import { test } from "node:test";
import * as dashboard from "../app.js";

const hooks = [
  { name: "safety-guard", count: 5, allow: 1, provisional_allow: 1, deny: 1, ask: 1, context: 1, error: 0, p50_ms: 40, p95_ms: 90 },
  { name: "format-edit", count: 1, allow: 1, deny: 0, ask: 0, context: 0, error: 0, p50_ms: null, p95_ms: null },
];

test("hook table separates provisional allows, including with an older server", () => {
  assert.equal(typeof dashboard.telemetryHooksTable, "function", "the telemetry view must render its separate decision counts");
  const html = dashboard.telemetryHooksTable(hooks);
  assert.match(html, /<th class="n">Allow<\/th><th class="n">Provisional allow<\/th>/);
  const prefix = (name, count, allow, provisional) =>
    `<td><code>${name}</code></td><td class="n">${count}</td><td class="n">${allow}</td><td class="n">${provisional}</td>`;
  assert.ok(html.includes(prefix("safety-guard", 5, 1, 1)));
  assert.ok(html.includes(prefix("format-edit", 1, 1, 0)));
  assert.match(html, /<td class="n">40ms<\/td><td class="n">90ms<\/td>/);
});

test("hook record totals and refusal share still include all records", () => {
  const { decisions, denies, denyShare } = dashboard.telemetryFigures({ hooks });
  assert.deepEqual([decisions, denies, denyShare], [6, 1, 1 / 6]);
});
