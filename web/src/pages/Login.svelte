<script lang="ts">
	import { onMount } from "svelte";
	import Stroke from "../components/Stroke.svelte";
	import { api } from "../lib/api";
	import { arrive } from "../lib/motion";
	import { go } from "../lib/router.svelte";

	const reasons: Record<string, string> = {
		busy: "Too many sign-ins at once. Wait a minute, then try again.",
		handle: "Type your Bluesky handle first, like name.bsky.social.",
		not_allowed: "This notebook belongs to someone else. That account cannot open it.",
		expired: "That sign-in took too long, or was started in another browser. Try again.",
		failed: "Signing in did not work. Check the handle and try again.",
		denied: "You did not allow todoer on Bluesky, so you are not signed in. Sign in again and allow it.",
		no_space: "Your Bluesky server gave todoer no access to your space, where your todos are. Sign in again and allow it.",
		sign_in_again: "Your Bluesky server ended todoer's access to your todos. They are still there. Sign in again to open them.",
	};
	const code = new URLSearchParams(location.search).get("error");
	const error = code ? (reasons[code] ?? reasons.failed) : "";

	let needsHandle = $state<boolean | null>(null);
	let sending = $state(false);

	onMount(() => {
		api.needsHandle().then(
			(n) => (needsHandle = n),
			() => (needsHandle = true),
		);
		// Already signed in: there is nothing to do here.
		api.state().then(
			() => go("/", true),
			() => {},
		);
	});
</script>

<div class="login">
	<h1><span>todoer<Stroke seed={4} draw /></span></h1>
	<p class="lede">One list, for today.</p>

	{#if needsHandle !== null}
		<form method="post" action="/auth/login" in:arrive onsubmit={() => (sending = true)}>
			{#if needsHandle}
				<label for="handle">Bluesky handle</label>
				<input
					id="handle"
					name="handle"
					placeholder="name.bsky.social"
					autocomplete="username"
					autocapitalize="none"
					autocorrect="off"
					spellcheck="false"
					required
				/>
			{/if}
			<button class="primary" disabled={sending}>Sign in with Bluesky<Stroke kind="box" seed={6} /></button>
		</form>
	{/if}

	{#if error}
		<p class="error" role="alert">{error}</p>
	{/if}
	<!-- While the server wants a new sign-in, every page leads back here. -->
	{#if code !== "sign_in_again"}
		<a href="/" class="quiet without">Use it without signing in</a>
	{/if}
</div>

<style>
	.login {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		padding-top: min(18vh, 140px);
	}
	h1 {
		margin: 0;
		font-size: clamp(2.6rem, 12vw, 3.4rem);
	}
	h1 span {
		position: relative;
	}
	.lede {
		margin: 14px 0 34px;
		color: var(--pencil);
	}
	form {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		width: 100%;
		max-width: 340px;
	}
	label {
		color: var(--pencil);
		font-size: var(--small);
	}
	input {
		width: 100%;
		margin-bottom: 22px;
	}
	.without {
		margin: 18px 0 0 -10px;
	}
	.error {
		max-width: 26em;
		margin: 26px 0 0;
	}
</style>
