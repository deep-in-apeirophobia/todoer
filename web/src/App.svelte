<script lang="ts">
	import { untrack } from "svelte";
	import { cubicOut } from "svelte/easing";
	import Slip from "./components/Slip.svelte";
	import Stroke from "./components/Stroke.svelte";
	import { ms } from "./lib/motion";
	import { resume } from "./lib/push";
	import { go, router } from "./lib/router.svelte";
	import { forget } from "./lib/saved";
	import { app, retry, start } from "./lib/store.svelte";
	import Connect from "./pages/Connect.svelte";
	import Inbox from "./pages/Inbox.svelte";
	import Login from "./pages/Login.svelte";
	import Past from "./pages/Past.svelte";
	import Settings from "./pages/Settings.svelte";
	import Today from "./pages/Today.svelte";

	const pages: Record<string, { page: typeof Today; title: string }> = {
		"/": { page: Today, title: "Today" },
		"/inbox": { page: Inbox, title: "Inbox" },
		"/past": { page: Past, title: "Past days" },
		"/settings": { page: Settings, title: "Settings" },
		"/connect": { page: Connect, title: "Connect an app" },
		"/login": { page: Login, title: "Sign in" },
	};
	const here = $derived(pages[router.path]);
	const signedIn = $derived(router.path !== "/login");
	// The last read failed, and this page has nothing to show without it or
	// the server said why.
	const stuck = $derived(
		app.down &&
			(!app.state ||
				!!app.savedAt ||
				!!app.trouble ||
				(router.path === "/inbox" && !app.inbox) ||
				(router.path === "/past" && !app.history.days)),
	);
	const notice = $derived.by(() => {
		const why = app.trouble || "Cannot reach the server. Trying again.";
		if (!app.savedAt) return why;
		const day = new Date(app.savedAt).toDateString() === new Date().toDateString() ? {} : { day: "numeric", month: "long" };
		const when = new Date(app.savedAt).toLocaleString(undefined, { hour: "2-digit", minute: "2-digit", ...day } as Intl.DateTimeFormatOptions);
		return `${why} This is your list as of ${when}. Changes need a connection.`;
	});
	// Once per account: the server may have forgotten this browser.
	const did = $derived(app.savedAt ? undefined : app.state?.user.did);
	$effect(() => {
		if (did) resume(did).catch((err) => console.warn("Notifications are not set up:", err));
	});
	let trying = $state(false);
	async function again() {
		trying = true;
		await retry();
		trying = false;
	}

	$effect(() => {
		// Only the page decides this, not the lists that start() looks at.
		if (signedIn) untrack(start);
		else forget(); // signing out leads here
	});
	// A guest has today's list and nothing else.
	$effect(() => {
		if (app.guest && here && signedIn && router.path !== "/") go("/login", true);
	});
	$effect(() => {
		document.title = here ? `${here.title} · todoer` : "todoer";
	});

	// A page turns toward where it leads: lists come in from the right, and
	// today comes back from the left.
	const turnIn = (_: Element) => ({
		delay: ms(110),
		duration: ms(260),
		easing: cubicOut,
		css: (t: number, u: number) => `opacity:${t};transform:translateX(${u * 18 * router.dir}px)`,
	});
	const turnOut = (_: Element) => ({
		duration: ms(120),
		css: (t: number, u: number) => `opacity:${t};transform:translateX(${u * -10 * router.dir}px)`,
	});
</script>

<svelte:window
	onkeydown={(e) => {
		// Escape puts an open todo away, wherever the focus is. A field that
		// had changes takes the key for itself first, to drop them.
		if (e.key === "Escape" && !e.defaultPrevented) app.open = null;
	}}
/>

<div class="book">
	{#key router.path}
		<div class="page" in:turnIn out:turnOut>
			<main>
				{#if !here}
					<h1>Not a page</h1>
					<p class="blank">There is nothing at this address. <a href="/">Back to today.</a></p>
				{:else if !signedIn}
					<Login />
				{:else}
					{#if stuck}
						<div class={["stuck", { alone: !app.state }]} role="alert">
							<p>{notice}</p>
							<button type="button" class="primary" disabled={trying} onclick={again}>
								Try again<Stroke kind="box" seed={9} />
							</button>
						</div>
					{/if}
					{#if app.state}
						<here.page />
					{/if}
				{/if}
			</main>
			{#if signedIn && app.state}
				<footer>
					{#if app.guest}
						<span class="who">These todos are only in this browser.</span>
						<a class="quiet" href="/login">Sign in</a>
					{:else}
						<span class="who">{app.state.user.handle}</span>
						{#if router.path !== "/settings"}<a class="quiet" href="/settings">Settings</a>{/if}
						<form method="post" action="/auth/logout">
							<button class="quiet">Sign out</button>
						</form>
					{/if}
				</footer>
			{/if}
		</div>
	{/key}
</div>
<Slip />

<style>
	.book {
		display: grid;
		max-width: 680px;
		margin: 0 auto;
	}
	.page {
		grid-area: 1 / 1;
		display: flex;
		flex-direction: column;
		min-width: 0;
		min-height: 100vh;
		min-height: 100dvh;
		padding: calc(22px + env(safe-area-inset-top)) max(20px, env(safe-area-inset-right)) 0
			max(20px, env(safe-area-inset-left));
	}
	main {
		flex: 1;
	}
	.stuck {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 10px 18px;
		margin-bottom: 26px;
	}
	.stuck.alone {
		flex-direction: column;
		align-items: flex-start;
		gap: 18px;
		padding-top: min(18vh, 140px);
	}
	.stuck p {
		flex: 1 1 16em;
		max-width: 28em;
		margin: 0;
	}
	.stuck.alone p {
		flex: none;
	}
	footer {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: flex-end;
		margin: 56px -10px 0;
		padding-bottom: calc(10px + env(safe-area-inset-bottom));
		color: var(--pencil);
		font-size: var(--small);
	}
	.who {
		margin-right: auto;
		padding: 0 10px;
		overflow-wrap: anywhere;
	}
	@media (min-width: 720px) {
		.page {
			padding-top: 72px;
		}
	}
</style>
