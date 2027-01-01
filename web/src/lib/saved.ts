// The lists as last read, kept in this browser so that the app has something
// to show without a connection. Gone as soon as the session is.

import type { Day, State, Todo } from "./api";

export const KEY = "todoer.saved";

export interface Saved {
	at: number;
	state: State;
	inbox: Todo[] | null;
	past: Day[] | null;
}

export function save(copy: Omit<Saved, "at">) {
	try {
		localStorage.setItem(KEY, JSON.stringify({ at: Date.now(), ...copy }));
	} catch {
		// Full or not allowed. An older copy would be misleading.
		forget();
	}
}

export function saved(): Saved | null {
	try {
		return JSON.parse(localStorage.getItem(KEY) ?? "null");
	} catch {
		return null;
	}
}

export function forget() {
	try {
		localStorage.removeItem(KEY);
	} catch {
		// Not allowed, so there is nothing.
	}
}
