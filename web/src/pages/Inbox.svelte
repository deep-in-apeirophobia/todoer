<script lang="ts">
	// What agents sent, by where it came from.
	import { onMount } from "svelte";
	import { flip } from "svelte/animate";
	import Mark from "../components/Mark.svelte";
	import Stroke from "../components/Stroke.svelte";
	import TodoRow from "../components/TodoRow.svelte";
	import type { Todo } from "../lib/api";
	import { arrive, leave, settle } from "../lib/motion";
	import { app, keyOf, touch, wasSent } from "../lib/store.svelte";

	onMount(touch);

	type Line = { key: string | number; source?: string; count?: number; todo?: Todo };
	// One list, headings included, so that everything below a todo that
	// leaves moves up together.
	const lines = $derived.by(() => {
		const by = new Map<string, Todo[]>();
		for (const t of app.inbox ?? []) by.set(t.source, [...(by.get(t.source) ?? []), t]);
		const out: Line[] = [];
		for (const [source, todos] of by) {
			out.push({ key: "from " + source, source, count: todos.length });
			for (const todo of todos) out.push({ key: keyOf(todo.id), todo });
		}
		return out;
	});

	const name = (source: string) => (source ? source[0].toUpperCase() + source.slice(1) : "Other");
</script>

<a class="back quiet" href="/"><Mark name="back" size={18} />Today</a>
<h1>Inbox</h1>

{#if app.inbox && app.state}
	{#if app.inbox.length === 0}
		<p class="blank" in:arrive={{ delay: 150 }}>Nothing waiting. What your agents send lands here.</p>
	{/if}
	<ul class="list">
		{#each lines as line (line.key)}
			<li
				class={{ head: !line.todo }}
				animate:flip={settle}
				in:arrive
				out:leave={{ x: line.todo && wasSent(line.key as number) ? 36 : 0, y: line.todo ? 0 : -4 }}
			>
				{#if line.todo}
					<TodoRow todo={line.todo} mode="inbox" today={app.state.today} />
				{:else}
					<h2>{name(line.source!)}<span class="n">{line.count}</span><Stroke seed={line.count} /></h2>
				{/if}
			</li>
		{/each}
	</ul>
{/if}

<style>
	.list {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	li {
		position: relative;
	}
	li.head {
		margin-top: 22px;
	}
	li.head:first-child {
		margin-top: 4px;
	}
	li:not(.head) + li:not(.head) {
		margin-top: 2px;
	}
	.n {
		margin-left: 0.6em;
	}
</style>
