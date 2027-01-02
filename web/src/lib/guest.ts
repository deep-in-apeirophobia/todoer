// The list of someone who has not signed in. It is kept in this browser only,
// and changed through the same calls as the server's (api.ts). At sign-in it
// moves into the account (movein.ts).

import type { NewTodo, Patch, State, Subitem, Todo } from "./api";
import { localDay } from "./dates.ts";

/** Not the key of the signed-in copy (saved.ts), which signing out wipes. */
export const KEY = "todoer.guest";

export interface Kept extends Todo {
	/** Names the todo to the server, which adds each name once. */
	ref: string;
	/** A move into an account has begun, so the server may have it already. */
	tried?: boolean;
}

interface Book {
	todos: Kept[];
	/** Every project so far, oldest first. The place gives the color. */
	projects: string[];
}

const COLORS = 8;
const MOST_STEPS = 100;

/** Finished on an earlier day. */
const old = (t: Kept) => !!t.done_at && localDay(new Date(t.done_at)) < localDay();

/** Old todos drop off, unless they are on their way into an account. */
function read(): Book {
	try {
		const book = JSON.parse(localStorage.getItem(KEY) ?? "null");
		if (Array.isArray(book?.todos)) {
			return { todos: book.todos.filter((t: Kept) => t.tried || !old(t)), projects: book.projects ?? [] };
		}
	} catch {
		// Not allowed or not readable, so there is nothing.
	}
	return { todos: [], projects: [] };
}

/** Throws if the browser is full or does not allow it. */
function write(book: Book) {
	localStorage.setItem(KEY, JSON.stringify(book));
}

// The server's limits (internal/store/todos.go). A todo that breaks them could
// never move into an account.
function text(value: string, limit: number, required = false): string {
	const s = value.replace(/^[\s\u0085]+|[\s\u0085]+$/g, "");
	if ((required && !s) || s.includes("\0") || [...s].length > limit) throw new Error("not valid text");
	return s;
}
const title = (s: string) => text(s, 500, true);

function clean<T extends Patch>(patch: T): T {
	const p = { ...patch };
	if (p.title !== undefined) p.title = title(p.title);
	if (p.notes !== undefined) p.notes = text(p.notes, 10000);
	if (p.project !== undefined) p.project = text(p.project, 80);
	if (p.deadline && !/^\d{4}-\d\d-\d\d$/.test(p.deadline)) throw new Error("not a date");
	return p;
}

/** Later than every ID there has been, also those of deleted todos. */
const newId = (book: Book) =>
	Math.max(Date.now(), ...book.todos.flatMap((t) => [t.id, ...t.subitems.map((s) => s.id)]).map((id) => id + 1));

/** Changes one todo. If the server may have it as it was, only ticks are
 *  brought along on the next try (movein.ts). After any other change it counts
 *  as another todo, so that the change is not lost. */
function change(find: (t: Kept) => boolean, fn: (t: Kept, book: Book) => void, ticked = false): Todo {
	const book = read();
	const todo = book.todos.find(find);
	if (!todo) throw new Error("no such todo");
	fn(todo, book);
	if (todo.tried && !ticked) {
		todo.ref = crypto.randomUUID();
		delete todo.tried;
	}
	write(book);
	return todo;
}

function changeStep(id: number, fn: (t: Kept, step: Subitem) => void, ticked = false): Todo {
	const has = (t: Kept) => t.subitems.some((s) => s.id === id);
	return change(has, (t) => fn(t, t.subitems.find((s) => s.id === id)!), ticked);
}

const onlyTicks = (patch: { done?: boolean }) => patch.done === true && Object.keys(patch).length === 1;

// Deleted in this tab, for undo.
const deleted = new Map<number, { todo: Kept; index: number }>();

