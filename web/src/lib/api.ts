// The server's JSON API (internal/server/api.go). Every date is a calendar
// day, "YYYY-MM-DD", or "" for none.

export interface Subitem {
	id: number;
	title: string;
	done: boolean;
}

export interface Todo {
	id: number;
	/** The day it is on; "" while it is in the inbox. */
	day: string;
	title: string;
	notes: string;
	urgent: boolean;
	/** Stays on today's list, day after day, until it is done. */
	keep: boolean;
	/** The user has invited agents to work on this open task. */
	agent_goahead: boolean;
	done: boolean;
	done_at: string | null;
	deadline: string;
	project: string;
	/** Channel it came from (email, slack, telegram, asana, ...); "" if typed in. */
	source: string;
	source_url: string;
	/** Name of the agent that added it; "" if the user did. */
	added_by: string;
	created_at: string;
	subitems: Subitem[];
}

/** Where the todos are: in a space on the user's own Bluesky server (the
 *  default), or in todoer's database. */
export type Storage = "atproto" | "server";

export interface State {
	user: { did: string; handle: string; tz: string };
	storage: Storage;
	today: string;
	/** Today's list, in the user's order. */
	todos: Todo[];
	counts: {
		inbox: number;
		/** Todos still open on the last day that had any. */
		leftover: number;
	};
	/** Project names in use, most recent first. */
	projects: Project[];
}

export interface Project {
	name: string;
	/** 0 to 7. A project keeps its color, and the first eight all differ. */
	color: number;
}

export interface Day {
	day: string;
	todos: Todo[];
}

export interface Token {
	id: number;
	name: string;
	created_at: string;
	last_used_at: string | null;
	/** Only in the answer to createToken. It cannot be shown again. */
	secret?: string;
}

/** An app connected through OAuth, such as Claude or ChatGPT. */
export interface App {
	id: number;
	/** Address of the document about the app. Its host says whose it is. */
	client_id: string;
	name: string;
	created_at: string;
	last_used_at: string | null;
}

/** An app that asks to be connected. */
export interface Ask {
	/** What it calls itself. Anyone can take any name. */
	name: string;
	/** Whose it is, which is certain. */
	host: string;
	goes_to: string;
	/** It runs on the user's own computer. */
	local: boolean;
}

export type List = "today" | "inbox";

export interface NewTodo {
	title: string;
	list: List;
	notes?: string;
	urgent?: boolean;
	keep?: boolean;
	deadline?: string;
	project?: string;
	subitems?: string[];
	/** A name for it that adds it only once: again changes nothing, and returns
	 *  the todo that is there, with ID 0 if it was deleted. */
	source_ref?: string;
}

/** Only the fields sent change. "" clears a deadline, project or notes. */
export interface Patch {
	title?: string;
	list?: List;
	notes?: string;
	urgent?: boolean;
	keep?: boolean;
	/** Only the signed-in user can change this. Completing the task clears it. */
	agent_goahead?: boolean;
	done?: boolean;
	deadline?: string;
	project?: string;
}

export class ApiError extends Error {
	constructor(
		public status: number,
		message: string,
		/** "sign_in_again" on a 401: the user's Bluesky server ended todoer's
		 *  access to their space. Signing in restores it. */
		public reason = "",
	) {
		super(message);
	}
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
	const res = await fetch("/api" + path, {
		method,
		headers: {
			// Days begin and end where the user is.
			"X-Timezone": Intl.DateTimeFormat().resolvedOptions().timeZone,
			...(body === undefined ? {} : { "Content-Type": "application/json" }),
		},
		body: body === undefined ? undefined : JSON.stringify(body),
	});
	if (!res.ok) {
		const { error, reason } = await res.json().catch(() => ({ error: res.statusText }));
		throw new ApiError(res.status, error, reason);
	}
	return res.status === 204 ? (undefined as T) : res.json();
}

