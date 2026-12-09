/**
 * The top row and the status bar (T174-S3), drawn to design/shell-tui 01 (180
 * columns) and 04 (the narrow form, 100): the top row is `力 repo  path` and
 * nothing else; the status bar is branch │ sandbox on the left and
 * model · effort │ ctx │ cost on the right. Row snapshots through test/support/rows.ts.
 *
 * Truncation order (written down here, pinned below): under 140 columns the
 * narrow form drops the meter and caps the branch at 18 cells. When a row
 * still does not fit, the branch shortens first (down to 8 cells), then
 * these go, one at a time: the meter, the profile, the compaction note,
 * model · effort, sandbox, the branch, ctx, the mode's badge. The cost is
 * the last to go.
 *
 *   cd shell && node --experimental-strip-types --test test/ui/ui-bars.test.ts
 */
import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import test, { type TestContext } from "node:test";
import { visibleWidth } from "@earendil-works/pi-tui";
import { BRANCH_MIN_CELLS, NARROW_BELOW, NARROW_BRANCH_CELLS, compactAt, compactionPercent, compactionTokens, formatCost, formatTokens, renderStatusBar, renderTopRow, tildePath, type BarModel } from "../../lib/ui/components/bars.ts";
import { chromeSurface, setChromeSurface } from "../../lib/ui/panels/shell-panel.ts";
import { stripAnsi } from "../../lib/ui/primitives/index.ts";
import { assertRows, plainTheme, spread, padded } from "../support/rows.ts";
import { envOverrides, memorySettings, useMemorySettings } from "../support/fake-jhon-settings.ts";

// The design's story (design/shell-tui/.src/parts.py): acme_app, mid-slice 3.
const acme = (overrides: Partial<BarModel> = {}): BarModel => ({
	cwd: "/home/dev/acme_app", branch: "feat/add-invoice-export", sandbox: "on",
	modelId: "opus-5-5", effort: "high", contextPercent: 38, contextWindow: 272_000, costTotal: 1.42, subscription: false,
	...overrides,
});
// A home that is not the path's, so the top row shows it whole, as the artboard does.
const ELSEWHERE = "/home/owner";
const tagged = { fg: (role: string, text: string) => `<${role}>${text}</${role}>`, bold: (text: string) => `<b>${text}</b>` };

function surface(t: TestContext, value: "transparent" | "tinted") {
	const before = chromeSurface();
	setChromeSurface(value);
	t.after(() => setChromeSurface(before));
}

test("the top row is the design's: ` 力 acme_app  /home/dev/acme_app` and nothing else, at 180 and 100 columns", () => {
	assertRows((width, theme) => [renderTopRow(acme(), theme, width, { home: ELSEWHERE })], (width) => [padded(" 力 acme_app  /home/dev/acme_app", width)], "top row");
});

test("the top row shows the home as ~", () => {
	assertRows((width, theme) => [renderTopRow(acme(), theme, width, { home: "/home/dev" })], (width) => [padded(" 力 acme_app  ~/acme_app", width)], "top row");
	assert.equal(tildePath("/home/dev", "/home/dev"), "~");
	assert.equal(tildePath("/home/dev/", "/home/dev"), "~");
	assert.equal(tildePath("/home/devel/x", "/home/dev"), "/home/devel/x", "a sibling folder that shares the prefix is not the home");
	assert.equal(tildePath("/srv/acme", "/home/dev"), "/srv/acme");
});

test("the top row carries no session name, model, profile or anything else of the model", () => {
	const row = stripAnsi(renderTopRow(acme({ profile: "team", mode: "yolo" }), plainTheme, 180, { home: "/home/dev" }));
	assert.equal(row.trimEnd(), " 力 acme_app  ~/acme_app");
});

