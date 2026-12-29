#!/usr/bin/env node
// Publishes lexicons/ as public records in the account that owns the names, so
// that Bluesky's permission page can call the space "Todos". Needed once, and
// again after a lexicon changes.
//
//   node scripts/publish-lexicons.mjs <did> < file-with-an-app-password
//
// The names also need a DNS record: _lexicon.todoer.atrin.dev TXT "did=<did>"
import { readFileSync, globSync } from "node:fs";

const did = process.argv[2];
const password = readFileSync(0, "utf8").trim();
if (!did?.startsWith("did:plc:") || !password) throw new Error("usage: publish-lexicons.mjs <did> < app-password");

const doc = await (await fetch(`https://plc.directory/${did}`)).json();
const pds = doc.service.find((s) => s.id.endsWith("#atproto_pds")).serviceEndpoint;

async function post(method, body, token) {
	const res = await fetch(`${pds}/xrpc/${method}`, {
		method: "POST",
		headers: { "Content-Type": "application/json", ...(token && { Authorization: `Bearer ${token}` }) },
		body: body && JSON.stringify(body),
	});
	const text = await res.text();
	if (!res.ok) throw new Error(`${method}: ${res.status} ${text}`);
	return text ? JSON.parse(text) : null;
}

const session = await post("com.atproto.server.createSession", { identifier: did, password });
try {
	const root = new URL("..", import.meta.url).pathname;
	for (const file of globSync("lexicons/**/*.json", { cwd: root })) {
		const lexicon = JSON.parse(readFileSync(root + file, "utf8"));
		const { uri } = await post(
			"com.atproto.repo.putRecord",
			{
				repo: did,
				collection: "com.atproto.lexicon.schema",
				rkey: lexicon.id,
				record: { $type: "com.atproto.lexicon.schema", ...lexicon },
			},
			session.accessJwt,
		);
		console.log("published", uri);
	}
} finally {
	await post("com.atproto.server.deleteSession", undefined, session.refreshJwt);
}
