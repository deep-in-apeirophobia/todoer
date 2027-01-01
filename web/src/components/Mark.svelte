<script lang="ts" module>
	// The few signs the notebook uses, each drawn once by hand on a 20 by 20 grid.
	const marks = {
		search: ["M15 8.6C15.2 17 2 17 2.2 8.4 2.4 0 15.1 0 15 8.6", "M13.2 13.2 18.3 18.1"],
		arrow: ["M2.6 10.6C7.4 9.7 12.6 10.7 18.4 9.9", "M13.4 4.9C15.4 6.7 17 8.3 18.9 9.9 16.8 11.6 15.2 13.4 13.9 15.5"],
		back: ["M17.4 10.4C12.6 9.6 7.4 10.6 1.6 9.9", "M6.6 4.9C4.6 6.7 3 8.3 1.1 9.9 3.2 11.6 4.8 13.4 6.1 15.5"],
		out: ["M5.2 15C8.4 11.7 11.7 8.5 15.2 5.1", "M8.4 4.7C10.8 5 13 4.8 15.4 4.9 15.2 7.3 15.5 9.5 15.2 11.8"],
		cross: ["M4.6 4.3C8.1 8.1 11.5 11.6 15.7 15.5", "M15.5 4.7C11.6 8.2 8.3 11.8 4.5 15.3"],
		copy: [
			"M7.2 6.9C10.4 6.6 13.6 7.1 17 6.8 17.3 10.3 16.8 13.8 17.1 17.3 13.8 17.5 10.5 17 7.1 17.4 6.9 13.9 7.4 10.4 7.2 6.9",
			"M4.3 13.1C2.7 13.3 2.8 12.6 2.9 11.2 2.7 8.4 3.1 5.7 2.9 2.9 5.9 2.6 8.8 3.1 11.7 2.8 13.1 2.7 13.2 3.2 13.1 4.2",
		],
		grip: ["M3.6 7.5C7.8 6.9 12 7.8 16.3 7.1", "M3.8 12.9C8 12.3 12.1 13.2 16.5 12.5"],
		plus: ["M10 3.8C10.3 7.9 9.8 12 10.2 16.3", "M3.7 10.2C7.9 9.7 12.2 10.4 16.3 9.8"],
		down: [
			"M10 2.9C10.3 6.2 9.8 9.3 10.1 12.6",
			"M5.7 8.4C7.2 9.9 8.6 11.3 10.1 12.9 11.6 11.4 13.1 9.9 14.6 8.2",
			"M3.7 16.8C7.9 16.3 12.2 17 16.4 16.5",
		],
		up: ["M3.8 12.9C6.1 10.6 8.1 8.6 10.1 6.5 12 8.6 14 10.7 16.3 12.9"],
		bang: ["M10 2.6C10.4 6 9.8 9.3 10.1 12.4", "M10 16.5 10.1 16.8"],
		star: ["M10.1 1.8C11.6 6.9 13.2 12.2 15 17.6 10.6 14.4 6.4 11.2 1.9 7.9 7.2 7.6 12.6 7.7 18.2 7.4 13.8 10.9 9.4 14.2 5 17.9 6.6 12.6 8.4 7.2 10.1 1.8"],
	};
	export type MarkName = keyof typeof marks;
</script>

<script lang="ts">
	let { name, size = 20, draw = false }: { name: MarkName; size?: number; draw?: boolean } = $props();
</script>

<svg class={["mark", { draw }]} viewBox="0 0 20 20" width={size} height={size} aria-hidden="true">
	{#each marks[name] as d, i (i)}
		<path {d} pathLength="1" style:--i={i} />
	{/each}
</svg>

<style>
	.mark {
		flex: none;
		overflow: visible;
	}
	path {
		fill: none;
		stroke: currentColor;
		stroke-width: 1.6;
		stroke-linecap: round;
		stroke-linejoin: round;
	}
	.draw path {
		stroke-dasharray: 1 2;
		stroke-dashoffset: 1.02;
		animation: mark 0.7s cubic-bezier(0.3, 0.1, 0.3, 1) calc(0.15s + var(--i) * 0.3s) forwards;
	}
	@keyframes mark {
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
