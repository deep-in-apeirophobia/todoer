<script lang="ts">
	// One todo, on any of the lists.
	import { slide } from "svelte/transition";
	import type { Todo } from "../lib/api";
	import { canLink, copy } from "../lib/clip";
	import { due, dueOn } from "../lib/dates";
	import { ms } from "../lib/motion";
	import { app, colorOf, edit, keyOf, remove, setDone, toToday } from "../lib/store.svelte";
	import Check from "./Check.svelte";
	import CopyMenu from "./CopyMenu.svelte";
	import Details from "./Details.svelte";
	import Highlight from "./Highlight.svelte";
	import Mark from "./Mark.svelte";
	import Swipe from "./Swipe.svelte";
	import Writing from "./Writing.svelte";

	interface Props {
		todo: Todo;
		mode: "today" | "inbox" | "past";
		today: string;
		/** Picked up and being carried. */
		lifted?: boolean;
		/** The grip was pressed. */
		ongrab?: (e: PointerEvent) => void;
		/** An arrow key on the grip: move one place up (-1) or down (1). */
		onnudge?: (by: -1 | 1) => void;
	}
	let { todo, mode, today, lifted = false, ongrab, onnudge }: Props = $props();

	const key = $derived(keyOf(todo.id));
	const open = $derived(app.open === key);
	const red = $derived(todo.urgent && !todo.done);
	const when = $derived.by(() => {
		if (!todo.deadline) return null;
		if (mode === "past" || todo.done) return { text: dueOn(todo.deadline, today), late: false, soon: false };
		return due(todo.deadline, today);
	});
	const steps = $derived(todo.subitems.length);
	const stepsDone = $derived(todo.subitems.filter((s) => s.done).length);
	// Open tasks can always be offered to agents.
	const opens = $derived(!todo.done || mode !== "past" || !!(steps || todo.notes || todo.source || todo.added_by || todo.source_url));
	const color = $derived(colorOf(todo.project));
	const kept = $derived(todo.keep && !todo.done);
	const hasMeta = $derived(!!(when || kept || todo.agent_goahead || todo.project || steps || todo.notes || (mode === "inbox" && todo.added_by)));

	let row: HTMLElement;
	/** Brings all of an opened todo into the window. */
	function reveal() {
		const tall = row.offsetHeight > innerHeight - 40;
		row.scrollIntoView({ block: tall ? "start" : "nearest", behavior: ms(1) ? "smooth" : "auto" });
	}

	function toggle() {
		app.open = open ? null : key;
	}
</script>

