<script lang="ts">
	// The page the notebook opens on: the date, and the list for it.
	import { onMount, tick } from "svelte";
	import { flip } from "svelte/animate";
	import Mark from "../components/Mark.svelte";
	import Stroke from "../components/Stroke.svelte";
	import TodoRow from "../components/TodoRow.svelte";
	import Writing from "../components/Writing.svelte";
	import type { Todo } from "../lib/api";
	import { dayMonth, weekday } from "../lib/dates";
	import { arrive, leave, ms, settle } from "../lib/motion";
	import { add, app, hold, keyOf, reorder } from "../lib/store.svelte";

	const s = $derived(app.state!);
	const todos = $derived(s.todos);
	const open = $derived(todos.filter((t) => !t.done).length);
	const allDone = $derived(todos.length > 0 && open === 0);

	type Line = { key: number | "new"; todo?: Todo };
	// The line for a new todo is part of the list, so that it moves with it.
	const lines = $derived<Line[]>([...todos.map((todo) => ({ key: keyOf(todo.id), todo })), { key: "new" }]);

	let list: HTMLElement;
	let field = $state<HTMLTextAreaElement>();
	let said = $state("");

	// --- Carrying a todo to another place ---

	let drag = $state<{ key: number; from: number; to: number; dy: number; height: number } | null>(null);
	// Lets the list be read again; it is held still while a row is carried.
	let letGo = () => {};

	function shift(index: number): string | undefined {
		if (!drag) return;
		if (index === drag.from) return `translateY(${drag.dy}px)`;
		if (index > drag.from && index <= drag.to) return `translateY(${-drag.height}px)`;
		if (index < drag.from && index >= drag.to) return `translateY(${drag.height}px)`;
	}

	/** Starts when the grip is pressed, or when the mouse has pulled a row a
	 *  little way: a finger on a row scrolls the page instead. */
	function grab(e: PointerEvent, key: number, now: boolean) {
		if (e.button !== 0 || drag || app.open === key) return;
		const from = todos.findIndex((t) => keyOf(t.id) === key);
		const rows = [...list.querySelectorAll<HTMLElement>(":scope > li[data-key]")];
		const row = rows[from];
		if (!row) return;
		const tops = rows.map((el) => el.offsetTop);
		const heights = rows.map((el) => el.offsetHeight);
		const startY = e.clientY;
		const startScroll = window.scrollY;
		let y = e.clientY;
		let frame = 0;

		const begin = () => {
			letGo = hold();
			drag = { key, from, to: from, dy: 0, height: heights[from] };
			document.documentElement.classList.add("carrying");
			frame = requestAnimationFrame(follow);
		};
		const place = () => {
			if (!drag) return;
			const last = rows.length - 1;
			const dy = Math.max(
				-tops[from] - 8,
				Math.min(tops[last] + heights[last] - tops[from] - heights[from] + 8, y - startY + window.scrollY - startScroll),
			);
			const middle = tops[from] + heights[from] / 2 + dy;
			let to = 0;
			for (let i = 0; i < rows.length; i++) {
				if (i !== from && middle > tops[i] + heights[i] / 2) to++;
			}
			drag.dy = dy;
			drag.to = to;
		};
		const follow = () => {
			// Near the top or bottom of the window the page scrolls along.
			const edge = 72;
			if (y < edge) window.scrollBy(0, -Math.ceil((edge - y) / 6));
			else if (y > innerHeight - edge) window.scrollBy(0, Math.ceil((y - (innerHeight - edge)) / 6));
			place();
			frame = requestAnimationFrame(follow);
		};
		const move = (ev: PointerEvent) => {
			if (ev.pointerId !== e.pointerId) return;
			y = ev.clientY;
			if (!drag) {
				if (Math.abs(y - startY) < 5) return;
				begin();
			}
			place();
		};
		const end = (ev: PointerEvent) => {
			if (ev.pointerId !== e.pointerId) return;
			removeEventListener("pointermove", move);
			removeEventListener("pointerup", end);
			removeEventListener("pointercancel", end);
			cancelAnimationFrame(frame);
			const d = drag;
			if (!d) return;
			document.documentElement.classList.remove("carrying");
			// The row was dragged, not clicked: it must not open.
			addEventListener("click", stop, { capture: true, once: true });
			setTimeout(() => removeEventListener("click", stop, true));
			drag = null;
			if (ev.type === "pointerup" && d.to !== d.from) {
				const ids = todos.map((t) => t.id);
				ids.splice(d.to, 0, ...ids.splice(d.from, 1));
				reorder(ids);
				said = `Moved to place ${d.to + 1} of ${ids.length}.`;
			} else {
				row.animate([{ transform: `translateY(${d.dy}px)` }, { transform: "none" }], {
					duration: ms(180),
					easing: "ease-out",
				});
			}
			letGo();
		};
		const stop = (c: Event) => {
			c.stopPropagation();
			c.preventDefault();
		};

		addEventListener("pointermove", move);
		addEventListener("pointerup", end);
		addEventListener("pointercancel", end);
		if (now) {
			e.preventDefault();
			begin();
		}
	}

	function rowDown(e: PointerEvent, key: number) {
		if (e.pointerType !== "mouse") return;
		if ((e.target as Element).closest("textarea, input, a, [role=checkbox], .tool, .copier, .more")) return;
		grab(e, key, false);
	}

	async function nudge(key: number, by: -1 | 1) {
		const ids = todos.map((t) => t.id);
		const from = todos.findIndex((t) => keyOf(t.id) === key);
		const to = from + by;
		if (to < 0 || to >= ids.length) return;
		ids.splice(to, 0, ...ids.splice(from, 1));
		reorder(ids);
		said = `Moved to place ${to + 1} of ${ids.length}.`;
		await tick();
		// Moving a row in the page drops the focus: pick it up again.
		list.querySelector<HTMLElement>(`li[data-key="${key}"] .grip`)?.focus();
	}

	// While a todo is open, the line for a new one gives way: it does not lie
	// over the open todo, and does not catch what is typed.
	const editing = $derived(todos.some((t) => keyOf(t.id) === app.open));

	// Typing anywhere on the page writes a new todo.
	function onkeydown(e: KeyboardEvent) {
		if (editing) return;
		if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || e.key.length !== 1 || e.key === " ") return;
		const at = document.activeElement;
		if (at && at !== document.body && at.matches("input, textarea, select, button, a, [contenteditable]")) return;
		field?.focus();
	}

	onMount(() => () => {
		document.documentElement.classList.remove("carrying");
		letGo();
	});
