import type { TodoParams, TodoResult, TodoState, TodoTask } from "./todo.ts";

const UNCHANGED = "No todo tasks changed.";

function sameTask(task: TodoTask, other: TodoTask): boolean {
	return task.id === other.id && task.title === other.title && task.status === other.status && task.note === other.note;
}

/** A model-facing receipt, not a second snapshot. Validation and persistence stay with applyTodo. */
export function todoResultText(before: TodoState, params: TodoParams, result: TodoResult): string {
	if (result.error) return result.text;
	const { tasks } = result.state;
	switch (params.action) {
		case "update": {
			const previous = before.tasks.find(({ id }) => id === params.id);
			const task = tasks.find(({ id }) => id === params.id);
			if (!previous || !task) return result.text;
			const changes: string[] = [];
			if (previous.title !== task.title) changes.push(`title → ${JSON.stringify(task.title)}`);
			if (previous.status !== task.status) changes.push(`status → ${task.status}`);
			if (previous.note !== task.note) changes.push(task.note ? `note → ${JSON.stringify(task.note)}` : "note removed");
			return changes.length ? `Updated #${task.id}: ${changes.join("; ")}` : UNCHANGED;
		}
		case "add": {
			const note = tasks.at(-1)?.note;
			return note ? `${result.text} — ${note}` : result.text;
		}
		case "clear":
			return before.tasks.length ? result.text : UNCHANGED;
		case "write":
			return tasks.length === before.tasks.length && tasks.every((task, i) => sameTask(task, before.tasks[i]!)) ? UNCHANGED : result.text;
		default:
			return result.text;
	}
}
