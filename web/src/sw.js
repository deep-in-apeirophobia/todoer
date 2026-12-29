// The service worker: lets the app open without a connection, and shows
// notifications. It keeps the page itself (HTML, script, styles, font), never the todos; those are in
// src/lib/saved.ts. vite.config.ts fills in the two constants.
const VERSION = "__VERSION__";
const SHELL = __SHELL__;

const shell = "shell-" + VERSION;
const extras = "extras"; // fonts for other scripts, kept once they are used
const pages = ["/", "/inbox", "/past", "/settings", "/agents", "/login"];

self.addEventListener("install", (event) => {
	event.waitUntil(
		caches
			.open(shell)
			.then((c) => c.addAll(SHELL.map((url) => (url === "/" ? new Request(url, { cache: "reload" }) : url))))
			.then(() => self.skipWaiting()),
	);
});

self.addEventListener("activate", (event) => {
	event.waitUntil(
		caches
			.keys()
			.then((names) => Promise.all(names.filter((n) => n !== shell && n !== extras).map((n) => caches.delete(n))))
			.then(() => self.clients.claim()),
	);
});

self.addEventListener("fetch", (event) => {
	const { request } = event;
	const url = new URL(request.url);
	// Everything else goes straight to the server: the API, and signing in and
	// out above all.
	if (request.method !== "GET" || url.origin !== location.origin) return;
	if (request.mode === "navigate") {
		if (pages.includes(url.pathname)) event.respondWith(page(request));
	} else if (url.pathname.startsWith("/assets/") || SHELL.includes(url.pathname)) {
		event.respondWith(asset(request));
	}
});

/** The server's page, or the kept one if it does not come soon. */
async function page(request) {
	const kept = await caches.match("/", { cacheName: shell });
	const fresh = fetch(request).then((res) => (res.status >= 500 && kept ? kept.clone() : res));
	if (!kept) return fresh;
	const late = new Promise((resolve) => setTimeout(resolve, 3000, kept));
	return Promise.race([fresh, late]).catch(() => kept);
}

/** Names in /assets/ change with their content, so a kept one is right. */
async function asset(request) {
	const kept = await caches.match(request);
	if (kept) return kept;
	const res = await fetch(request);
	if (res.ok && request.url.endsWith(".woff2")) {
		const copy = res.clone();
		caches.open(extras).then((c) => c.put(request, copy));
	}
	return res;
}

// --- Notifications ---
// The messages are those of internal/notify.

self.addEventListener("push", (event) => {
	const { title, body, url, tag } = event.data.json();
	event.waitUntil(
		self.registration.showNotification(title, { body, tag, renotify: true, icon: "/icon-192.png", badge: "/badge.png", data: { url } }),
	);
});

self.addEventListener("notificationclick", (event) => {
	event.notification.close();
	const url = new URL(event.notification.data.url, location.origin).href;
	event.waitUntil(
		self.clients.matchAll({ type: "window", includeUncontrolled: true }).then(async (windows) => {
			const open = windows.find((w) => new URL(w.url).origin === location.origin);
			if (!open) return self.clients.openWindow(url);
			await open.focus();
			if (open.url !== url) await open.navigate(url).catch(() => self.clients.openWindow(url));
		}),
	);
});

// The push service gave the browser another address.
self.addEventListener("pushsubscriptionchange", (event) => {
	event.waitUntil(
		(async () => {
			const { key } = await (await fetch("/api/push")).json();
			const sub = event.newSubscription ?? (await self.registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key }));
			await fetch("/api/push", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(sub) });
		})(),
	);
});
