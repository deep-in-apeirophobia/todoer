// What the pages show, and every way to change it. A change is made here
// first and sent after; if the server refuses, it is taken back and said.

import { ApiError, api, onChange, type Day, type Patch, type State, type Subitem, type Todo } from "./api";
import { localDay } from "./dates";
import { guest, guestState, KEY as GUEST, waiting, wasGuest } from "./guest";
import { matches } from "./lists";
import { moveIn } from "./movein";
import { go, router } from "./router.svelte";
import { forget, KEY as SAVED, save, saved } from "./saved";

export interface Toast {
	id: number;
	text: string;
	undo?: () => void;
}

function historyPage(query = "") {
	return { query, days: null as Day[] | null, waiting: !!query, end: false };
}

export const app = $state({
	/** Nobody is signed in: the list is in this browser only (guest.ts). */
	guest: false,
	state: null as State | null,
	inbox: null as Todo[] | null,
	history: historyPage(),
	search: null as ReturnType<typeof historyPage> | null,
	/** The last read failed. It is tried again. */
	down: false,
	/** Why, in words for the user: there is no connection, or the server said
	 *  it (a 502: the user's Bluesky server, where the todos are, did not
	 *  answer). */
	trouble: "",
	/** When the lists were read, if they are the copy this browser kept. */
	savedAt: 0,
	toast: null as Toast | null,
	/** Key of the todo that is open, if one is. */
	open: null as number | null,
});

// A project's highlighter, by its name. The server knows the hundred most
// recent projects; an older one has none.
const colors = $derived(new Map(app.state?.projects.map((p) => [p.name, p.color])));
export const colorOf = (project: string): number | undefined => colors.get(project);

const PAGE = 14;
const MOST = 60; // the server's limit for one request

// --- Keys ---
// A todo typed here is shown before the server has given it an ID. It keeps
// the key it was first shown with, so that its row is never built twice. Todos
// and steps are numbered apart, so a step can have the number of a todo.

type Keys = Map<number, number>;
const todoKeys: Keys = new Map();
const stepKeys: Keys = new Map();
const born = new Map<number, Promise<number>>();
let temp = -1;

export const keyOf = (id: number) => todoKeys.get(id) ?? id;
export const stepKeyOf = (id: number) => stepKeys.get(id) ?? id;

class Gone extends Error {}

/** The server's ID, waiting for it if the thing is still on its way there. */
const real = (id: number): Promise<number> => (id > 0 ? Promise.resolve(id) : (born.get(id) ?? Promise.reject(new Gone())));

function bear<T extends { id: number }>(keys: Keys, id: number, made: Promise<T | undefined>) {
	const p = made.then((t) => {
		if (!t) throw new Gone();
		keys.set(t.id, id);
		return t.id;
	});
	p.catch(() => {});
	born.set(id, p);
}

/** Where changes to today's list go. */
const lists = () => (app.guest ? guest : api);

// --- Reading ---
// A change anywhere marks what is shown as stale. It is read again once
// nothing is being sent, dragged or held, so the page never jumps back to an
// older answer.

let pending = 0;
let holds = 0;
let stale = false;
let writes = 0;
let run = 0;
let timer: ReturnType<typeof setTimeout> | undefined;

/** Keeps the lists as they are until the returned function is called. */
export function hold(): () => void {
	holds++;
	let held = true;
	return () => {
		if (!held) return;
		held = false;
		holds--;
		settle();
	};
}

/** Something may have changed: read again when it is safe to. */
export function touch() {
	stale = true;
	settle();
}

function settle(wait = 60) {
	if (!stale || pending || holds) return;
	clearTimeout(timer);
	timer = setTimeout(refresh, wait);
}

