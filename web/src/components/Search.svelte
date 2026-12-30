<script lang="ts">
	import type { Snippet } from "svelte";
	import Mark from "./Mark.svelte";

	let { label, query = $bindable(), children }: { label: string; query: string; children?: Snippet } = $props();
</script>

<div class="tools">
	<label>
		<Mark name="search" size={18} />
		<input type="search" aria-label={label} placeholder={label} bind:value={query} maxlength="500" dir="auto" />
	</label>
	{@render children?.()}
</div>

<style>
	.tools, label {
		display: flex;
		align-items: center;
		gap: 8px;
		color: var(--pencil);
	}
	.tools {
		flex-wrap: wrap;
		gap: 4px 20px;
		margin-bottom: 18px;
	}
	label {
		flex: 1 1 10rem;
		min-width: 0;
		border-bottom: 1.5px solid var(--rule);
	}
	label:focus-within {
		border-color: var(--ink);
		color: var(--ink);
	}
	input {
		width: 100%;
		min-width: 0;
		height: 44px;
		padding: 0;
		border: none;
		background: none;
		color: var(--ink);
		font: 1rem var(--hand);
		outline: none;
	}
</style>