test("the top row's roles: 力 accent bold, the name text bold, the path dim", () => {
	const row = renderTopRow(acme(), tagged, 180, { home: "/home/dev" });
	assert.match(row, /^ <b><accent>力<\/accent><\/b> <b><text>acme_app<\/text><\/b> {2}<dim>~\/acme_app<\/dim> +$/);
});

test("narrowing, the top row clips the path first, then the name; always exactly the width", () => {
	const at = (width: number) => stripAnsi(renderTopRow(acme({ cwd: "/srv/projects/acme_app" }), plainTheme, width, { home: ELSEWHERE }));
	assert.equal(at(30), " 力 acme_app  /srv/projects/a…");
	assert.equal(at(16), " 力 acme_app  /…");
	assert.equal(at(14), " 力 acme_app  ", "no room for one path cell beside its ellipsis: the path goes");
	assert.equal(at(8), " 力 acm…");
	for (let width = 0; width <= 60; width++) assert.equal(visibleWidth(at(width)), width, `${width}`);
});

test("under a multiplexer that shows the path, the top row names the project alone (L112)", () => {
	assert.equal(stripAnsi(renderTopRow(acme({ hostShowsPath: true }), plainTheme, 100, { home: ELSEWHERE })), padded(" 力 acme_app", 100));
});

test("the status bar is the design's at 180 (01) and in the narrow form at 100 (04)", () => {
	assertRows((width, theme) => [renderStatusBar(acme(), theme, width)], {
		180: [spread(" ⎇ feat/add-invoice-export │ sandbox on", "opus-5-5 · high │ ctx ▰▰▰▱▱▱▱▱ 38% │ $1.42 ", 180)],
		100: [spread(" ⎇ feat/add-invoice-… │ sandbox on", "opus-5-5 · high │ ctx 38% │ $1.42 ", 100)],
	}, "status bar");
});

test("the narrow form starts under 140 columns: no meter, the branch capped at 18 cells", () => {
	assert.equal(NARROW_BELOW, 140);
	assert.equal(NARROW_BRANCH_CELLS, 18);
	assert.match(stripAnsi(renderStatusBar(acme(), plainTheme, 140)), /feat\/add-invoice-export .* ctx ▰▰▰▱▱▱▱▱ 38%/);
	assert.match(stripAnsi(renderStatusBar(acme(), plainTheme, 139)), /feat\/add-invoice-… .* ctx 38%/);
	assert.match(stripAnsi(renderStatusBar(acme(), plainTheme, 100, { narrow: false })), /feat\/add-invoice-export .* ctx ▰▰▰▱▱▱▱▱ 38%/, "the form can be asked for");
	assert.match(stripAnsi(renderStatusBar(acme({ branch: "main" }), plainTheme, 100)), /^ ⎇ main │ sandbox on +/, "a short branch stays whole");
});

test("the status bar's roles: ⎇ accent, the branch text, │ faint, sandbox dim, on ok, model text, effort muted, ctx dim, the meter in its tone, % and cost text", () => {
	const row = renderStatusBar(acme(), tagged, 400);
	for (const piece of [
		/^ <accent>⎇<\/accent> <text>feat\/add-invoice-export<\/text>/, /<mdHr> │ <\/mdHr><dim>sandbox<\/dim> <success>on<\/success>/,
		/<text>opus-5-5<\/text><dim> · <\/dim><muted>high<\/muted><mdHr> │ <\/mdHr>/,
		/<dim>ctx<\/dim> <success>▰▰▰▱▱▱▱▱<\/success> <text>38%<\/text><mdHr> │ <\/mdHr><text>\$1\.42<\/text> $/,
	]) assert.match(row, piece);
	assert.match(renderStatusBar(acme({ contextPercent: 75 }), tagged, 400), /<warning>▰▰▰▰▰▰▱▱<\/warning>/, "warn from 70");
	assert.match(renderStatusBar(acme({ contextPercent: 95 }), tagged, 400), /<error>▰▰▰▰▰▰▰▰<\/error>/, "bad from 90");
	assert.match(renderStatusBar(acme({ sandbox: "off" }), tagged, 400), /<dim>sandbox<\/dim> <warning>off<\/warning>/, "off is a warning");
});

