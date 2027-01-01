// A todo or one of its steps, as text to paste to an agent.

import type { Subitem, Todo } from "./api";

/** For an agent that is connected to todoer: what to read, and where. The
 *  title is there for the user, and for when the todo has since got a new ID
 *  by being moved to other storage. */
export function asLink(todo: Todo, mcpUrl: string, step?: Subitem): string {
	const what = step
		? `Work on this step of a task in my todoer: “${step.title}” (subitem ${step.id}), part of “${todo.title}” (task ${todo.id}).`
		: `Work on this task in my todoer: “${todo.title}” (task ${todo.id}).`;
	const done = step
		? `When the step is done, tick it off with edit_subitem (subitem_id ${step.id}). Leave the rest of the task as it is.`
		: `When it is done, mark it done with update_task (id ${todo.id}).`;
	return `${what}\n\nRead it first with get_task (id ${todo.id}) on the todoer MCP server: ${mcpUrl}\n${done}`;
}

/** Everything an agent needs that cannot look it up. */
export function asText(todo: Todo, step?: Subitem): string {
	const facts = [
		todo.deadline && `Due: ${todo.deadline}`,
		todo.project && `Project: ${todo.project}`,
		todo.source_url && `Original: ${todo.source_url}`,
	];
	const steps = step ? [] : todo.subitems.map((s) => `- [${s.done ? "x" : " "}] ${s.title}`);
	return [step?.title, step ? `Part of: ${todo.title}` : todo.title, todo.notes, steps.join("\n"), facts.filter(Boolean).join("\n")]
		.filter(Boolean)
		.join("\n\n");
}