async function refresh() {
	if (pending || holds || router.path === "/login") return;
	stale = false;
	if (app.guest) {
		app.state = guestState();
		return;
	}
	const mine = ++run;
	const before = writes;
	try {
		// The other lists are read when their page is open, and again when it
		// is opened: until then the last copy is shown.
		const wantInbox = router.path === "/inbox";
		const wantPast = router.path === "/past";
		const page = pastPage();
		const days = page.waiting ? PAGE : Math.min(MOST, Math.max(PAGE, page.days?.length ?? 0));
		const [state, inbox, past] = await Promise.all([
			api.state(),
			wantInbox ? api.inbox() : null,
			wantPast ? api.past("", days, page.query) : null,
		]);
		if (mine !== run) return;
		if (before !== writes || pending || holds) return touch();
		// The todos were moved elsewhere, here or in another tab, and have new
		// IDs: nothing read before can be acted on.
		if (app.state && app.state.storage !== state.storage) {
			app.open = null;
			app.inbox = null;
			app.history = historyPage();
			app.search = page.query ? historyPage(page.query) : null;
			if (wantPast) touch();
		}
		app.down = false;
		app.trouble = "";
		app.savedAt = 0;
		app.state = state;
		if (inbox) app.inbox = inbox;
		if (past && page === pastPage()) {
			const oldest = past.at(-1)?.day ?? "";
			const older = !page.waiting && past.length === days ? (page.days ?? []).filter((d) => d.day < oldest) : [];
			page.waiting = false;
			if (past.length < days) page.end = true;
			page.days = [...past, ...older];
			if (page.query) shareMatches(page.days);
		}
		save({ state, inbox: app.inbox, past: app.history.days });
		// What changed since the answer went unheard, so it is read again.
		if (!listening) listen(true);
		bringGuestTodos();
	} catch (err) {
		if (mine !== run || signedOut(err)) return;
		// A guest's list needs no server. If our server had words for what is
		// wrong, it knows the user.
		const known = err instanceof ApiError && told(err);
		if (!app.state && !known && !saved() && wasGuest() && router.path === "/") {
			beGuest();
			whoLater();
			return;
		}
		app.down = true;
		if (!app.state) showSaved();
		app.trouble = told(err);
		stale = true;
		// A Bluesky server that is not answering is asked less often.
		settle(app.trouble ? 30_000 : 4000);
	}
}

/** Puts the kept copy on the page. */
function showSaved() {
	const copy = saved();
	if (!copy) return;
	app.state = copy.state;
	app.inbox = copy.inbox;
	app.history.days = copy.past;
	app.savedAt = copy.at;
}

/** What went wrong, if there are words for it that the user can read. */
export function told(err: unknown): string {
	if (app.guest) return ""; // it was not the connection
	if (!navigator.onLine && !(err instanceof ApiError)) return "You are offline.";
	if (!(err instanceof ApiError) || err.status !== 502 || !err.message) return "";
	return /[.!?]$/.test(err.message) ? err.message : err.message + ".";
}

/** Reads again now, when the user asks for it. */
export function retry(): Promise<void> {
	stale = true;
	clearTimeout(timer);
	return refresh();
}

// A search has its own cursor. Clearing it restores the days already read,
// and a partial set of matches never replaces the offline copy.
export const pastPage = () => app.search ?? app.history;

export function searchPast(query: string) {
	if (query === pastPage().query) return;
	run++;
	app.search = query ? historyPage(query) : null;
	// Show matches in the days we have while the server searches all days.
	if (app.search && app.history.days) {
		app.search.days = app.history.days
			.map(({ day, todos }) => ({ day, todos: todos.filter((t) => matches(t, query)) }))
			.filter((d) => d.todos.length);
	}
	stale = true;
	settle(query ? 200 : 0);
}

// Both views use the same task objects so that edits made in search also
// appear when the search is cleared, including on days beyond the first page.
function shareMatches(days: Day[]) {
	if (!app.history.days) return;
	const byId = new Map(days.flatMap((d) => d.todos.map((t) => [t.id, t] as const)));
	for (const day of app.history.days) {
		day.todos = day.todos.map((t) => byId.get(t.id) ?? t);
	}
}

/** Loads the next page of older days. */
export async function older() {
	const page = pastPage();
	const before = page.days?.at(-1)?.day;
	if (!before || page.end) return;
	try {
		const days = await api.past(before, PAGE, page.query);
		if (page !== pastPage()) return;
		if (days.length < PAGE) page.end = true;
		const have = new Set(page.days?.map((d) => d.day));
		page.days = [...(page.days ?? []), ...days.filter((d) => !have.has(d.day))];
		if (page.query) shareMatches(page.days);
	} catch (err) {
		if (!signedOut(err) && page === pastPage()) say(told(err) || "Could not load older days.");
	}
}

/** True if the error means nobody is signed in. Where somebody was, or the
 *  page needs an account, the sign-in page follows. Anyone else is a guest. */
