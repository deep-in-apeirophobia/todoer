<script lang="ts" module>
	/** The one row whose buttons are showing. */
	const shown = $state({ row: "" });
</script>

<script lang="ts">
	// A row that a finger can pull aside, to reach the buttons past its ends.
	// The same things can be done without it: in the open todo.
	import type { Snippet } from "svelte";

	interface Props {
		children: Snippet;
		/** Buttons past the left end, which a swipe to the right brings in. */
		left?: Snippet;
		/** Buttons past the right end. */
		right?: Snippet;
		leftWidth?: number;
		rightWidth?: number;
		/** Stays put. */
		off?: boolean;
	}
	let { children, left, right, leftWidth = 0, rightWidth = 0, off = false }: Props = $props();

	const uid = $props.id();
	// A swipe that starts this close to the side of the screen is the phone's
	// own, for going back.
	const EDGE = 24;
	/** How far a finger goes before it is clear where it is going. */
	const SLOP = 10;

	let box: HTMLElement;
	/** The buttons are only built for those who touch. */
	let touched = $state(false);
	/** Where the finger has the row, while it does. */
	let pulled = $state<number | null>(null);
	/** Where it rests: 0, or as far aside as the buttons are wide. */
	let rest = $state(0);

	const isShown = $derived(shown.row === uid && !off);
	const x = $derived(off ? 0 : (pulled ?? (isShown ? rest : 0)));

	function close() {
		if (shown.row === uid) shown.row = "";
	}

	function onpointerdown(e: PointerEvent) {
		if (e.pointerType !== "touch" || !e.isPrimary || off || pulled !== null) return;
		if (e.clientX < EDGE || e.clientX > innerWidth - EDGE) return;
		if ((e.target as Element).closest(".grip")) return;
		touched = true;
		const from = isShown ? rest : 0;
		// An open row closes before it opens the other way.
		const most = from < 0 || !left ? 0 : leftWidth;
		const least = from > 0 || !right ? 0 : -rightWidth;
		let start = e.clientX;
		let last = { x: e.clientX, at: e.timeStamp };
		let speed = 0;

		const move = (ev: PointerEvent) => {
			if (ev.pointerId !== e.pointerId) return;
			if (pulled === null) {
				const dx = ev.clientX - e.clientX;
				const dy = ev.clientY - e.clientY;
				if (Math.abs(dy) > SLOP && Math.abs(dy) >= Math.abs(dx)) return stop();
				if (Math.abs(dx) < SLOP) return;
				start = ev.clientX;
				shown.row = uid;
				rest = from;
			}
			const to = from + ev.clientX - start;
			// Past the buttons it gives a little.
			pulled = to > most ? most + (most && (to - most) / 5) : to < least ? least + (least && (to - least) / 5) : to;
			if (ev.timeStamp > last.at) speed = 0.4 * speed + (0.6 * (ev.clientX - last.x)) / (ev.timeStamp - last.at);
			last = { x: ev.clientX, at: ev.timeStamp };
		};
		const stop = () => {
			removeEventListener("pointermove", move);
			removeEventListener("pointerup", end);
			removeEventListener("pointercancel", end);
			pulled = null;
		};
		const end = (ev: PointerEvent) => {
			if (ev.pointerId !== e.pointerId) return;
			const at = pulled;
			stop();
			if (at === null) return;
			const side = at > 0 ? most : least;
			// A flick decides; otherwise, how far it was pulled.
			const flick = ev.timeStamp - last.at < 80 && Math.abs(speed) > 0.35 ? Math.sign(speed) : 0;
			const stays = side !== 0 && (flick ? flick === Math.sign(side) : Math.abs(at) > Math.abs(side) * 0.4);
			rest = ev.type === "pointerup" && stays ? side : 0;
			if (!rest) close();
			// It was pulled, not tapped.
			const swallow = (c: Event) => {
				c.stopPropagation();
				c.preventDefault();
			};
			addEventListener("click", swallow, { capture: true, once: true });
			setTimeout(() => removeEventListener("click", swallow, true));
		};
		addEventListener("pointermove", move);
		addEventListener("pointerup", end);
		addEventListener("pointercancel", end);
	}

	/** A tap on a row that is aside puts it back, or presses a button. */
	function onclickcapture(e: MouseEvent) {
		if (!isShown || !rest) return;
		if (!(e.target as Element).closest(".behind")) {
			e.stopPropagation();
			e.preventDefault();
		}
		close();
	}
</script>

<svelte:window
	onpointerdowncapture={(e) => isShown && !box.contains(e.target as Node) && close()}
	onscroll={() => isShown && pulled === null && close()}
	onkeydowncapture={(e) => isShown && e.key === "Escape" && close()}
/>

<!-- svelte-ignore a11y_no_static_element_interactions, a11y_click_events_have_key_events -->
<div bind:this={box} class={["swipe", { touched: touched && !off }]} {onpointerdown} {onclickcapture}>
	<div class={["track", { pulled: pulled !== null }]} style:transform={x ? `translateX(${x}px)` : undefined}>
		{@render children()}
		{#if touched && !off}
			{#if left}
				<div class={["behind before", { shown: x > 0 }]} style:width="{leftWidth}px">{@render left()}</div>
			{/if}
			{#if right}
				<div class={["behind after", { shown: x < 0 }]} style:width="{rightWidth}px">{@render right()}</div>
			{/if}
		{/if}
	</div>
</div>

<style>
	.swipe {
		touch-action: pan-y pinch-zoom;
	}
	.touched {
		overflow-x: clip;
	}
	.track {
		position: relative;
	}
	.touched .track:not(.pulled) {
		transition: transform 0.2s cubic-bezier(0.2, 0.7, 0.3, 1);
	}
	.behind {
		position: absolute;
		inset-block: 2px;
		display: flex;
		gap: 4px;
		visibility: hidden;
		transition: visibility 0s 0.2s;
	}
	.behind.shown {
		visibility: visible;
		transition: none;
	}
	.before {
		right: 100%;
		padding-right: 8px;
	}
	.after {
		left: 100%;
		padding-left: 8px;
	}
	.behind :global(button) {
		flex: 1 1 auto;
		min-width: 44px;
		border-radius: 10px;
		background: color-mix(in srgb, var(--ink) 11%, var(--paper));
		font-size: var(--small);
		font-weight: 500;
		white-space: nowrap;
	}
	.behind :global(button.away) {
		background: var(--red);
		color: var(--paper);
	}
	.behind :global(button:disabled) {
		opacity: 0.55;
	}
	@media (prefers-reduced-motion: reduce) {
		.touched .track:not(.pulled),
		.behind {
			transition: none;
		}
	}
</style>
