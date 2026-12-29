<script lang="ts">
	// Whether this browser shows notifications.
	import { onMount } from "svelte";
	import { arrive } from "../lib/motion";
	import { pushState, turnOff, turnOn, type Push } from "../lib/push";
	import { app, signedOut, told } from "../lib/store.svelte";
	import Check from "./Check.svelte";
	import Stroke from "./Stroke.svelte";

	const did = $derived(app.state!.user.did);
	let now = $state<Push | null>(null);
	let busy = $state(false);
	let sorry = $state("");

	const hints: Partial<Record<Push, string>> = {
		blocked: "This browser blocks notifications from todoer. Allow them for this site in the browser's settings, then come back here.",
		install: "On an iPhone or iPad, add todoer to the home screen first, then turn them on in the app there.",
		unsupported: "This browser cannot show them.",
	};

	onMount(() => {
		const look = async () => {
			if (!busy) now = await pushState(did);
		};
		look();
		// Back from the browser's settings.
		document.addEventListener("visibilitychange", look);
		return () => document.removeEventListener("visibilitychange", look);
	});

	async function set(on: boolean) {
		if (busy) return;
		busy = true;
		sorry = "";
		const before = now;
		now = on ? "on" : "off";
		try {
			now = on ? await turnOn(did) : await turnOff();
		} catch (err) {
			now = before;
			if (!signedOut(err)) sorry = told(err) || `Could not turn them ${on ? "on" : "off"}. Try again in a moment.`;
		}
		busy = false;
	}
</script>

<h2 class="part">Notifications<Stroke seed={16} /></h2>
<p class="what">Urgent tasks from agents at once. What is due today and tomorrow, at 9 in the morning.</p>
{#if now === "on" || now === "off"}
	<div class="switch">
		<Check checked={now === "on"} seed={51} label="Notifications on this device" onchange={set}>
			<span aria-hidden="true">On this device</span>
		</Check>
	</div>
{/if}
<div aria-live="polite">
	{#if sorry}
		<p class="hint error" in:arrive>{sorry}</p>
	{:else if now && hints[now]}
		<p class="hint">{hints[now]}</p>
	{/if}
</div>

<style>
	.what {
		max-width: 30em;
		margin: 0 0 6px;
	}
	.switch {
		margin-left: -12px;
	}
	.hint {
		max-width: 32em;
		margin: 6px 0 0;
		color: var(--pencil);
		font-size: var(--small);
	}
	.hint.error {
		color: var(--red);
		font-weight: 500;
	}
</style>