/** Signing in and out are plain form posts, because the server redirects:
 *  POST /auth/login (field "handle", when needsHandle says so) and
 *  POST /auth/logout. A failed sign-in lands on /login?error=
 *  busy | handle | not_allowed | expired | failed | denied (they said no) |
 *  no_space (their server gave no access to their space, where their todos
 *  are) | sign_in_again (see ApiError).
 *
 *  Moving the todos is one too: POST /auth/storage with field "to", a Storage.
 *  To "atproto" it goes by way of Bluesky, which asks the user to allow it. It
 *  ends on /settings?moved=atproto | server, or on /settings?error=busy |
 *  denied | no_space | move_failed | failed. After an error nothing has moved. */
export const api = {
	needsHandle: () => call<{ needs_handle: boolean }>("GET", "/login").then((r) => r.needs_handle),
	state: () => call<State>("GET", "/state"),
	/** Newest first. */
	inbox: () => call<{ todos: Todo[] }>("GET", "/inbox").then((r) => r.todos),
	/** Finished days, newest first. Pass the oldest day shown to get older ones. */
	past: (before = "", days = 14, query = "") =>
		call<{ days: Day[] }>("GET", `/past?days=${days}&before=${before}&q=${encodeURIComponent(query)}`).then((r) => r.days),

	add: (todo: NewTodo) => call<{ todo: Todo }>("POST", "/todos", todo).then((r) => r.todo),
	/** list: "today" also brings a todo back from a past day. Finishing an
	 *  inbox todo files it under today. */
	update: (id: number, patch: Patch) => call<Todo>("PATCH", `/todos/${id}`, patch),
	/** Can be undone with restore. */
	remove: (id: number) => call<void>("DELETE", `/todos/${id}`),
	restore: (id: number) => call<Todo>("POST", `/todos/${id}/restore`),
	/** Order of today's list, most important first. */
	reorder: (ids: number[]) => call<void>("PUT", "/today/order", { ids }),

	addSubitem: (todo: number, title: string) => call<Todo>("POST", `/todos/${todo}/subitems`, { title }),
	updateSubitem: (id: number, patch: { title?: string; done?: boolean }) =>
		call<Todo>("PATCH", `/subitems/${id}`, patch),
	removeSubitem: (id: number) => call<Todo>("DELETE", `/subitems/${id}`),

	tokens: () => call<{ tokens: Token[]; apps: App[]; mcp_url: string }>("GET", "/tokens"),
	createToken: (name: string) => call<Token>("POST", "/tokens", { name }),
	removeToken: (id: number) => call<void>("DELETE", `/tokens/${id}`),

	removeApp: (id: number) => call<void>("DELETE", `/apps/${id}`),
	/** GET /oauth/authorize leads to /connect?id=, or to /connect?error=
	 *  unknown_app | busy. */
	ask: (id: string) => call<Ask>("GET", `/connect/${encodeURIComponent(id)}`),
	/** Returns where to go with the answer. */
	answer: (id: string, allow: boolean) =>
		call<{ redirect: string }>("POST", `/connect/${encodeURIComponent(id)}`, { allow }).then((r) => r.redirect),

	/** The server's push key, and where this session's notifications go. */
	push: () => call<{ key: string; endpoint: string }>("GET", "/push"),
	setPush: (sub: PushSubscription) => call<void>("PUT", "/push", sub),
	removePush: () => call<void>("DELETE", "/push"),
};

/** A file with every todo, past days included, for the user to keep. A plain
 *  GET with the session cookie; on failure it answers with JSON like the rest. */
export const exportUrl = (format: "json" | "csv") => `/api/export?format=${format}`;

/** Calls back whenever anything changed, here or through an agent. It also
 *  fires for this page's own writes, and with `late` once it has begun to
 *  listen. Returns a function that stops it. */
export function onChange(fn: () => void, late = false): () => void {
	let events: EventSource;
	let retry: ReturnType<typeof setTimeout>;
	const open = (again: boolean) => {
		events = new EventSource("/api/events");
		events.addEventListener("changed", fn);
		// Whatever happened while it was away went unheard.
		events.addEventListener("open", () => again && fn());
		events.addEventListener("error", () => {
			again = true;
			// The browser reconnects a dropped stream but gives up on an error
			// status, which is what a proxy answers during a deploy.
			if (events.readyState === EventSource.CLOSED) {
				retry = setTimeout(() => open(true), 10_000);
			}
		});
	};
	open(late);
	return () => {
		clearTimeout(retry);
		events.close();
	};
}