test("the status bar's facts: sandbox off, unknown sandbox, no branch, no effort, unknown context, a subscription's cost, the profile", () => {
	const at = (model: BarModel, width = 180) => stripAnsi(renderStatusBar(model, plainTheme, width));
	assert.match(at(acme({ sandbox: "off" })), /│ sandbox off +opus/);
	assert.match(at(acme({ sandbox: undefined })), /^ ⎇ feat\/add-invoice-export +opus/, "unread: no sandbox segment");
	assert.match(at(acme({ branch: null })), /^ sandbox on +opus/, "no branch: no ⎇");
	assert.match(at(acme({ effort: undefined })), / opus-5-5 │ ctx/);
	assert.match(at(acme({ effort: "xhigh" })), / opus-5-5 · extra high │ ctx/, "pi's thinking levels in the owner's words");
	assert.match(at(acme({ contextPercent: null })), /│ ctx unknown │/, "a window pi cannot say: in words, no meter (T303 f)");
	assert.match(at(acme({ subscription: true })), /│ \$1\.42 sub $/);
	assert.match(at(acme({ costTotal: 0.004 })), /│ \$0\.004 $/);
	assert.match(at(acme({ profile: "team" })), / opus-5-5 · high · team │ ctx/, "an active profile beside the model (T120)");
	for (const width of [180, 100]) assert.doesNotMatch(at(acme(), width), /⧗|job|agent/, "jobs and agents are the right pane's (S5)");
});

test("T303 f: right after a compaction, before pi can say how full the context is, the footer says so in words: no ?%, no empty meter", () => {
	const at = (model: BarModel, width = 180, ascii = false) => stripAnsi(renderStatusBar(model, plainTheme, width, { ascii, compactAt: null }));
	const compacted = acme({ contextPercent: null, contextCompacted: true });
	assert.match(at(compacted), /│ ctx — after compaction │ \$1\.42 $/);
	assert.match(at(compacted, 180, true), /\| ctx - after compaction \| \$1\.42 $/, "ASCII: its dash");
	for (const width of [180, 100, 60]) {
		const row = at(compacted, width);
		assert.doesNotMatch(row, /\?%|▱/, `${width}: ${row}`);
		assert.equal(visibleWidth(row), width);
	}
	// Tight: the words give way, the dash stays until ctx itself goes.
	const tight = [...Array(120).keys()].map((i) => at(compacted, 30 + i)).find((row) => /ctx —(?! after)/.test(row));
	assert.ok(tight, "a width where only `ctx —` is left");
	// Once pi says again, the figure is back.
	assert.match(at(acme({ contextPercent: 4, contextCompacted: false })), /ctx ▱▱▱▱▱▱▱▱ 4% │/);
});

test("the sandbox's real state (L1489): on, off, or not running and why; the why gives way before the sandbox does", () => {
	const at = (model: BarModel, width = 180) => stripAnsi(renderStatusBar(model, plainTheme, width));
	assert.match(at(acme({ sandbox: "on" })), /^ ⎇ feat\/add-invoice-export │ sandbox on +opus/);
	assert.match(at(acme({ sandbox: "off" })), /^ ⎇ feat\/add-invoice-export │ sandbox off +opus/);
	assert.match(at(acme({ sandbox: "not running", sandboxWhy: "bubblewrap is not on PATH" })), /^ ⎇ feat\/add-invoice-export │ sandbox not running · bubblewrap is not on PATH +opus/);
	assert.match(renderStatusBar(acme({ sandbox: "not running", sandboxWhy: "no project" }), tagged, 400), /<dim>sandbox<\/dim> <error>not running<\/error><dim> · no project<\/dim>/, "not running is an error, the why dim");
	assert.match(at(acme({ sandbox: "not running" })), /│ sandbox not running +opus/, "no why: the state alone");
	const down = acme({ sandbox: "not running", sandboxWhy: "bubblewrap is not on PATH" });
	assert.equal(at(down, 100), spread(" ⎇ feat/add-i… │ sandbox not running · bubblewrap is not on PATH", "opus-5-5 · high │ ctx 38% │ $1.42 ", 100), "100 columns: the branch shortens first, as ever");
	assert.equal(at(down, 80), spread(" ⎇ feat/ad… │ sandbox not running", "opus-5-5 · high │ ctx 38% │ $1.42 ", 80), "80 columns: then the why goes, before anything else");
});

