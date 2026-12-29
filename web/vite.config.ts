import { closeSync, openSync } from "node:fs";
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

const proxy = { "/api": backend, "/auth": backend };

export default defineConfig({
	plugins: [svelte(), keep],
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
