<script lang="ts">
	// Copies a todo, or one of its steps, to paste to an agent.
	import type { Subitem, Todo } from "../lib/api";
	import { asLink, asText } from "../lib/copy";
	import { say } from "../lib/store.svelte";
	import Mark from "./Mark.svelte";

	let { todo, step, size = 20 }: { todo: Todo; step?: Subitem; size?: number } = $props();

	const uid = $props.id();
	let button: HTMLButtonElement;
	let menu: HTMLElement;
	let open = $state(false);
	// The server has yet to give what was just typed its ID.
	const unsaved = $derived(todo.id < 0 || (step?.id ?? 0) < 0);

	/** Under the button, or over it where there is no room. */
	function place() {
		const at = button.getBoundingClientRect();
		const below = at.bottom + menu.offsetHeight + 8 < innerHeight;
		menu.style.top = `${below ? at.bottom : Math.max(8, at.top - menu.offsetHeight)}px`;
		menu.style.left = `${Math.max(8, Math.min(at.right - menu.offsetWidth, innerWidth - menu.offsetWidth - 8))}px`;
	}

	function ontoggle(e: ToggleEvent) {
		open = e.newState === "open";
		if (!open) return;
		place();
		menu.querySelector<HTMLElement>("button:enabled")?.focus({ preventScroll: true });
	}

	function onkeydown(e: KeyboardEvent) {
		if (!open || e.key !== "Escape") return;
		// Only the menu goes away, not the open todo around it.
		e.preventDefault();
		menu.hidePopover();
	}

	async function copy(text: string, said: string) {
		menu.hidePopover();
		try {
			await navigator.clipboard.writeText(text);
			say(said);
		} catch {
			say("Could not copy.");
		}
	}
</script>

<svelte:window onscroll={() => open && menu.hidePopover()} onresize={() => open && menu.hidePopover()} />

<!-- svelte-ignore a11y_no_static_element_interactions -->
<span class={["copy", { open }]} {onkeydown}>
	<button
		bind:this={button}
		type="button"
		class="trigger"
		popovertarget="{uid}-menu"
		aria-label="Copy for an agent: {step?.title ?? todo.title}"
		title="Copy for an agent"
	>
		<Mark name="copy" {size} />
	</button>
	<div bind:this={menu} id="{uid}-menu" popover="auto" role="group" aria-label="Copy for an agent" {ontoggle}>
		<button
			type="button"
			disabled={unsaved}
			onclick={() => copy(asLink(todo, `${location.origin}/mcp`, step), "Copied with the MCP link.")}
		>
			Copy with MCP link
		</button>
		<button type="button" onclick={() => copy(asText(todo, step), "Copied as text.")}>Copy as text</button>
	</div>
</span>

<style>
	.copy {
		display: inline-flex;
	}
	.trigger {
		display: grid;
		place-items: center;
		width: var(--copy-width, 44px);
		height: var(--copy-height, 44px);
		color: var(--pencil);
		border-radius: 10px;
	}
	.trigger:hover,
	.open .trigger {
		color: var(--ink);
	}
	[popover] {
		position: fixed;
		inset: auto;
		margin: 0;
		padding: 4px;
		border: 1.5px solid var(--rule);
		border-radius: 10px;
		background: var(--paper-up);
		color: var(--ink);
		box-shadow: var(--lift);
		font-size: var(--small);
		font-weight: 400;
	}
	[popover] button {
		display: block;
		width: 100%;
		min-height: 44px;
		padding: 0 12px;
		border-radius: 7px;
		text-align: start;
		white-space: nowrap;
	}
	[popover] button:hover:enabled {
		background: color-mix(in srgb, var(--ink) 9%, transparent);
	}
	[popover] button:focus-visible {
		outline-offset: -2px;
	}
	[popover] button:disabled {
		opacity: 0.55;
	}
</style>
