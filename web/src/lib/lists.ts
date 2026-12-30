import type { Todo } from "./api";

export type InboxSort = "source" | "project" | "deadline";

export function matches(todo: Todo, query: string): boolean {
	const text = query.trim().toLowerCase();
	if (!text) return true;
	const contains = (field: string) => field.toLowerCase().includes(text);
	return [todo.title, todo.notes, todo.project, todo.source, todo.added_by].some(contains)
		|| todo.subitems.some((step) => contains(step.title));
}

// The inbox arrives newest first. Keep that order within each group and
// for sources, where the newest message puts its source at the top.
export function inboxGroups(inbox: Todo[], sort: InboxSort, query: string) {
	const groups = new Map<string, Todo[]>();
	for (const todo of inbox) {
		if (!matches(todo, query)) continue;
		const key = todo[sort];
		const group = groups.get(key);
		if (group) group.push(todo);
		else groups.set(key, [todo]);
	}
	const entries = [...groups];
	if (sort !== "source") {
		const names = new Intl.Collator(undefined, { sensitivity: "base", numeric: true });
		entries.sort(([a], [b]) => {
			if (!a || !b) return Number(!a) - Number(!b);
			return sort === "deadline" ? a.localeCompare(b) : names.compare(a, b);
		});
	}
	return entries;
}
