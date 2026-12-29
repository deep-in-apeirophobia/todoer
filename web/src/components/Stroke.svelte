<script lang="ts">
	// A line under something, or a ring around it, as wide as what it marks.
	import { box, line, ring, seeded } from "../lib/sketch";

	interface Props {
		kind?: "under" | "ring" | "box";
		seed?: number;
		draw?: boolean;
	}
	let { kind = "under", seed = 1, draw = false }: Props = $props();

	let w = $state(0);
	let h = $state(0);
	const d = $derived.by(() => {
		if (!w || !h) return "";
		const r = seeded(seed);
		if (kind === "ring") return ring(r, w / 2, h / 2, w / 2, h / 2);
		if (kind === "box") return box(r, 1.5, 2, w - 3, h - 4, 1.1);
		return line(r, 1, h - 2 + r(), w + 2, h - 3.5 - r() * 1.5, 0.9);
	});
</script>

<span class={["stroke", kind, { draw }]} bind:clientWidth={w} bind:clientHeight={h} aria-hidden="true">
	{#if d}
		<svg><path {d} pathLength="1" /></svg>
	{/if}
</span>

<style>
	.stroke {
		position: absolute;
		pointer-events: none;
	}
	.under {
		inset: auto 0 -5px 0;
		height: 8px;
	}
	.ring {
		inset: -1px -5px;
	}
	.box {
		inset: 0;
	}
	svg {
		display: block;
		width: 100%;
		height: 100%;
		overflow: visible;
	}
	path {
		fill: none;
		stroke: currentColor;
		stroke-width: 1.6;
		stroke-linecap: round;
	}
	.draw path {
		stroke-dasharray: 1 2;
		stroke-dashoffset: 1.02;
		animation: stroke 0.5s cubic-bezier(0.3, 0.1, 0.3, 1) 0.2s forwards;
	}
	@keyframes stroke {
		to {
			stroke-dashoffset: 0;
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.draw path {
			animation: none;
			stroke-dasharray: none;
		}
	}
</style>