</script>

<svelte:window {onkeydown} />

<header class="top">
	<h1>
		<span class="weekday">{weekday(s.today)}<Stroke seed={Number(s.today.slice(8))} draw /></span>
		<span class="date">{dayMonth(s.today, s.today)}</span>
	</h1>
	{#if app.guest}
		<nav aria-label="Account">
			<a href="/login" class="quiet">Sign in</a>
		</nav>
	{:else}
		<nav aria-label="Other lists">
			<a href="/inbox" class="quiet" aria-label={s.counts.inbox > 0 ? `Inbox, ${s.counts.inbox} waiting` : "Inbox"}>
				Inbox
				{#if s.counts.inbox > 0}
					<span class="count">{s.counts.inbox}<Stroke kind="ring" seed={s.counts.inbox} /></span>
				{/if}
			</a>
			<a
				href="/past"
				class="quiet"
				aria-label={s.counts.leftover > 0 ? `Past days, ${s.counts.leftover} left unfinished` : "Past days"}
			>
				Past
				{#if s.counts.leftover > 0}<span class="left">{s.counts.leftover} left</span>{/if}
			</a>
		</nav>
	{/if}
</header>

{#if todos.length === 0}
	<p class="blank" in:arrive>
		Nothing for today yet.
		{#if s.counts.inbox > 0}
			<a href="/inbox">{s.counts.inbox} waiting in the inbox.</a>
		{/if}
	</p>
{/if}

<ol class={["list", { sorting: !!drag }]} bind:this={list}>
	{#each lines as line, i (line.key)}
		<li
			data-key={line.todo ? line.key : undefined}
			class={{ new: !line.todo, stays: !line.todo && !editing, carried: drag?.key === line.key }}
			style:transform={line.todo ? shift(i) : undefined}
			animate:flip={settle}
			in:arrive
			out:leave={{ y: -4 }}
			onpointerdown={line.todo ? (e) => rowDown(e, line.key as number) : undefined}
		>
			{#if line.todo}
				<TodoRow
					todo={line.todo}
					mode="today"
					today={s.today}
					lifted={drag?.key === line.key}
					ongrab={(e) => grab(e, line.key as number, true)}
					onnudge={(by) => nudge(line.key as number, by)}
				/>
			{:else}
				<div class="add">
					<span class="plus"><Mark name="plus" /></span>
					<div class="line">
						<Writing text="" fresh editable bind:field placeholder="Add a todo" label="Add a todo" onsave={add} />
					</div>
				</div>
			{/if}
		</li>
	{/each}
</ol>

{#if allDone}
	<p class="all-done" in:arrive={{ delay: 350 }}>
		<Mark name="star" size={26} draw />
		All done for today.
	</p>
{/if}

<p class="sr" aria-live="polite">{said}</p>

<style>
	.top {
		display: flex;
		align-items: flex-start;
		justify-content: space-between;
		gap: 12px;
		margin-bottom: 22px;
	}
	h1 {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		margin: 0;
		font-weight: 500;
	}
	.weekday {
		position: relative;
		font-size: clamp(2.1rem, 9.6vw, 3rem);
		line-height: 1.15;
		letter-spacing: -0.01em;
	}
	.date {
		margin-top: 10px;
		color: var(--pencil);
		font-size: 1.0625rem;
		font-weight: 400;
		line-height: 1.3;
	}
	nav {
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		margin: 2px -10px 0 0;
	}
	nav a {
		display: inline-flex;
		align-items: center;
		gap: 9px;
		white-space: nowrap;
	}
	.count {
		position: relative;
		display: inline-grid;
		place-items: center;
		min-width: 1.3em;
		color: var(--ink);
		font-weight: 600;
		line-height: 1.35;
	}
	.left {
		color: var(--ink);
	}
	.left::before {
		content: "· ";
		color: var(--pencil);
	}
	.blank {
		margin: 6px 0 2px;
		color: var(--pencil);
	}
	.list {
		/* Rows measure their place from here when one is carried. */
		position: relative;
		margin: 0 -8px 0 -12px;
		padding: 0;
		list-style: none;
	}
	li {
		position: relative;
		border-radius: 10px;
	}
	.sorting li:not(.carried) {
		transition: transform 0.2s cubic-bezier(0.2, 0.7, 0.3, 1);
	}
	li.carried {
		z-index: 2;
	}
	li.new {
		padding-bottom: env(safe-area-inset-bottom);
	}
	li.stays {
		position: sticky;
		bottom: 0;
		z-index: 1;
		background: var(--paper);
	}
	/* The list fades under the line for a new todo when it is long. */
	li.stays::before {
		content: "";
		position: absolute;
		inset: -18px 0 100% 0;
		background: linear-gradient(to top, var(--paper), transparent);
		pointer-events: none;
	}
	.add {
		display: grid;
		grid-template-columns: 44px minmax(0, 1fr);
		align-items: start;
		padding-right: 8px;
	}
	.line {
		padding: 8px 0 9px;
		line-height: 27px;
		border-bottom: 1.5px solid var(--rule);
		transition: border-color 0.15s;
	}
	.add:focus-within .line {
		border-bottom-color: var(--ink);
	}
	.plus {
		display: grid;
		place-items: center;
		width: 44px;
		height: 44px;
		color: var(--pencil);
	}
	.all-done {
		display: flex;
		align-items: center;
		gap: 10px;
		margin: 26px 0 0;
		font-weight: 500;
	}
	.all-done :global(.mark) {
		margin-top: -4px;
	}
	@media (min-width: 560px) {
		nav {
			flex-direction: row;
			gap: 8px;
		}
	}
</style>