test("the owner's mode wears its badge after sandbox; normal shows none (S31)", () => {
	assert.match(stripAnsi(renderStatusBar(acme({ mode: "yolo" }), plainTheme, 180)), /^ ⎇ feat\/add-invoice-export │ sandbox on │ YOLO +opus/);
	assert.match(renderStatusBar(acme({ mode: "yolo" }), tagged, 400), /<mdHr> │ <\/mdHr><b><warning>YOLO<\/warning><\/b>/);
	assert.match(renderStatusBar(acme({ mode: "super-yolo" }), tagged, 400), /<b><error>SUPER YOLO<\/error><\/b>/);
	assert.doesNotMatch(stripAnsi(renderStatusBar(acme({ mode: "normal" }), plainTheme, 180)), /YOLO|│ +│/);
});

test("a filling context says where the session compacts, ten points before it", (t) => {
	useMemorySettings(t, {});
	const at = (percent: number) => stripAnsi(renderStatusBar(acme({ contextPercent: percent, contextWindow: 200_000 }), plainTheme, 180));
	assert.doesNotMatch(at(45), /compacts/);
	assert.match(at(55), /ctx ▰▰▰▰▱▱▱▱ 55% · compacts at 60% │ \$1\.42 $/);
});

test("the compaction note follows the real point: on a 1M window the 200K token budget is 20%, not compact_at's 60% (T288)", (t) => {
	useMemorySettings(t, {});
	const at = (percent: number, options = {}) => stripAnsi(renderStatusBar(acme({ contextPercent: percent, contextWindow: 1_000_000 }), plainTheme, 180, options));
	assert.doesNotMatch(at(9), /compacts/, "more than ten points before");
	assert.match(at(15), /ctx ▰▱▱▱▱▱▱▱ 15% · compacts at 20% │/);
	assert.doesNotMatch(at(55), /compacts at 60%/);
	assert.match(at(55, { compactTokens: 0 }), /55% · compacts at 60% │/, "no budget: the share, as before");
	assert.match(at(90, { compactAt: null }), /90% · compacts at 98% │/, "left to pi: pi's point");
});

