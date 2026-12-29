<script lang="ts">
	// A slip of paper stuck to the page: what just happened, and a way back.
	import { cubicOut } from "svelte/easing";
	import { ms } from "../lib/motion";
	import { app, dismiss } from "../lib/store.svelte";

	const stick = (_: Element, { out = false } = {}) => ({
		duration: ms(out ? 160 : 260),
		easing: cubicOut,
		css: (t: number, u: number) => `opacity:${t};transform:translateY(${u * 14}px) rotate(${-1.2 + u * 2}deg)`,
	});
</script>

<div class="place" role="status" aria-live="polite">
	{#if app.toast}
		{#key app.toast.id}
			<div class="slip" in:stick out:stick={{ out: true }}>
				<span>{app.toast.text}</span>
				{#if app.toast.undo}
					<button
						type="button"
						onclick={() => {
							app.toast?.undo?.();
							dismiss();
						}}>Undo</button
					>
				{/if}
			</div>
		{/key}
	{/if}
</div>

<style>
	.place {
		position: fixed;
		inset: auto 0 calc(76px + env(safe-area-inset-bottom)) 0;
		z-index: 10;
		display: grid;
		justify-items: center;
		padding: 0 16px;
		pointer-events: none;
	}
	.slip {
		grid-area: 1 / 1;
		display: flex;
		align-items: center;
		gap: 6px;
		max-width: 100%;
		padding: 5px 8px 5px 16px;
		min-height: 48px;
		background: var(--slip);
		color: var(--slip-ink);
		font-size: var(--small);
		box-shadow: var(--lift);
		border-radius: 2px 3px 2px 14px / 2px 3px 2px 5px;
		transform: rotate(-1.2deg);
		pointer-events: auto;
	}
	span {
		padding-right: 8px;
	}
	button {
		min-width: 44px;
		min-height: 38px;
		padding: 0 10px;
		font-weight: 700;
		text-decoration: underline;
		text-decoration-thickness: 1.5px;
		text-underline-offset: 3px;
		border-radius: 6px;
	}
	button:focus-visible {
		outline-color: var(--slip-ink);
	}
</style>
