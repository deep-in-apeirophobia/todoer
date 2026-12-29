<script lang="ts">
	// Notifications, where the todos are kept, a copy of them to download, and the agents
	// that add to them.
	import { onMount } from "svelte";
	import Agents from "../components/Agents.svelte";
	import Mark from "../components/Mark.svelte";
	import Notifications from "../components/Notifications.svelte";
	import Stroke from "../components/Stroke.svelte";
	import type { Storage } from "../lib/api";
	import { ApiError } from "../lib/api";
	import { download } from "../lib/download";
	import { arrive } from "../lib/motion";
	import { ring, seeded, tick } from "../lib/sketch";
	import { app, signedOut, told } from "../lib/store.svelte";

	const places: { id: Storage; name: string; short: string; about: string; move: string }[] = [
		{
			id: "atproto",
			name: "On your Bluesky server",
			short: "Bluesky",
			about:
				"In a private space on your own Bluesky server. They are not public: only you and the apps you allow can read them. " +
				"That is access control, not encryption, so your Bluesky server and todoer can read them. Spaces are new and still in beta.",
			move:
				"All your todos move to your Bluesky server, past days included. Bluesky asks you to allow it first. " +
				"The copy on todoer is removed once the new one is checked.",
		},
		{
			id: "server",
			name: "On todoer",
			short: "todoer",
			about: "In todoer's own database. Nothing is kept in your Bluesky account.",
			move:
				"All your todos move to todoer's database, past days included. " +
				"The copy on your Bluesky server is removed once the new one is checked.",
		},
	];

	const moved: Record<string, string> = {
		atproto: "Moved. Your todos are now on your Bluesky server.",
		server: "Moved. Your todos are now on todoer.",
	};
	const still = "Your todos are where they were.";
	const errors: Record<string, string> = {
		busy: `Too many tries at once, so nothing has moved. ${still} Wait a minute, then try again.`,
		denied: `You did not allow it on Bluesky, so nothing has moved. ${still}`,
		no_space: `Your Bluesky server gave todoer no access to a space, so nothing has moved. ${still}`,
		move_failed: `The move did not finish, so nothing has moved. ${still} Try again in a moment.`,
		failed: `That did not work, so nothing has moved. ${still}`,
	};

	// How the last move ended, as the server put it in the address. It is
	// said once: the address is cleaned, so a reload does not say it again.
	const query = new URLSearchParams(location.search);
	const done = moved[query.get("moved") ?? ""] ?? "";
	const error = query.has("error") ? (errors[query.get("error")!] ?? errors.failed) : "";
	const result = error || done;

	const here = $derived(app.state!.storage);
	/** The place picked to move to, while it is not yet done. */
	let wanted = $state<Storage | null>(null);
	const picked = $derived(wanted ?? here);
	const target = $derived(places.find((p) => p.id === wanted && p.id !== here));
	/** The form is on its way; the browser waits for the server. */
	let sending = $state(false);

	// Moved in another tab: what was asked here no longer makes sense.
	$effect(() => {
		here;
		wanted = null;
	});

	onMount(() => {
		if (location.search) history.replaceState(null, "", location.pathname + location.hash);
		// Back from Bluesky's page without an answer: the form can be sent again.
		const back = (e: PageTransitionEvent) => e.persisted && (sending = false);
		window.addEventListener("pageshow", back);
		return () => window.removeEventListener("pageshow", back);
	});

	// --- A copy to keep ---

	type Format = "json" | "csv";
	const files: { format: Format; name: string; about: string }[] = [
		{ format: "json", name: "JSON", about: "The complete copy." },
		{ format: "csv", name: "CSV", about: "Opens in a spreadsheet." },
	];
	/** The file being fetched. */
	let getting = $state<Format | null>(null);
	/** It is taking long enough to say so. */
	let slow = $state(false);
	let saved = $state("");
	let refused = $state("");

	async function get(format: Format) {
		if (getting) return;
		getting = format;
		saved = refused = "";
		const wait = setTimeout(() => (slow = true), 300);
		try {
			saved = await download(format);
		} catch (err) {
			if (!signedOut(err)) {
				refused =
					told(err) ||
					(err instanceof ApiError
						? "That did not work. Try again in a moment."
						: "Could not reach the server. Try again in a moment.");
			}
		}
		clearTimeout(wait);
		slow = false;
		getting = null;
	}

	const circle = (seed: number) => ring(seeded(seed), 12, 12, 8.6, 8.4);
	const dot = (seed: number) => ring(seeded(seed), 12, 12, 2.6, 2.5);
	const yes = tick(seeded(18), 17);
