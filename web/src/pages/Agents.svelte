<script lang="ts">
	// Tokens for the agents that add todos.
	import { onMount } from "svelte";
	import { flip } from "svelte/animate";
	import Mark from "../components/Mark.svelte";
	import Stroke from "../components/Stroke.svelte";
	import { api, type Token } from "../lib/api";
	import { ago } from "../lib/dates";
	import { arrive, leave, settle } from "../lib/motion";
	import { app, say, signedOut } from "../lib/store.svelte";

	let tokens = $state<Token[] | null>(null);
	let url = $state("");
	let name = $state("");
	let busy = $state(false);
	/** The token just made. Its secret is not kept anywhere else. */
	let made = $state<Token | null>(null);
	let asking = $state<number | null>(null);
	let copied = $state("");

	const today = $derived(app.state?.today ?? "");

	onMount(async () => {
		try {
			const r = await api.tokens();
			tokens = r.tokens;
			url = r.mcp_url;
		} catch (err) {
			if (!signedOut(err)) say("Could not load the tokens.");
		}
	});

	async function create(e: SubmitEvent) {
		e.preventDefault();
		const wanted = name.trim();
		if (!wanted || busy) return;
		busy = true;
		try {
			const t = await api.createToken(wanted);
			made = t;
			tokens = [...(tokens ?? []), { ...t, secret: undefined }];
			name = "";
		} catch (err) {
			if (!signedOut(err)) say(err instanceof Error && err.message ? `Could not make the token: ${err.message}.` : "Could not make the token.");
		}
		busy = false;
	}

	async function remove(t: Token) {
		const was = tokens;
		tokens = (tokens ?? []).filter((x) => x.id !== t.id);
		asking = null;
		if (made?.id === t.id) made = null;
		try {
			await api.removeToken(t.id);
		} catch (err) {
			if (signedOut(err)) return;
			tokens = was;
			say(`Could not remove ${t.name}.`);
		}
	}

	async function copy(what: string, text: string) {
		try {
			await navigator.clipboard.writeText(text);
			copied = what;
			setTimeout(() => copied === what && (copied = ""), 2000);
		} catch {
			say("Could not copy. Select the text and copy it by hand.");
		}
	}
</script>

<a class="back quiet" href="/"><Mark name="back" size={18} />Today</a>
<h1>Agents</h1>
<p class="lede">An agent adds todos to your inbox. Give each one its own token.</p>

{#if tokens}
	<div in:arrive>
		<dl class="where">
			<dt>MCP URL</dt>
			<dd>
				<code>{url}</code>
				<button type="button" class="quiet copy" onclick={() => copy("url", url)}>
					{copied === "url" ? "Copied" : "Copy"}
				</button>
			</dd>
		</dl>

		{#if made?.secret}
			<div class="made" in:arrive out:leave>
				<Stroke kind="box" seed={5} />
				<p>Token for <strong>{made.name}</strong></p>
				<div class="secret">
					<code>{made.secret}</code>
					<button type="button" class="primary" onclick={() => copy("secret", made!.secret!)}>
						{copied === "secret" ? "Copied" : "Copy"}<Stroke kind="box" seed={3} />
					</button>
				</div>
				<p class="once">Copy it now. It is not shown again.</p>
			</div>
		{/if}

		<form class="new" onsubmit={create}>
			<label for="token-name">New token</label>
			<div class="line">
				<input
					id="token-name"
					bind:value={name}
					maxlength="60"
					placeholder="Name, like laptop"
					autocomplete="off"
					autocapitalize="off"
					required
				/>
				<button class="primary" disabled={busy}>Make token<Stroke kind="box" seed={8} /></button>
			</div>
		</form>

		{#if tokens.length}
			<h2>Tokens<Stroke seed={2} /></h2>
			<ul class="tokens">
				{#each tokens as t (t.id)}
					<li animate:flip={settle} in:arrive out:leave>
						<div class="who">
							<span class="name" dir="auto">{t.name}</span>
							<span class="when">made {ago(t.created_at, today)} · {t.last_used_at ? `used ${ago(t.last_used_at, today)}` : "never used"}</span>
						</div>
						{#if asking === t.id}
							<span class="ask">
								Remove?
								<button type="button" class="quiet yes" onclick={() => remove(t)}>Yes</button>
								<button type="button" class="quiet" onclick={() => (asking = null)}>No</button>
							</span>
						{:else}
							<button type="button" class="quiet" aria-label="Remove the token {t.name}" onclick={() => (asking = t.id)}>Remove</button>
						{/if}
					</li>
				{/each}
			</ul>
		{:else}
			<p class="blank">No tokens yet.</p>
		{/if}
	</div>
{/if}

<style>
	.lede {
		margin: 0 0 22px;
		color: var(--pencil);
	}
	.where {
		margin: 0 0 20px;
	}
	dt,
	label,
	.made p {
		color: var(--pencil);
		font-size: var(--small);
	}
	dd {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		margin: 0;
	}
	code {
		min-width: 0;
		font-family: var(--typed);
		font-size: 0.875rem;
		line-height: 1.5;
		overflow-wrap: anywhere;
		user-select: all;
	}
	.copy {
		margin-right: -10px;
	}
	.made {
		position: relative;
		margin: 0 -14px 24px;
		padding: 14px 14px 16px;
	}
	.made p {
		margin: 0;
	}
	.made strong {
		color: var(--ink);
		font-weight: 600;
	}
	.secret {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		margin: 8px 0;
	}
	.made .once {
		color: var(--ink);
	}
	.new {
		margin-bottom: 30px;
	}
	.line {
		display: flex;
		align-items: flex-end;
		gap: 14px;
	}
	.line input {
		flex: 1;
		min-width: 0;
	}
	.tokens {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.tokens li {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		min-height: 56px;
		margin-right: -10px;
		padding-block: 6px;
	}
	.who {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}
	.name {
		overflow-wrap: anywhere;
	}
	.when {
		color: var(--pencil);
		font-size: var(--small);
	}
	.ask {
		display: inline-flex;
		align-items: center;
		flex: none;
		padding-left: 10px;
		font-size: var(--small);
	}
	.yes {
		color: var(--red);
		font-weight: 600;
	}
</style>
