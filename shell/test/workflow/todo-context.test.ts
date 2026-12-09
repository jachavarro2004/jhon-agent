import "../support/isolated-env.ts";
import assert from "node:assert/strict";
import { mkdirSync } from "node:fs";
import { join } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { convertToLlm, createAgentSessionFromServices, createAgentSessionRuntime, createAgentSessionServices, ModelRuntime, SessionManager, SettingsManager } from "@earendil-works/pi-coding-agent";
import { ISOLATED_ROOT } from "../support/isolated-env.ts";

// Run the pinned Pi lifecycle; supply its summary in the before-compact event
// so it does not call a provider. The real session applies the cutoff and
// dispatches session_compact, including normal delivery to model context.
for (const kind of ["main", "child"] as const) test(`Pi persists one current todo snapshot after compaction in a ${kind} session`, async (t) => {
	const env = { JHON_PI_CHILD: kind === "child" ? "1" : "0", JHON_PI_TOOLS: "read,todo" };
	for (const [key, value] of Object.entries(env)) {
		const saved = process.env[key];
		process.env[key] = value;
		t.after(() => { if (saved === undefined) delete process.env[key]; else process.env[key] = saved; });
	}
	const cwd = join(ISOLATED_ROOT, `synthetic-${kind}-project`);
	const agentDir = join(ISOLATED_ROOT, `synthetic-${kind}-agent`);
	for (const dir of [cwd, agentDir]) mkdirSync(dir);
	const manager = SessionManager.inMemory(cwd);
	const user = (text: string) => manager.appendMessage({ role: "user", content: [{ type: "text", text }], timestamp: 1 });
	const assistant = (text: string) => manager.appendMessage({
		role: "assistant", content: [{ type: "text", text }], api: "openai-completions", provider: "openai", model: "synthetic",
		usage: { input: 101, output: 10, cacheRead: 0, cacheWrite: 0, totalTokens: 111, cost: { input: 0, output: 0, cacheRead: 0, cacheWrite: 0, total: 0 } },
		stopReason: "stop", timestamp: 1,
	});
	user("first synthetic prompt");
	assistant("early synthetic answer");
	manager.appendMessage({
		role: "toolResult", toolName: "todo", toolCallId: "synthetic-call", isError: false, timestamp: 1,
		content: [{ type: "text", text: "old todo reply" }],
		details: { jhonTodo: { tasks: [{ id: 7, title: "Current task", status: "pending" }], nextId: 8, updatedTurn: 1 } },
	});
	user("retained synthetic prompt");
	assistant("last synthetic response");

	const modelRuntime = await ModelRuntime.create({ authPath: join(agentDir, "synthetic-auth.json"), modelsPath: null, modelsStorePath: join(agentDir, "models.json"), allowModelNetwork: false });
	const runtime = await createAgentSessionRuntime(async ({ cwd, sessionManager, sessionStartEvent }) => {
		const services = await createAgentSessionServices({ cwd, agentDir, modelRuntime,
			settingsManager: SettingsManager.inMemory({ compaction: { keepRecentTokens: 1 } }),
			resourceLoaderOptions: { noExtensions: true, noSkills: true, noPromptTemplates: true, noThemes: true, noContextFiles: true,
				additionalExtensionPaths: [fileURLToPath(new URL("../../extensions/todo.ts", import.meta.url))] },
		});
		const { extensions, errors } = services.resourceLoader.getExtensions();
		assert.deepEqual(errors, []);
		extensions[0]!.handlers.set("session_before_compact", [(event) => {
			assert.equal(event.type, "session_before_compact");
			return { compaction: { summary: "synthetic summary", tokensBefore: 111, firstKeptEntryId: event.preparation.firstKeptEntryId } };
		}]);
		const created = await createAgentSessionFromServices({ services, sessionManager, sessionStartEvent, tools: ["todo"] });
		return { ...created, services, diagnostics: services.diagnostics };
	}, { cwd, agentDir, sessionManager: manager });
	try {
		await runtime.session.bindExtensions({ mode: "print" });
		assert.ok(runtime.session.agent.state.tools.some(tool => tool.name === "todo"));
		assert.ok(!runtime.session.messages.some(message => message.role === "custom" && message.customType === "jhon-todo-list"));
		assert.equal((await runtime.session.compact()).summary, "synthetic summary");
		assert.ok(manager.getBranch().some(entry => entry.type === "message" && entry.message.role === "toolResult"));
		assert.ok(!runtime.session.messages.some(message => message.role === "toolResult"));
		const snapshots = runtime.session.messages.filter(message => message.role === "custom" && message.customType === "jhon-todo-list");
		assert.equal(snapshots.length, 1);
		const visible = JSON.stringify(convertToLlm(runtime.session.messages));
		assert.match(visible, /## Todo list after compaction\\n\[pending\] #7 Current task/);
		assert.doesNotMatch(visible, /jhonTodo|old todo reply/);
	} finally {
		await runtime.dispose();
	}
});