test("beside the context percent, the tokens left before the session compacts: Jhon's share, its token budget or pi's point, whichever is first (T288)", (t) => {
	useMemorySettings(t, {});
	const at = (overrides: Partial<BarModel>, options = {}) => stripAnsi(renderStatusBar(acme(overrides), plainTheme, 180, options));
	// 200K window, Jhon at 60%: 120K; 82K used.
	assert.match(at({ contextPercent: 41, contextWindow: 200_000, contextTokens: 82_000 }), /ctx ▰▰▰▱▱▱▱▱ 41% · 38k to compact │ \$1\.42 $/);
	// 1M window: the 200K token budget comes before 60%.
	assert.match(at({ contextPercent: 15, contextWindow: 1_000_000, contextTokens: 150_000 }), /ctx ▰▱▱▱▱▱▱▱ 15% · 50k to compact · compacts at 20% │/);
	assert.match(at({ contextPercent: 15, contextWindow: 1_000_000, contextTokens: 150_000 }, { compactTokens: 0 }), /15% · 450k to compact │/, "no budget: the share");
	// Jhon leaves it to pi: pi's point, the window less its reserve.
	assert.match(at({ contextPercent: 41, contextWindow: 200_000, contextTokens: 82_000 }, { compactAt: null }), /41% · 102k to compact │/);
	// Near the point the note stays beside it.
	assert.match(at({ contextPercent: 55, contextWindow: 200_000, contextTokens: 110_000 }), /55% · 10k to compact · compacts at 60% │/);
	// Unknown tokens (just compacted), an unknown window, or past the point: no number.
	for (const overrides of [{ contextPercent: null, contextWindow: 200_000 }, { contextPercent: 41, contextWindow: 200_000, contextTokens: undefined }, { contextPercent: 41, contextWindow: undefined, contextTokens: 82_000 }, { contextPercent: 62, contextWindow: 200_000, contextTokens: 124_000 }]) {
		assert.doesNotMatch(at(overrides as Partial<BarModel>), /to compact/, JSON.stringify(overrides));
	}
	// It gives way after the compaction note, before the subscription's windows.
	const full = acme({ contextPercent: 55, contextWindow: 200_000, contextTokens: 110_000, usage: [{ label: "week", percent: 40, meter: true, reset: false, resetAt: null }] });
	const widths = (re: RegExp) => [...Array(221).keys()].filter((width) => re.test(stripAnsi(renderStatusBar(full, plainTheme, width))));
	const last = (re: RegExp) => Math.min(...widths(re));
	assert.ok(last(/compacts at/) > last(/to compact/), "the note goes first");
	assert.ok(last(/to compact/) > last(/week/), "then it, before the window");
});

test("truncation: the branch shortens first; then the profile (B's order, T174-S5b), the meter, the note, model · effort, sandbox, the branch, ctx and the badge go, in that order; the cost goes last", (t) => {
	useMemorySettings(t, {});
	const data = acme({ mode: "yolo", profile: "team", contextPercent: 55, contextWindow: 200_000 });
	const all: Array<[string, RegExp]> = [
		["profile", /· team/], ["meter", /▰/], ["note", /compacts/], ["model", /opus-5-5/], ["sandbox", /sandbox/],
		["branch", /⎇/], ["ctx", /ctx/], ["badge", /YOLO/], ["cost", /\$1\.42/],
	];
	for (const narrow of [false, true]) {
		// The narrow form has no meter to drop.
		const facts = narrow ? all.filter(([name]) => name !== "meter") : all;
		const branch = facts.findIndex(([name]) => name === "branch");
		let gone = 0;
		let shortened = false;
		for (let width = 220; width >= 0; width--) {
			const row = stripAnsi(renderStatusBar(data, plainTheme, width, { narrow }));
			assert.equal(visibleWidth(row), width, `${width}: ${row}`);
			const shown = facts.map(([, fact]) => fact.test(row));
			while (gone < facts.length && !shown[gone]) gone++;
			for (let i = 0; i < facts.length; i++) assert.equal(shown[i], i >= gone, `narrow ${narrow} ${width}: ${facts[i]![0]} ${i < gone ? "came back" : "went out of order"}: ${JSON.stringify(row)}`);
			if (row.includes("feat/add-invoice-export")) assert.ok(!shortened, `${width}: the branch grew back`);
			else if (shown[branch]) shortened = true;
			if (gone > 0) assert.ok(shortened || narrow, `${width}: the profile went before the branch shortened: ${row}`);
			if (shown[branch]) assert.ok(/⎇ \S{7}/.test(row), `${width}: the branch keeps ${BRANCH_MIN_CELLS} cells while it shows: ${row}`);
			if (width >= 7) assert.match(row, /\$1\.42/, `${width}: the cost stays`);
		}
		assert.equal(gone, facts.length, "at the end even the cost went");
	}
	assert.equal(stripAnsi(renderStatusBar(data, plainTheme, 9)), "   $1.42 ", "the cost alone, at the right");
	assert.equal(stripAnsi(renderStatusBar(data, plainTheme, 6)), " $1.… ", "then the cost clipped");
});

