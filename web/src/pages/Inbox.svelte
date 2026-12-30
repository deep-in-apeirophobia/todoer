<script lang="ts">
	import { onMount } from "svelte";
	import { flip } from "svelte/animate";
	import Mark from "../components/Mark.svelte";
	import Search from "../components/Search.svelte";
	import Stroke from "../components/Stroke.svelte";
	import TodoRow from "../components/TodoRow.svelte";
	import type { Todo } from "../lib/api";
	import { dayMonth } from "../lib/dates";
	import { inboxGroups, type InboxSort } from "../lib/lists";
	import { arrive, leave, settle } from "../lib/motion";
	import { app, keyOf, touch, wasSent } from "../lib/store.svelte";

	onMount(touch);

	let query = $state("");
	let sort = $state<InboxSort>("source");

	function heading(key: string) {
		if (sort === "project") return key || "No project";
		if (sort === "deadline") return key ? dayMonth(key, app.state?.today ?? "") : "No due date";
		return key ? key[0].toUpperCase() + key.slice(1) : "Other";
	}

	type Line = { key: string; heading: string; count: number } | { key: number; todo: Todo };
	// Keep headings and tasks in one list so rows can move between groups.
	const lines = $derived.by(() => {
		const out: Line[] = [];
		for (const [key, todos] of inboxGroups(app.inbox ?? [], sort, query)) {
			out.push({ key: sort + ":" + key, heading: heading(key), count: todos.length });
			for (const todo of todos) out.push({ key: keyOf(todo.id), todo });
		}
		return out;
	});
</script>

<a class="back quiet" href="/"><Mark name="back" size={18} />Today</a>
<h1>Inbox</h1>

{#if app.inbox && app.state}
	<Search label="Search inbox" bind:query>
		<label class="sort">
			Sort by
			<select bind:value={sort}>
				<option value="source">Source</option>
				<option value="project">Project</option>
				<option value="deadline">Due date</option>
			</select>
		</label>
	</Search>
	{#if app.inbox.length === 0}
		<p class="blank" in:arrive={{ delay: 150 }}>Nothing waiting. What your agents send lands here.</p>
	{:else if !lines.length}
		<p class="blank" role="status">No matching tasks.</p>
	{/if}
	<ul class="list">
		{#each lines as line (line.key)}
			<li
				class={{ head: "heading" in line }}
				animate:flip={settle}
				in:arrive
				out:leave={{ x: "todo" in line && wasSent(line.key) ? 36 : 0, y: "todo" in line ? 0 : -4 }}
			>
				{#if "todo" in line}
					<TodoRow todo={line.todo} mode="inbox" today={app.state.today} />
				{:else}
					<h2><bdi>{line.heading}</bdi><span class="n">{line.count}</span><Stroke seed={line.count} /></h2>
				{/if}
			</li>
		{/each}
	</ul>
{/if}

<style>
	.sort {
		display: flex;
		align-items: center;
		gap: 6px;
		font-size: var(--small);
	}
	select {
		min-height: 44px;
		border: none;
		background: var(--paper);
		font: inherit;
		color: var(--ink);
		cursor: pointer;
	}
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
