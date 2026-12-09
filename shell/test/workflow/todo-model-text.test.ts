/**
 * Pin todo's model-visible text as captured by todo-capture.ts: the tool as
 * registered in main and child sessions, results and refusals, the start
 * rule and compaction refresh, nudges, and the pure list and prompt helpers.
 */
import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { capture } from "../support/todo-capture.ts";

const snapshot = JSON.parse(readFileSync(new URL("../fixtures/todo-model-text.json", import.meta.url), "utf8"));

test("the todo tool is registered as before, byte for byte, schema key order included", async () => {
	const now = await capture();
	assert.deepEqual(now.definitions, snapshot.definitions);
	assert.equal(JSON.stringify(now.definitions), JSON.stringify(snapshot.definitions));
});

test("todo receipts, list refreshes, refusals, start rules and nudges match the fixture byte for byte", async () => {
	const now = await capture();
	assert.equal(now.scripts.length, snapshot.scripts.length);
	for (const [i, script] of now.scripts.entries()) assert.deepEqual(script, snapshot.scripts[i], `script ${i}`);
	assert.deepEqual(now.pure, snapshot.pure);
	assert.deepEqual(now.appended, snapshot.appended);
	assert.equal(JSON.stringify(now), JSON.stringify(snapshot));
	const text = JSON.stringify(snapshot);
	for (const needle of ["jhon-todo-reminder", "jhon-todo-start", "Error: a blocked task needs a note", "stale: ", "## Todo list after compaction", "No todo tasks changed."]) assert.ok(text.includes(needle), `the snapshot holds ${needle}`);
});
