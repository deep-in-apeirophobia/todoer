<script lang="ts">
	// A highlighter over a project's name, as wide as the name. It goes in an
	// element that has data-hl, which gives it its color (app.css). A project
	// the server gave no color has none.
	import { untrack } from "svelte";
	import { seeded, swipe } from "../lib/sketch";

	let { color, seed = 1 }: { color: number | undefined; seed?: number } = $props();

	let w = $state(0);
	let h = $state(0);
	const d = $derived(w && h ? swipe(seeded(seed), w, h) : "");

	// A color that arrives while the name is on the page is pulled across it.
	// One that was there from the start just is.
	let had = untrack(() => color !== undefined);
	let draw = $state(false);
	$effect.pre(() => {
		const has = color !== undefined;
		if (has && !had) draw = true;
		had = has;
	});
</script>

{#if color !== undefined}
	<span class={["hl", { draw }]} bind:clientWidth={w} bind:clientHeight={h} aria-hidden="true">
		{#if d}
			<svg><path {d} /></svg>
		{/if}
	</span>
{/if}

<style>
	.hl {
		position: absolute;
		inset: 0 0 -1px;
		z-index: -1;
		color: var(--hl);
		pointer-events: none;
	}
	svg {
		display: block;
		width: 100%;
		height: 100%;
		overflow: visible;
	}
	path {
		fill: currentColor;
		stroke: currentColor;
		stroke-width: 1.5;
		stroke-linejoin: round;
	}
	.draw {
		transform-origin: 0 50%;
		animation: swipe 0.32s cubic-bezier(0.3, 0.1, 0.3, 1) both;
	}
	@keyframes swipe {
		from {
			transform: scaleX(0);
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.draw {
			animation: none;
		}
	}
	/* Where the system picks the colors, the name is enough. */
	@media (forced-colors: active) {
		.hl {
			display: none;
		}
	}
</style>
