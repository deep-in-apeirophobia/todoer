<script lang="ts">
	// The days that are over, newest first.
	import { onMount } from "svelte";
	import { flip } from "svelte/animate";
	import Mark from "../components/Mark.svelte";
	import Search from "../components/Search.svelte";
	import Stroke from "../components/Stroke.svelte";
	import TodoRow from "../components/TodoRow.svelte";
	import type { Todo } from "../lib/api";
	import { pastDay } from "../lib/dates";
	import { arrive, leave, settle } from "../lib/motion";
	import { app, keyOf, older, pastPage, searchPast, touch, wasSent } from "../lib/store.svelte";

	onMount(() => {
		touch();
		return () => searchPast("");
	});

	let query = $state("");
	const page = $derived(pastPage());
	function search(value: string) {
		query = value;
		searchPast(value.trim());
	}

	const today = $derived(app.state?.today ?? "");

	type Line = { key: string | number; name?: string; date?: string; done?: number; count?: number; todo?: Todo };
	const lines = $derived.by(() => {
		const out: Line[] = [];
		for (const d of page.days ?? []) {
			out.push({
				key: d.day,
				...pastDay(d.day, today),
				count: d.todos.length,
				done: d.todos.filter((t) => t.done).length,
			});
			for (const todo of d.todos) out.push({ key: keyOf(todo.id), todo });
		}
		return out;
	});

	let loading = $state(false);
	async function more() {
		loading = true;
		await older();
		loading = false;
	}
</script>

<a class="back quiet" href="/"><Mark name="back" size={18} />Today</a>
<h1>Past days</h1>

<Search label="Search past days" bind:query={() => query, search} />

{#if page.waiting}
	<p class="blank" role="status">{app.down ? "Only saved days are available." : "Searching all past days…"}</p>
{:else if page.days?.length === 0}
	{#if page.query}
		<p class="blank" role="status">No matching tasks.</p>
	{:else}
		<p class="blank" in:arrive={{ delay: 150 }}>No past days yet. Today moves here when it is over.</p>
	{/if}
{/if}
{#if page.days && app.state}
	<ul class="list">
		{#each lines as line (line.key)}
			<li
				class={{ head: !line.todo }}
				animate:flip={settle}
				in:arrive
				out:leave={{ x: line.todo && wasSent(line.key as number) ? 36 : 0 }}
			>
				{#if line.todo}
					<TodoRow todo={line.todo} mode="past" {today} />
				{:else}
					<h2>
						{line.name}<span class="n">{line.date}</span>
						<span class="n tally">{line.done === line.count ? "all done" : `${line.done} of ${line.count} done`}</span>
						<Stroke seed={line.count} />
					</h2>
				{/if}
			</li>
		{/each}
	</ul>
	{#if !page.waiting && !page.end && page.days.length > 0}
		<button type="button" class="quiet older" disabled={loading} onclick={more}>
			{loading ? "Loading" : page.query ? "Show older matches" : "Show older days"}
		</button>
	{/if}
{/if}

<style>
	.list {
		margin: 0 0 0 -12px;
		padding: 0;
		list-style: none;
	}
	li {
		position: relative;
	}
	li.head {
		margin: 22px 0 0 12px;
	}
	li.head:first-child {
		margin-top: 4px;
	}
	h2 {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 0 0.7em;
	}
	.tally {
		margin-left: auto;
	}
	.older {
		margin: 18px 0 0 -10px;
	}
</style>