export function signedOut(err: unknown): boolean {
	if (!(err instanceof ApiError) || err.status !== 401) return false;
	const was = (app.state && !app.guest) || saved();
	if (!was && err.reason !== "sign_in_again" && router.path === "/") {
		beGuest();
		return true;
	}
	stop();
	forget();
	app.guest = false;
	app.state = app.inbox = app.search = null;
	app.history = historyPage();
	app.open = null;
	// The session may be fine while the user's Bluesky server has ended
	// todoer's access to the space: the sign-in page says which.
	go(err.reason === "sign_in_again" ? "/login?error=sign_in_again" : "/login", true);
	return true;
}

// --- Guests ---

function beGuest() {
	app.guest = true;
	app.down = false;
	app.trouble = "";
	app.state = guestState();
}

let whoTimer: ReturnType<typeof setTimeout> | undefined;
function whoLater(wait = 30_000) {
	clearTimeout(whoTimer);
	whoTimer = setTimeout(who, wait);
}

/** What is being typed in an open todo is saved by leaving it. */
function leaveField() {
	if (app.open !== null) (document.activeElement as HTMLElement | null)?.blur();
}

/** Looks whether the guest has signed in since, in another tab. */
async function who() {
	if (!app.guest || router.path === "/login") return;
	let state: State;
	try {
		state = await api.state();
	} catch (err) {
		if (!(err instanceof ApiError) || err.status !== 401) whoLater();
		else if (err.reason) signedOut(err);
		return;
	}
	if (!app.guest) return;
	// That has to reach the guest's list before the account's takes its place.
	leaveField();
	if (pending || holds) return whoLater(1000);
	app.guest = false;
	app.open = app.toast = null;
	app.state = state;
	touch();
}

let moving = false;
let moveAfter = 0;
let moveWait = 30_000;

/** Moves what was written here before signing in into the account. */
async function bringGuestTodos() {
	if (moving || Date.now() < moveAfter || !waiting().length) return;
	moving = true;
	const done = await moveIn(api).catch((error) => ({ added: 0, left: waiting().length, error }));
	moving = false;
	touch();
	if (done?.error && signedOut(done.error)) return;
	const todos = (n: number) => (n === 1 ? "1 todo" : `${n} todos`);
	const added = done?.added ? `Added ${todos(done.added)} from this browser.` : "";
	if (done?.left === 0) {
		if (added) say(added);
		return;
	}
	// Another tab is at it, or it failed: then it is tried less and less often.
	const wait = done ? moveWait : 2000;
	moveAfter = Date.now() + wait;
	setTimeout(touch, wait + 100);
	if (!done) return;
	moveWait = Math.min(moveWait * 2, 3_600_000);
	say(`${added} Could not add ${todos(done.left)} from this browser yet. Nothing is lost, and it will be tried again.`.trim());
}

// --- Staying current ---

let started = false;
let listening = false;
let unsubscribe = () => {};
let lastDay = localDay();
let clock: ReturnType<typeof setInterval> | undefined;

function listen(late = false) {
	unsubscribe();
	unsubscribe = onChange(touch, late);
	listening = true;
}

function onVisible() {
	if (document.visibilityState !== "visible") return;
	// A phone may have dropped the stream while the page was away.
	if (listening) listen();
	touch();
	who();
}

function onOnline() {
	touch();
	who();
}

/** Another tab changed the guest's list, or signed in. */
function onStorage(e: StorageEvent) {
	if (!app.guest) return;
	if (e.key === SAVED && e.newValue) {
		// The other tab moves the todos now.
		leaveField();
		who();
	} else if (e.key === GUEST || e.key === null) touch();
}

export function start() {
	if (started) {
		// Back from the sign-in page.
		touch();
		who();
		return;
	}
	started = true;
	// Without a kept copy it is not known yet whether anyone is signed in.
	if (saved()) listen();
	document.addEventListener("visibilitychange", onVisible);
	window.addEventListener("online", onOnline);
	window.addEventListener("storage", onStorage);
	// The list belongs to a day: at midnight it is another list.
	clock = setInterval(() => {
		const day = localDay();
		if (day === lastDay) return;
		lastDay = day;
		touch();
	}, 15_000);
	// Today's list can be shown at once while it is read again. Another day's
	// would only flash by; it waits until the server turns out to be away.
	if (!app.state && saved()?.state.today === lastDay) showSaved();
	touch();
}

function stop() {
	if (!started) return;
	started = listening = false;
	unsubscribe();
	clearTimeout(whoTimer);
	clearInterval(clock);
	clearTimeout(timer);
	document.removeEventListener("visibilitychange", onVisible);
	window.removeEventListener("online", onOnline);
	window.removeEventListener("storage", onStorage);
}