/** What the store calls in place of the server. */
export const guest = {
	async add(todo: NewTodo): Promise<Todo> {
		const book = read();
		const made: Kept = {
			id: newId(book),
			ref: crypto.randomUUID(),
			day: localDay(),
			title: title(todo.title),
			notes: "",
			urgent: false,
			keep: false,
			agent_goahead: false,
			done: false,
			done_at: null,
			deadline: "",
			project: "",
			source: "",
			source_url: "",
			added_by: "",
			created_at: new Date().toISOString(),
			subitems: [],
		};
		book.todos.push(made);
		write(book);
		return made;
	},
	async update(id: number, patch: Patch): Promise<Todo> {
		const p = clean(patch);
		const fn = (t: Kept, book: Book) => {
			Object.assign(t, p);
			if (p.done !== undefined) t.done_at = p.done ? new Date().toISOString() : null;
			if (p.project && !book.projects.includes(p.project)) book.projects.push(p.project);
		};
		return change((t) => t.id === id, fn, onlyTicks(p));
	},
	async remove(id: number): Promise<void> {
		const book = read();
		const index = book.todos.findIndex((t) => t.id === id);
		if (index < 0) return;
		deleted.set(id, { todo: book.todos[index], index });
		book.todos.splice(index, 1);
		write(book);
	},
	async restore(id: number): Promise<Todo> {
		const was = deleted.get(id);
		if (!was) throw new Error("no such todo");
		const book = read();
		book.todos.splice(was.index, 0, was.todo);
		write(book);
		deleted.delete(id);
		return was.todo;
	},
	async reorder(ids: number[]): Promise<void> {
		const book = read();
		const rank = (t: Kept) => (ids.includes(t.id) ? ids.indexOf(t.id) : ids.length);
		book.todos.sort((a, b) => rank(a) - rank(b));
		write(book);
	},
	async addSubitem(todo: number, name: string): Promise<Todo> {
		const step = title(name);
		return change(
			(t) => t.id === todo,
			(t, book) => {
				if (t.subitems.length >= MOST_STEPS) throw new Error("too many steps");
				t.subitems.push({ id: newId(book), title: step, done: false });
			},
		);
	},
	async updateSubitem(id: number, patch: { title?: string; done?: boolean }): Promise<Todo> {
		const p = clean(patch);
		return changeStep(id, (_, step) => Object.assign(step, p), onlyTicks(p));
	},
	async removeSubitem(id: number): Promise<Todo> {
		return changeStep(id, (t, step) => t.subitems.splice(t.subitems.indexOf(step), 1));
	},
};

/** The page's state for a guest. What is open stays on today's list from day
 *  to day; what was finished on an earlier day is gone. */
export function guestState(): State {
	const today = localDay();
	const book = read();
	const todos = book.todos.filter((t) => !old(t));
	const projects = book.projects
		.map((name, i) => ({ name, color: i % COLORS }))
		.filter((p) => todos.some((t) => t.project === p.name))
		.reverse();
	return {
		user: { did: "", handle: "", tz: "" },
		storage: "server",
		today,
		todos: todos.map((t) => ({ ...t, day: today })),
		counts: { inbox: 0, leftover: 0 },
		projects,
	};
}

/** True once a guest has written something here, even if it is gone again. */
export function wasGuest(): boolean {
	try {
		return localStorage.getItem(KEY) !== null;
	} catch {
		return false;
	}
}

// --- Moving into an account ---

/** What is still to move, in the guest's order. */
export const waiting = (): Kept[] => read().todos;

/** Notes that the server may get this todo from now on, and the rest after it:
 *  if the move breaks off, none of them drops off at midnight. */
export function trying(todo: Kept): Kept {
	const book = read();
	const mine = book.todos.find((t) => t.id === todo.id);
	if (!mine || mine.tried) return mine ?? todo;
	try {
		write({ ...book, todos: book.todos.map((t) => ({ ...t, tried: true })) });
	} catch {
		// A full browser must still be able to empty itself.
		return mine;
	}
	return { ...mine, tried: true };
}

/** Forgets a todo that is in the account. False if it was changed here since
 *  it was sent, in another tab: then it stays, to be sent again. */
export function moved(todo: Kept): boolean {
	const book = read();
	const i = book.todos.findIndex((t) => t.id === todo.id);
	if (i < 0) return true;
	if (JSON.stringify(book.todos[i]) !== JSON.stringify(todo)) return false;
	book.todos.splice(i, 1);
	if (book.todos.length) write(book);
	else localStorage.removeItem(KEY);
	return true;
}
