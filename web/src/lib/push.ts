// Notifications in this browser. The server sends them (internal/notify), and
// the service worker shows them, whether or not the app is open.

import { api } from "./api";

export type Push =
	| "on"
	| "off"
	/** The user, or the browser's own rules, said no. Only they can undo that. */
	| "blocked"
	/** iPhones and iPads allow it only in an app on the home screen. */
	| "install"
	| "unsupported";

// Whose notifications this browser shows. They come back with that account's
// next sign-in, and with no other's.
const KEY = "todoer.push";

function chosen(): string | null {
	try {
		return localStorage.getItem(KEY);
	} catch {
		return null;
	}
}

function choose(did: string | null) {
	try {
		if (did) localStorage.setItem(KEY, did);
		else localStorage.removeItem(KEY);
	} catch {
		// Then it has to be turned on again after the next sign-in.
	}
}

async function manager(): Promise<PushManager | undefined> {
	return (await navigator.serviceWorker?.getRegistration())?.pushManager;
}

export async function pushState(did: string): Promise<Push> {
	if (!("Notification" in window) || !(await manager())) {
		const apple = /iPhone|iPad/.test(navigator.userAgent) || (/Mac/.test(navigator.userAgent) && navigator.maxTouchPoints > 1);
		return apple && !matchMedia("(display-mode: standalone)").matches ? "install" : "unsupported";
	}
	if (Notification.permission === "denied") return "blocked";
	if (Notification.permission !== "granted" || chosen() !== did) return "off";
	return (await (await manager())!.getSubscription()) ? "on" : "off";
}

/** Asks the user if need be. Call it from a click. */
export async function turnOn(did: string): Promise<Push> {
	if ((await Notification.requestPermission()) !== "granted") return pushState(did);
	const { key } = await api.push();
	const push = (await manager())!;
	// One made for another key would never get anything.
	await (await push.getSubscription())?.unsubscribe();
	await api.setPush(await push.subscribe({ userVisibleOnly: true, applicationServerKey: key }));
	choose(did);
	return "on";
}

export async function turnOff(): Promise<Push> {
	choose(null);
	await api.removePush();
	await (await (await manager())?.getSubscription())?.unsubscribe();
	return "off";
}

/** Tells the server about a subscription it may have lost: it forgets them
 *  when a session ends. */
export async function resume(did: string) {
	if (chosen() !== did || (await pushState(did)) === "unsupported" || Notification.permission !== "granted") return;
	const push = (await manager())!;
	const { key, endpoint } = await api.push();
	const sub = (await push.getSubscription()) ?? (await push.subscribe({ userVisibleOnly: true, applicationServerKey: key }));
	if (sub.endpoint !== endpoint) await api.setPush(sub);
}