// --- Messages ---

let toasts = 0;
let toastTimer: ReturnType<typeof setTimeout> | undefined;

export function say(text: string, undo?: () => void) {
	const id = ++toasts;
	app.toast = { id, text, undo };
	clearTimeout(toastTimer);
	toastTimer = setTimeout(() => dismiss(id), undo ? 8000 : 5000);
}

export function dismiss(id?: number) {
	if (id === undefined || app.toast?.id === id) app.toast = null;
}

// --- Writing ---

/** Sends a change that is already on the page. If it fails, undo runs and
 *  sorry is said. */
async function write<T>(call: () => Promise<T>, undo: () => void, sorry: string): Promise<T | undefined> {
	writes++;
	pending++;
	try {
		return await call();
	} catch (err) {
		if (err instanceof Gone || signedOut(err)) return undefined;
		undo();
		say(told(err) ? `${sorry} ${told(err)}` : sorry);
		return undefined;
	} finally {
		pending--;
		stale = true;
		settle();
	}
}

type Where = "today" | "inbox" | { day: string };

function listOf(where: Where): Todo[] | undefined {
	if (where === "today") return app.state?.todos;
	if (where === "inbox") return app.inbox ?? undefined;
	return pastPage().days?.find((d) => d.day === where.day)?.todos;
}

function find(id: number): { todo: Todo; where: Where; index: number } | undefined {
	const places: [Where, Todo[] | undefined][] = [
		["today", app.state?.todos],
		["inbox", app.inbox ?? undefined],
		...(pastPage().days ?? []).map((d): [Where, Todo[]] => [{ day: d.day }, d.todos]),
	];
	for (const [where, list] of places) {
		const index = list?.findIndex((t) => t.id === id) ?? -1;
		if (index >= 0) return { todo: list![index], where, index };
	}
}

function take(id: number): { todo: Todo; where: Where; index: number } | undefined {
	const f = find(id);
	if (!f) return;
	listOf(f.where)?.splice(f.index, 1);
	if (f.where === "inbox" && app.state) app.state.counts.inbox--;
	if (typeof f.where === "object") {
		const { day } = f.where;
		if (app.search) {
			const cached = app.history.days?.find((d) => d.day === day);
			if (cached) cached.todos = cached.todos.filter((t) => t.id !== id);
			app.search.days = app.search.days?.filter((d) => d.todos.length > 0) ?? null;
		}
		app.history.days = app.history.days?.filter((d) => d.todos.length > 0) ?? null;
	}
	return f;
}

function put(todo: Todo, where: Where, index: number) {
	if (find(todo.id)) return;
	const list = listOf(where);
	if (!list) return;
	list.splice(Math.min(index, list.length), 0, todo);
	if (where === "inbox" && app.state) app.state.counts.inbox++;
}

const brief = (title: string) => (title.length > 40 ? title.slice(0, 38).trimEnd() + "…" : title);

// Things are added in the order they were typed, one after the other.
let adding: Promise<unknown> = Promise.resolve();
function inTurn<T>(call: () => Promise<T>): Promise<T> {
	const p = adding.then(call, call);
	adding = p.catch(() => {});
	return p;
}

export function add(title: string) {
	const s = app.state;
	if (!s) return;
	const id = temp--;
	s.todos.push({
		id,
		day: s.today,
		title,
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
	});
	const made = write(
		() => inTurn(() => lists().add({ title, list: "today" })),
		() => take(id),
		`Could not add “${brief(title)}”.`,
	);
	bear(todoKeys, id, made);
	made.then((t) => {
		const mine = t && app.state?.todos.find((x) => x.id === id);
		if (mine) Object.assign(mine, { id: t.id, day: t.day, created_at: t.created_at });
	});
}

export function setDone(id: number, done: boolean) {
	const todo = find(id)?.todo;
	if (!todo) return;
	const was = { done: todo.done, done_at: todo.done_at, agent_goahead: todo.agent_goahead };
	if (done) todo.agent_goahead = false;
	todo.done = done;
	todo.done_at = done ? new Date().toISOString() : null;
	write(
		() => real(id).then((id) => lists().update(id, { done })),
		() => Object.assign(todo, was),
		done ? "Could not tick that off." : "Could not untick that.",
	);
}

