// Moves the guest's todos into the account that signed in. Each one leaves
// this browser only once the account has all of it, so a move that breaks off
// loses nothing and can be tried again.

import type { api } from "./api";
import { KEY, moved, trying, waiting, type Kept } from "./guest.ts";

type Server = Pick<typeof api, "add" | "update" | "updateSubitem">;

export interface Moved {
	added: number;
	/** How many are still here. */
	left: number;
	/** What stopped it. */
	error?: unknown;
}

/** Sends one todo. Returns false if the account had it and has deleted it. */
async function send(server: Server, todo: Kept): Promise<boolean> {
	const { title, notes, urgent, keep, deadline, project, ref } = todo;
	const subitems = todo.subitems.map((s) => s.title);
	// If the account has this ref, this changes nothing and returns what it has.
	const there = await server.add({ title, notes, urgent, keep, deadline, project, subitems, list: "today", source_ref: ref });
	if (!there.id) return false;
	// Steps are found by their title: the user may have changed them there
	// since an earlier try.
	const steps = [...there.subitems];
	for (const step of todo.subitems) {
		const i = steps.findIndex((s) => s.title === step.title);
		if (i < 0) continue;
		const [s] = steps.splice(i, 1);
		if (step.done && !s.done) await server.updateSubitem(s.id, { done: true });
	}
	if (todo.done && !there.done) await server.update(there.id, { done: true });
	return true;
}

/** The server understood and said no. Others may still go through. */
const refused = (err: unknown) => [400, 404].includes((err as { status?: number }).status ?? 0);

async function run(server: Server): Promise<Moved> {
	const failed = new Set<number>();
	let added = 0;
	let error: unknown;
	for (;;) {
		const next = waiting().find((t) => !failed.has(t.id));
		if (!next) break;
		try {
			const todo = trying(next);
			const there = await send(server, todo);
			if (moved(todo) && there) added++;
		} catch (err) {
			error = err;
			failed.add(next.id);
			if (!refused(err)) break;
		}
	}
	return { added, left: waiting().length, error };
}

/** Undefined if another tab is at it. */
export async function moveIn(server: Server): Promise<Moved | undefined> {
	if (!navigator.locks) return run(server);
	return navigator.locks.request(KEY, { ifAvailable: true }, (lock) => (lock ? run(server) : undefined));
}