test("tinted, both bars sit on the band; transparent, on the terminal's own background", (t) => {
	const BG = "\x1b[48;5;236m";
	const painted = { ...plainTheme, bg: (_role: string, text: string) => `${BG}${text}\x1b[49m` };
	surface(t, "tinted");
	assert.ok(renderTopRow(acme(), painted, 100).startsWith(BG));
	assert.ok(renderStatusBar(acme(), painted, 100).startsWith(BG));
	setChromeSurface("transparent");
	assert.ok(!renderTopRow(acme(), painted, 100).includes(BG));
	assert.ok(!renderStatusBar(acme(), painted, 100).includes(BG));
});

test("ASCII (shell.appearance.ascii): ⎇ reads @, │ reads |, the meter # and -, · reads -, … reads ~, no brand mark (L165); still exactly the width", (t) => {
	useMemorySettings(t, { "shell.appearance.ascii": true });
	assertRows((width, theme) => [renderTopRow(acme(), theme, width, { home: "/home/dev" })], (width) => [padded(" acme_app  ~/acme_app", width)], "ascii top row");
	assertRows((width, theme) => [renderStatusBar(acme({ mode: "yolo" }), theme, width)], {
		180: [spread(" @ feat/add-invoice-export | sandbox on | YOLO", "opus-5-5 - high | ctx ###----- 38% | $1.42 ", 180)],
		100: [spread(" @ feat/add-invoice-~ | sandbox on | YOLO", "opus-5-5 - high | ctx 38% | $1.42 ", 100)],
	}, "ascii status bar");
	for (let width = 0; width <= 180; width += 7) {
		const rows = [renderTopRow(acme({ cwd: "/srv/a-very-long-folder/acme_app" }), plainTheme, width), renderStatusBar(acme({ mode: "yolo", profile: "team", contextPercent: 55, contextWindow: 200_000 }), plainTheme, width)].map(stripAnsi);
		for (const row of rows) {
			assert.match(row, /^[\x20-\x7e]*$/, `${width}: ${row}`);
			assert.equal(visibleWidth(row), width);
		}
	}
	assert.equal(stripAnsi(renderStatusBar(acme(), plainTheme, 100, { ascii: false })).slice(0, 3), " ⎇ ", "the flag can be given");
});

test("the bar's numbers: tokens and cost kept short, and where the session compacts", () => {
	assert.deepEqual([999, 4_200, 272_000, 2_600_000, 13_000_000].map(formatTokens), ["999", "4.2k", "272k", "2.6M", "13M"]);
	assert.deepEqual([formatCost(1.42), formatCost(9.49, true), formatCost(0.004)], ["$1.42", "$9.49 sub", "$0.004"]);
	// Jhon compacts the main session at 60% (shell.behaviour.compactAt); pi's own point counts when it comes first.
	assert.deepEqual([compactionPercent(200_000), compactionPercent(200_000, null), compactionPercent(20_000, 60), compactionPercent(undefined)], [60, 92, 18, undefined]);
	// In tokens, with the budget (shell.behaviour.compact_tokens) too.
	assert.deepEqual([compactionTokens(200_000, 60, 200_000), compactionTokens(1_000_000, 60, 200_000), compactionTokens(1_000_000, 60, 0), compactionTokens(200_000, null, 200_000), compactionTokens(16_000, 60, 0), compactionTokens(undefined, 60, 0)], [120_000, 200_000, 600_000, 183_616, undefined, undefined]);
	const at = (value?: string) => compactAt(memorySettings({}, undefined, envOverrides(value === undefined ? {} : { JHON_SHELL_COMPACT_AT: value })));
	assert.deepEqual([at(), at("70"), at("off"), at("x")], [60, 70, undefined, 60]);
});