</script>

<a class="back quiet" href="/"><Mark name="back" size={18} />Today</a>
<h1>Settings</h1>

<section>
	<Notifications />
</section>

<section>
	<h2 class="part" id="kept">Where your todos are kept<Stroke seed={7} /></h2>

	{#if result}
		<p class={["result", { error }]} role={error ? "alert" : "status"} in:arrive={{ delay: 200 }}>
			{#if !error}
				<svg viewBox="0 0 22 20" width="22" height="20" aria-hidden="true"><path d={yes} pathLength="1" /></svg>
			{/if}
			<span>{result}</span>
		</p>
	{/if}

	<div class="places" role="radiogroup" aria-labelledby="kept">
		{#each places as p, i (p.id)}
			<label class={["place", { here: p.id === here, picked: p.id === picked }]}>
				{#if p.id === here}<Stroke kind="box" seed={21 + i} />{/if}
				<input
					class="sr"
					type="radio"
					name="place"
					value={p.id}
					checked={p.id === picked}
					disabled={sending}
					aria-labelledby="name-{p.id}"
					aria-describedby="about-{p.id}"
					onchange={() => (wanted = p.id)}
				/>
				<svg class="radio" viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
					<path d={circle(31 + i)} />
					{#if p.id === picked}<path class="dot" d={dot(41 + i)} />{/if}
				</svg>
				<span class="words">
					<span class="name" id="name-{p.id}">
						{p.name}
						{#if p.id === here}<span class="now">your todos are here</span>{/if}
					</span>
					<span class="about" id="about-{p.id}">{p.about}</span>
				</span>
			</label>
		{/each}
	</div>

	<div aria-live="polite">
		{#if target}
			<form
				class="move"
				method="post"
				action="/auth/storage"
				in:arrive
				onsubmit={(e) => {
					if (sending) e.preventDefault();
					sending = true;
				}}
			>
				<input type="hidden" name="to" value={target.id} />
				{#if sending}
					<p class="working">
						Moving your todos<span class="dots" aria-hidden="true"><i>.</i><i>.</i><i>.</i></span>
						<span class="wait">This can take a few seconds. Keep this page open.</span>
					</p>
				{:else}
					<p>{target.move}</p>
				{/if}
				<div class="do">
					<button class="primary" disabled={sending}>
						{sending ? "Moving" : `Move to ${target.short}`}<Stroke kind="box" seed={14} />
					</button>
					{#if !sending}
						<button type="button" class="quiet" onclick={() => (wanted = null)}>Leave them here</button>
					{/if}
				</div>
			</form>
		{/if}
	</div>

	<p class="same">Agents work the same either way.</p>
</section>

<section>
	<h2 class="part" id="copy">Download your todos<Stroke seed={12} /></h2>
	<p class="what">Every todo in one file, past days included.</p>
	<ul class="files">
		{#each files as f (f.format)}
			<li class={{ away: getting && getting !== f.format }}>
				<button
					type="button"
					class="file"
					aria-disabled={!!getting}
					aria-describedby="about-{f.format}"
					onclick={() => get(f.format)}
				>
					<Mark name="down" /><span class="sr">Download as </span><span class="kind">{f.name}</span>
				</button>
				<span class="about" id="about-{f.format}">
					{#if slow && getting === f.format}
						Getting your todos<span class="dots" aria-hidden="true"><i>.</i><i>.</i><i>.</i></span>
					{:else}
						{f.about}
					{/if}
				</span>
			</li>
		{/each}
	</ul>
	<div aria-live="polite">
		{#if refused}
			<p class="result error" role="alert" in:arrive>
				<span>Nothing was downloaded. {refused}</span>
			</p>
		{:else if saved}
			<p class="result" in:arrive>
				<svg viewBox="0 0 22 20" width="22" height="20" aria-hidden="true"><path d={yes} pathLength="1" /></svg>
				<span>Downloaded <span class="filename">{saved}</span>.</span>
			</p>
		{/if}
	</div>
</section>

<section>
	<Agents />
</section>

<style>
	section + section {
		margin-top: 44px;
	}
	.result {
		display: flex;
		align-items: flex-start;
		gap: 8px;
		max-width: 30em;
		margin: 0 0 16px;
		font-weight: 500;
	}
	.result svg {
		flex: none;
		margin-top: 3px;
		overflow: visible;
	}
	.result path {
		fill: none;
		stroke: currentColor;
		stroke-width: 2.1;
		stroke-linecap: round;
		stroke-linejoin: round;
		stroke-dasharray: 1 2;
		stroke-dashoffset: 1.02;
		animation: written 0.3s cubic-bezier(0.3, 0.1, 0.3, 1) 0.5s forwards;
	}
	@keyframes written {
		to {
			stroke-dashoffset: 0;
		}
	}

	.places {
		display: grid;
		gap: 6px;
		margin: 0 -14px;
	}
	.place {
		position: relative;
		display: flex;
		align-items: flex-start;
		gap: 10px;
		min-height: 48px;
		padding: 11px 14px 13px 12px;
		border-radius: 10px;
		cursor: pointer;
	}
	.place:has(input:disabled) {
		cursor: default;
	}
	.place:has(input:focus-visible) {
		outline: 2px solid var(--ink);
		outline-offset: 2px;
	}
	.radio {
		flex: none;
		margin-top: 2px;
		overflow: visible;
		color: var(--pencil);
		transition: transform 0.15s;
	}
	.picked .radio {
		color: var(--ink);
	}
	.place:active:not(:has(input:disabled)) .radio {
		transform: scale(0.9);
	}
	.radio path {
		fill: none;
		stroke: currentColor;
		stroke-width: 1.5;
		stroke-linecap: round;
		stroke-linejoin: round;
	}
	.radio .dot {
		stroke-width: 4.2;
	}
	.words {
		display: flex;
		flex-direction: column;
		gap: 3px;
		min-width: 0;
	}
	.name {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 0 0.7em;
	}
	.here .name {
		font-weight: 600;
	}
	.now {
		font-size: var(--small);
		font-weight: 500;
	}
	.about,
	.same,
	.wait {
		color: var(--pencil);
		font-size: var(--small);
	}
	.same {
		margin: 16px 0 0;
	}

	.what {
		max-width: 31em;
		margin: 0 0 4px;
	}
	.files {
		margin: 0 0 0 -10px;
		padding: 0;
		list-style: none;
	}
	.files li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0 6px;
		transition: opacity 0.15s;
	}
	.files .away {
		opacity: 0.5;
	}
	.file {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		min-width: 6.2em;
		min-height: 44px;
		padding: 0 10px;
		border-radius: 10px;
		font-weight: 500;
	}
	.file[aria-disabled="true"] {
		cursor: default;
	}
	.kind {
		text-decoration: underline;
		text-decoration-thickness: 1.5px;
		text-underline-offset: 3px;
		text-decoration-color: var(--rule);
		transition: text-decoration-color 0.15s;
	}
	.file:not([aria-disabled="true"]):hover .kind {
		text-decoration-color: currentColor;
	}
	.file :global(.mark) {
		transition: transform 0.18s;
	}
	.file:not([aria-disabled="true"]):hover :global(.mark),
	.file:not([aria-disabled="true"]):active :global(.mark) {
		transform: translateY(2px);
	}
	.files + div .result {
		margin: 8px 0 0;
	}
	.filename {
		overflow-wrap: anywhere;
	}

	.move {
		max-width: 31em;
		margin: 14px 0 6px;
	}
	.move p {
		margin: 0 0 12px;
	}
	.wait {
		display: block;
	}
	.do {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 4px 8px;
	}
	.dots i {
		font-style: normal;
		animation: dot 1.2s infinite both;
	}
	.dots i:nth-child(2) {
		animation-delay: 0.2s;
	}
	.dots i:nth-child(3) {
		animation-delay: 0.4s;
	}
	@keyframes dot {
		0%,
		20% {
			opacity: 0.15;
		}
		50%,
		80% {
			opacity: 1;
		}
		100% {
			opacity: 0.15;
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.result path {
			animation: none;
			stroke-dasharray: none;
		}
		.dots i {
			animation: none;
		}
	}
</style>
