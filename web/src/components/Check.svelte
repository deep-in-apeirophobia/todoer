<script lang="ts">
	// A box drawn by hand and the tick that goes in it.
	import type { Snippet } from "svelte";
	import { box, seeded, tick } from "../lib/sketch";

	interface Props {
		checked: boolean;
		label: string;
		seed?: number;
		small?: boolean;
		onchange?: (checked: boolean) => void;
		/** Words shown beside the box, as part of the button. */
		children?: Snippet;
	}
	let { checked, label, seed = 1, small = false, onchange, children }: Props = $props();

	const size = $derived(small ? 15 : 19);
	const outline = $derived(box(seeded(seed), 1.5, 2.5, size, size, small ? 0.6 : 0.8));
	const mark = $derived(tick(seeded(seed + 11), size + 3));
	// The tick draws itself only when it has just been made.
	let drawn = $state(false);
</script>

<button
	type="button"
	role="checkbox"
	aria-checked={checked}
	aria-label={label}
	class={["check", { small, drawn, worded: !!children }]}
	disabled={!onchange}
	onclick={() => {
		drawn = !checked;
		onchange?.(!checked);
	}}
>
	<svg viewBox="0 0 {size + 6} {size + 5}" width={size + 6} height={size + 5} aria-hidden="true">
		<path d={outline} class="box" />
		{#if checked}
			<path d={mark} class="tick" pathLength="1" />
		{/if}
	</svg>
	{@render children?.()}
</button>

<style>
	.check {
		display: grid;
		place-items: center;
		width: 44px;
		height: 44px;
		color: inherit;
		border-radius: 10px;
	}
	.check.small {
		width: 40px;
	}
	.check.worded {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		width: auto;
		padding-inline: 12px 8px;
	}
	.check:disabled {
		cursor: default;
	}
	svg {
		overflow: visible;
		transition: transform 0.15s;
	}
	.check:active:not(:disabled) svg {
		transform: scale(0.9);
	}
	path {
		fill: none;
		stroke: currentColor;
		stroke-linecap: round;
		stroke-linejoin: round;
	}
	.box {
		stroke-width: 1.5;
	}
	.small .box {
		stroke-width: 1.3;
	}
	.tick {
		stroke-width: 2.1;
	}
	.small .tick {
		stroke-width: 1.8;
	}
	.drawn .tick {
		stroke-dasharray: 1 2;
		stroke-dashoffset: 1.02;
		animation: tick 0.22s cubic-bezier(0.3, 0.1, 0.3, 1) forwards;
	}
	@keyframes tick {
		to {
			stroke-dashoffset: 0;
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.drawn .tick {
			animation: none;
			stroke-dasharray: none;
		}
	}
</style>
