// Puts a todo or a step on the clipboard, for an agent.

import type { Subitem, Todo } from "./api";
import { asLink, asText } from "./copy";
import { say } from "./store.svelte";

/** False while the server has yet to give what was just typed its ID. */
export const canLink = (todo: Todo, step?: Subitem) => todo.id > 0 && (step?.id ?? 1) > 0;

export async function copy(as: "link" | "text", todo: Todo, step?: Subitem) {
	try {
		await navigator.clipboard.writeText(as === "link" ? asLink(todo, `${location.origin}/mcp`, step) : asText(todo, step));
		say(as === "link" ? "Copied with the MCP link." : "Copied as text.");
	} catch {
		say("Could not copy.");
	}
}