{#snippet copies()}
	<button type="button" aria-label="Copy with MCP link: {todo.title}" disabled={!canLink(todo)} onclick={() => copy("link", todo)}>
		MCP link
	</button>
	<button type="button" aria-label="Copy as text: {todo.title}" onclick={() => copy("text", todo)}>Text</button>
{/snippet}

{#snippet away()}
	<button type="button" class="away" onclick={() => remove(todo.id)}>{mode === "inbox" ? "Dismiss" : "Delete"}</button>
{/snippet}

<Swipe
	off={open || lifted}
	left={mode === "past" ? undefined : away}
	leftWidth={100}
	right={todo.done ? undefined : copies}
	rightWidth={176}
>
	<div bind:this={row} class={["row", mode, { urgent: todo.urgent, done: todo.done, open, lifted }]}>
		{#if mode !== "inbox"}
			<div class="lead">
				<Check checked={todo.done} seed={key} label={todo.title} onchange={(done) => setDone(todo.id, done)} />
			</div>
		{/if}

		<div class="body">
			{#if open && mode !== "past"}
				<div class="title">
					<Writing
						text={todo.title}
						struck={todo.done}
						underlined={red}
						seed={key}
						editable
						label="Title"
						onsave={(title) => edit(todo.id, { title })}
					/>
				</div>
			{:else if opens}
				<button type="button" class="title" aria-expanded={open} onclick={toggle}>
					{#if todo.urgent}<span class="sr">Urgent: </span>{/if}
					<Writing text={todo.title} struck={todo.done} underlined={red} seed={key} />
				</button>
			{:else}
				<div class="title">
					{#if todo.urgent}<span class="sr">Urgent: </span>{/if}
					<Writing text={todo.title} struck={todo.done} underlined={red} seed={key} />
				</div>
			{/if}
			{#if hasMeta && !open}
				<p class="meta">
					{#if when}<span class={{ late: when.late, soon: when.soon }}>{when.text}</span>{/if}
					{#if kept}<span>until done</span>{/if}
					{#if todo.agent_goahead && !todo.done}<span class="goahead">agent-goahead</span>{/if}
					{#if todo.project}
						<span><span class="project" dir="auto" data-hl={color}>{todo.project}<Highlight {color} seed={key} /></span></span>
					{/if}
					{#if steps}<span>{stepsDone} of {steps}</span>{/if}
					{#if todo.notes && mode !== "inbox"}<span>note</span>{/if}
					{#if mode === "inbox" && todo.added_by}<span>from {todo.added_by}</span>{/if}
					{#if mode === "inbox" && todo.source_url}
						<span>
							<a href={todo.source_url} target="_blank" rel="noreferrer noopener">
								original<Mark name="out" size={14} />
							</a>
						</span>
					{/if}
				</p>
				{#if mode === "inbox" && todo.notes}
					<p class="peek" dir="auto">{todo.notes}</p>
				{/if}
			{/if}
		</div>

		{#if mode !== "past" || !todo.done}
		<div class="side">
			{#if !todo.done}
				<span class="copier"><CopyMenu {todo} /></span>
			{/if}
			{#if mode === "today"}
				{#if open}
					<button type="button" class="tool" aria-label="Close" onclick={toggle}><Mark name="up" /></button>
				{:else}
					<button
						type="button"
						class="tool grip"
						aria-label="Move {todo.title}. Use the up and down arrow keys."
						onpointerdown={ongrab}
						onkeydown={(e) => {
							if (e.key !== "ArrowUp" && e.key !== "ArrowDown") return;
							e.preventDefault();
							onnudge?.(e.key === "ArrowUp" ? -1 : 1);
						}}
					>
						<Mark name="grip" />
					</button>
				{/if}
			{:else}
				<button type="button" class="send" aria-label="Send to today: {todo.title}" onclick={() => toToday(todo.id)}>
					Today<Mark name="arrow" size={18} />
				</button>
				{#if mode === "inbox"}
					<button type="button" class="quiet dismiss" aria-label="Dismiss: {todo.title}" onclick={() => remove(todo.id)}>
						Dismiss
					</button>
				{/if}
			{/if}
		</div>
		{/if}

		{#if open}
			<div class="more" transition:slide={{ duration: ms(220) }} onintroend={reveal}>
				<Details {todo} {mode} projects={app.state?.projects ?? []} onclose={toggle} />
			</div>
		{/if}
	</div>
</Swipe>

<style>
	.row {
		scroll-margin: 16px;
		display: grid;
		grid-template-columns: 44px minmax(0, 1fr) auto;
		align-items: start;
		border-radius: 10px;
		transition:
			transform 0.16s,
			box-shadow 0.16s,
			background-color 0.16s;
	}
	.row.inbox {
		grid-template-columns: minmax(0, 1fr) auto;
	}
	.row.lifted {
		background: var(--paper-up);
		box-shadow: var(--lift);
		transform: scale(1.015) rotate(-0.5deg);
	}
	.urgent .lead {
		color: var(--red);
	}
	.body {
		min-width: 0;
	}
	.title {
		display: block;
		width: 100%;
		min-height: 44px;
		padding: 8px 0 9px;
		text-align: start;
		line-height: 27px;
		border-radius: 6px;
	}
	.urgent .title {
		color: var(--red);
		font-weight: 600;
	}
	.done .title {
		color: var(--pencil);
		font-weight: 400;
		--stroke: var(--ink);
	}
	.done.urgent .title {
		--stroke: var(--red);
	}
	.meta {
		margin: -6px 0 0;
		overflow-wrap: anywhere;
		padding-bottom: 8px;
		color: var(--pencil);
		font-size: var(--small);
		line-height: 22px;
	}
	/* Each piece stays whole when it can. The dot belongs to what it follows,
	   so a new line never starts with one. */
	.meta > * {
		display: inline-block;
		max-width: 100%;
	}
	.meta > :not(:last-child)::after {
		content: "·";
		margin: 0 0.5em;
		color: var(--pencil);
		font-weight: 400;
	}
	/* Room for the highlighter to run a little past the word. */
	.project {
		display: inline-block;
		max-width: 100%;
		padding: 0 5px;
	}
	.meta .late {
		color: var(--red);
		font-weight: 600;
	}
	.meta .goahead,
	.meta .soon {
		color: var(--ink);
	}
	.meta a {
		display: inline-flex;
		align-items: center;
		gap: 2px;
	}
	.peek {
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		overflow: hidden;
		margin: -6px 0 8px;
		color: var(--pencil);
		font-size: var(--small);
		line-height: 22px;
		overflow-wrap: anywhere;
	}
	.side {
		display: flex;
		align-items: center;
	}
	.tool {
		display: grid;
		place-items: center;
		width: 44px;
		height: 44px;
		color: var(--pencil);
		border-radius: 10px;
	}
	.grip {
		cursor: grab;
		touch-action: none;
		opacity: 0.75;
		transition: opacity 0.15s;
	}
	.copier {
		display: inline-flex;
		transition: opacity 0.15s;
	}
	/* On a touch screen these are behind a swipe, and in the open todo. */
	@media (hover: none) {
		.row:not(.open) .copier,
		.row:not(.open) .dismiss {
			display: none;
		}
	}
	@media (hover: hover) {
		.grip,
		.row:not(.open) .copier {
			opacity: 0;
		}
		.row:hover .copier,
		.row .copier:focus-within {
			opacity: 1;
		}
		.row:hover .grip,
		.grip:focus-visible,
		.lifted .grip {
			opacity: 0.85;
		}
	}
	.send {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		min-height: 44px;
		padding: 0 10px;
		font-size: var(--small);
		font-weight: 500;
		border-radius: 10px;
		white-space: nowrap;
	}
	.send :global(.mark) {
		transition: transform 0.18s;
	}
	.send:hover :global(.mark),
	.send:active :global(.mark) {
		transform: translateX(3px);
	}
	.more {
		grid-column: 2 / -1;
		min-width: 0;
	}
	.inbox .more {
		grid-column: 1 / -1;
	}

	/* On a phone the ways out of the inbox and the past go under the text,
	   where a thumb finds them. */
	@media (max-width: 559px) {
		.row.inbox,
		.row.past {
			grid-template-columns: 44px minmax(0, 1fr);
		}
		.row.inbox {
			grid-template-columns: minmax(0, 1fr);
		}
		.inbox .side,
		.past .side {
			grid-column: -2 / -1;
			margin: -8px 0 2px -10px;
		}
	}
</style>