export function edit(id: number, patch: Omit<Patch, "list" | "done">) {
	const todo = find(id)?.todo;
	if (!todo) return;
	const was = Object.fromEntries(Object.keys(patch).map((k) => [k, todo[k as keyof Todo]]));
	Object.assign(todo, patch);
	write(
		() => real(id).then((id) => lists().update(id, patch)),
		() => Object.assign(todo, was),
		"Could not save that change.",
	);
}

/** Today's order, as IDs from the top. */
export function reorder(ids: number[]) {
	const s = app.state;
	if (!s) return;
	const was = s.todos;
	const by = new Map(was.map((t) => [t.id, t]));
	s.todos = [...ids.flatMap((id) => by.get(id) ?? []), ...was.filter((t) => !ids.includes(t.id))];
	write(
		() => Promise.all(ids.map(real)).then((ids) => lists().reorder(ids)),
		() => {
			if (app.state) app.state.todos = was;
		},
		"Could not save the new order.",
	);
}

/** Deletes a todo, or dismisses it from the inbox. Can be undone. */
export function remove(id: number) {
	const f = take(id);
	if (!f) return;
	const { todo, where, index } = f;
	if (app.open === keyOf(id)) app.open = null;
	const gone = write(
		() => real(id).then((id) => lists().remove(id).then(() => id)),
		() => put(todo, where, index),
		where === "inbox" ? "Could not dismiss that." : "Could not delete that.",
	);
	say(where === "inbox" ? "Dismissed." : "Deleted.", () => {
		put(todo, where, index);
		write(
			() => gone.then((id) => (id ? lists().restore(id) : undefined)),
			() => take(todo.id),
			"Could not bring that back.",
		);
	});
}

// Keys of the todos that left for today, so that their rows can leave in that
// direction.
const sent = new Set<number>();
export const wasSent = (key: number) => sent.has(key);

/** Moves a todo from the inbox or from a past day to the end of today. */
export function toToday(id: number) {
	const s = app.state;
	if (s) sent.add(keyOf(id));
	const f = s && take(id);
	if (!s || !f) return;
	const { todo, where, index } = f;
	const was = todo.day;
	todo.day = s.today;
	s.todos.push(todo);
	const moved = write(
		() => api.update(id, { list: "today" }),
		() => {
			take(id);
			todo.day = was;
			put(todo, where, index);
		},
		"Could not move that to today.",
	);
	if (where !== "inbox") return say("Moved to today.");
	say("Sent to today.", () => {
		sent.delete(keyOf(id));
		take(id);
		todo.day = "";
		put(todo, "inbox", index);
		write(
			() => moved.then(() => api.update(id, { list: "inbox" })),
			() => {
				take(id);
				todo.day = s.today;
				put(todo, "today", Infinity);
			},
			"Could not move that back.",
		);
	});
}

// --- Steps ---

function step(todo: number, id: number): { todo: Todo; sub: Subitem; index: number } | undefined {
	const t = find(todo)?.todo;
	const index = t?.subitems.findIndex((s) => s.id === id) ?? -1;
	if (t && index >= 0) return { todo: t, sub: t.subitems[index], index };
}

export function addStep(todo: number, title: string) {
	const t = find(todo)?.todo;
	if (!t) return;
	const id = temp--;
	t.subitems.push({ id, title, done: false });
	const made = write(
		() => inTurn(() => real(todo).then((todo) => lists().addSubitem(todo, title))),
		() => {
			t.subitems = t.subitems.filter((s) => s.id !== id);
		},
		`Could not add “${brief(title)}”.`,
	).then((fresh) => fresh?.subitems.at(-1));
	bear(stepKeys, id, made);
	made.then((s) => {
		const mine = s && t.subitems.find((x) => x.id === id);
		if (mine) mine.id = s.id;
	});
}

export function editStep(todo: number, id: number, patch: { title?: string; done?: boolean }) {
	const f = step(todo, id);
	if (!f) return;
	const was = { title: f.sub.title, done: f.sub.done };
	Object.assign(f.sub, patch);
	write(
		() => real(id).then((id) => lists().updateSubitem(id, patch)),
		() => Object.assign(f.sub, was),
		"Could not save that change.",
	);
}

export function removeStep(todo: number, id: number) {
	const f = step(todo, id);
	if (!f) return;
	f.todo.subitems.splice(f.index, 1);
	write(
		() => real(id).then((id) => lists().removeSubitem(id)),
		() => f.todo.subitems.splice(Math.min(f.index, f.todo.subitems.length), 0, f.sub),
		"Could not remove that step.",
	);
}
