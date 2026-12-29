import { createHash } from "node:crypto";
import { closeSync, openSync, readFileSync } from "node:fs";
import { svelte } from "@sveltejs/vite-plugin-svelte";
import { defineConfig, type Plugin } from "vite";

const backend = "http://127.0.0.1:8099";

// The same policy the Go server sends (internal/server/server.go), so that
// `npm run preview` fails the way production would.
const csp =
	"default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; font-src 'self'; connect-src 'self'; manifest-src 'self'; " +
	"form-action 'self' https:; frame-ancestors 'none'; base-uri 'none'";

/** web/embed.go embeds dist, which must never be empty: put .keep back. */
const keep: Plugin = {
	name: "keep",
	apply: "build",
	closeBundle: () => closeSync(openSync("dist/.keep", "a")),
};

/** Writes /sw.js with the files the app needs to open without a connection. */
const serviceWorker: Plugin = {
	name: "service-worker",
	apply: "build",
	enforce: "post",
	generateBundle(_, bundle) {
		const built = Object.keys(bundle).filter((f) => /\.(js|css)$/.test(f) || /-latin-wght-normal-.*\.woff2$/.test(f));
		const shell = ["/", "/favicon.svg", "/manifest.json", "/icon-192.png", ...built.sort().map((f) => "/" + f)];
		const code = readFileSync("src/sw.js", "utf8");
		const version = createHash("sha256")
			.update(code + shell + readFileSync("index.html") + readFileSync("public/manifest.json"))
			.digest("hex")
			.slice(0, 12);
		this.emitFile({
			type: "asset",
			fileName: "sw.js",
			source: code.replace("__VERSION__", version).replace("__SHELL__", JSON.stringify(shell)),
		});
	},
};

const proxy = { "/api": backend, "/auth": backend };

export default defineConfig({
	plugins: [svelte(), keep, serviceWorker],
	build: { outDir: "dist", emptyOutDir: true, target: "es2022" },
	// 127.0.0.1, not localhost: the session cookie belongs to that host.
	server: { host: "127.0.0.1", port: 5173, strictPort: true, proxy },
	preview: {
		host: "127.0.0.1",
		port: 4173,
		strictPort: true,
		proxy,
		headers: { "Content-Security-Policy": csp },
	},
});
