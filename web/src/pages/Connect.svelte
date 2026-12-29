<script lang="ts">
	// An app, such as Claude or ChatGPT, asks to use the todos. Anyone can
	// write such an app and call it anything, so the page says whose it is.
	import { onMount } from "svelte";
	import Stroke from "../components/Stroke.svelte";
	import { api, ApiError, type Ask } from "../lib/api";
	import { arrive } from "../lib/motion";
	import { signedOut, told } from "../lib/store.svelte";

	const query = new URLSearchParams(location.search);
	const id = query.get("id") ?? "";
	const reasons: Record<string, string> = {
		unknown_app: "todoer could not make sure which app this is, so it was not connected.",
		busy: "Too many apps are asking at once. Wait a minute, then start again in the app.",
		over: "This question is no longer open. Start again in the app.",
	};

	let ask = $state<Ask | null>(null);
	let problem = $state(query.has("error") ? (reasons[query.get("error")!] ?? reasons.unknown_app) : id ? "" : reasons.over);
	let answered = $state<"yes" | "no" | null>(null);

	function failed(err: unknown) {
		if (signedOut(err)) return;
		problem = told(err) || (err instanceof ApiError && err.status === 404 ? reasons.over : "That did not work. Start again in the app.");
	}

	onMount(() => {
		if (!problem) api.ask(id).then((a) => (ask = a), failed);
	});

	async function answer(allow: boolean) {
		if (answered) return;
		answered = allow ? "yes" : "no";
		try {
			location.assign(await api.answer(id, allow));
		} catch (err) {
			answered = null;
			failed(err);
		}
	}
</script>

{#if problem}
	<h1>Not connected</h1>
	<p class="blank" role="alert">{problem} <a href="/">Back to today.</a></p>
{:else if ask}
	<div in:arrive>
		<h1>Connect <span dir="auto">{ask.name}</span>?</h1>
		<p>
			{#if ask.local}
				An app on your own computer wants to use your todos. It says it is {ask.name}, by <strong>{ask.host}</strong>.
			{:else}
				An app by <strong>{ask.host}</strong> wants to use your todos.
			{/if}
		</p>
		<ul>
			<li>It can read all your lists, past days included.</li>
			<li>It can add, change and delete todos.</li>
			<li>It stays connected until you remove it in the settings, or until it has not been used for 90 days.</li>
		</ul>
		<p class="care">Allow it only if you have just asked for this yourself{ask.local ? ", on this computer" : ""}.</p>
		<div class="do">
			<button class="primary" disabled={!!answered} onclick={() => answer(true)}>
				{answered === "yes" ? "Connecting" : "Allow"}<Stroke kind="box" seed={15} />
			</button>
			<button class="quiet" disabled={!!answered} onclick={() => answer(false)}>Do not allow</button>
		</div>
	</div>
{/if}

<style>
	p,
	ul {
		max-width: 32em;
	}
	ul {
		margin: 14px 0;
		padding-left: 1.2em;
	}
	li {
		margin: 4px 0;
	}
	strong {
		font-weight: 600;
		overflow-wrap: anywhere;
	}
	.care {
		color: var(--pencil);
	}
	.do {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 12px;
		margin-top: 26px;
	}
</style>
