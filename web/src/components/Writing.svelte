<script lang="ts">
	// A piece of writing: a title, a step, a note. It can be crossed out or
	// underlined the way a pen would do it, line by line, and it can be edited
	// in place without changing how it looks.
	import { onMount, tick } from "svelte";
	import { fade } from "svelte/transition";
	import { line, seeded } from "../lib/sketch";

	interface Props {
		text: string;
		struck?: boolean;
		underlined?: boolean;
		seed?: number;
		/** Turns it into a field. */
		editable?: boolean;
		label?: string;
		placeholder?: string;
		/** Notes: Enter makes a new line and leaving the field saves. */
		multiline?: boolean;
		/** A field for new things: Enter saves, empties it and stays. */
		fresh?: boolean;
		onsave?: (text: string) => void;
		/** Enter in a field that is not fresh, once it is saved. Without it, Enter
		 *  leaves the field. */
		onenter?: (field: HTMLTextAreaElement) => void;
		/** Backspace in an empty field. */
		onempty?: (field: HTMLTextAreaElement) => void;
		field?: HTMLTextAreaElement;
	}
	let {
		text,
		struck = false,
		underlined = false,
		seed = 1,
		editable = false,
		label = "",
		placeholder = "",
		multiline = false,
		fresh = false,
		onsave,
		onenter,
		onempty,
		field = $bindable(),
	}: Props = $props();

	let root: HTMLElement;
	let ink: HTMLElement;
	let draft = $state("");
	let focused = $state(false);
	let rows = $state<{ x: number; y: number; w: number; h: number }[]>([]);
	let rtl = $state(false);
	// Only a line that has just been drawn draws itself.
	let drawing = $state(false);
	let mounted = false;

	$effect(() => {
		// A field for new things keeps what was typed when it is left.
		if (!fresh && !focused) draft = text;
	});

	const shown = $derived(editable ? draft : text);
	const marked = $derived(struck || underlined);

	function measure() {
		if (!ink || !marked) return;
		const base = root.getBoundingClientRect();
		const range = document.createRange();
		range.selectNodeContents(ink);
		const found: typeof rows = [];
		for (const r of range.getClientRects()) {
			if (r.width < 1) continue;
			const mid = r.top + r.height / 2;
			// Mixed scripts give several boxes on one line: join them.
			const same = found.find((f) => Math.abs(f.y + f.h / 2 - (mid - base.top)) < r.height / 2);
			if (same) {
				const right = Math.max(same.x + same.w, r.right - base.left);
				same.x = Math.min(same.x, r.left - base.left);
				same.w = right - same.x;
			} else {
				found.push({ x: r.left - base.left, y: r.top - base.top, w: r.width, h: r.height });
			}
		}
		rtl = getComputedStyle(root).direction === "rtl";
		rows = found.sort((a, b) => a.y - b.y);
	}

	$effect(() => {
		shown;
		if (marked) tick().then(measure);
		else rows = [];
	});

	let wasStruck = false;
	$effect(() => {
		if (struck && !wasStruck && mounted) {
			drawing = true;
			setTimeout(() => (drawing = false), 1200);
		}
		wasStruck = struck;
	});

	onMount(() => {
		mounted = true;
		const watch = new ResizeObserver(measure);
		watch.observe(root);
		document.fonts.ready.then(measure);
		return () => watch.disconnect();
	});

	const marks = $derived.by(() => {
		const r = seeded(seed * 7 + 3);
		return rows.map((row) => {
			// Start a little before the first letter and run past the last.
			const a = row.x - 3 - r() * 3;
			const b = row.x + row.w + 3 + r() * 4;
			const [from, to] = rtl ? [b, a] : [a, b];
			const tilt = (r() - 0.65) * Math.min(3, row.w / 60);
			const strikeY = row.y + row.h * 0.57 + (r() - 0.5) * 2;
			const underY = row.y + row.h * 0.93;
			return {
				strike: line(r, from, strikeY - tilt, to, strikeY + tilt, 0.8),
				under: line(r, from + 2, underY, to - 2, underY + (r() - 0.5) * 1.5, 0.5),
				// A longer line takes a little longer to draw.
				time: Math.round(140 + Math.min(row.w, 600) * 0.35),
			};
		});
	});

	function save() {
		const value = (multiline ? draft.replace(/\s+$/, "") : draft.trim()).normalize();
		if (fresh) {
			if (value) onsave?.(value);
			draft = "";
			return;
		}
		// A title cannot be empty: put the old one back.
		if (!value && !multiline) draft = text;
		else if (value !== text) onsave?.(value);
	}

	function onkeydown(e: KeyboardEvent) {
		if (e.isComposing) return;
		if (e.key === "Enter" && !multiline) {
			e.preventDefault();
			if (fresh) save();
			else if (onenter && field) onenter(field);
			else field?.blur();
		} else if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
			field?.blur();
		} else if (e.key === "Escape") {
			if (draft !== (fresh ? "" : text)) e.preventDefault();
			draft = fresh ? "" : text;
			field?.blur();
		} else if (e.key === "Backspace" && draft === "" && onempty && field) {
			e.preventDefault();
			onempty(field);
		}
	}

	function oninput() {
		// A pasted paragraph becomes one line.
		if (!multiline && /[\r\n]/.test(draft)) draft = draft.replace(/\s*[\r\n]+\s*/g, " ");
	}
</script>

<span class={["writing", { editable }]} bind:this={root} dir="auto">
	<span class="ink" bind:this={ink} aria-hidden={editable}>{shown || placeholder || "\u00a0"}{#if multiline}{"\u200b"}{/if}</span>
	{#if editable}
		<textarea
			bind:this={field}
			bind:value={draft}
			rows="1"
			dir="auto"
			aria-label={label}
			{placeholder}
			enterkeyhint={multiline ? "enter" : "done"}
			autocapitalize="sentences"
			spellcheck={multiline}
			onfocus={() => (focused = true)}
			onblur={() => {
				if (!fresh) save();
				focused = false;
			}}
			{onkeydown}
			{oninput}
		></textarea>
	{/if}
	{#if marked && marks.length}
		<svg class="marks" aria-hidden="true" out:fade={{ duration: 120 }}>
			{#each marks as m, i (i)}
				{#if underlined && !struck}
					<path d={m.under} class="under" />
				{/if}
				{#if struck}
					<path
						d={m.strike}
						pathLength="1"
						class={{ draw: drawing }}
						style:--t="{m.time}ms"
						style:--wait="{marks.slice(0, i).reduce((s, x) => s + x.time * 0.8, 0)}ms"
					/>
				{/if}
			{/each}
		</svg>
	{/if}
</span>

<style>
	.writing {
		position: relative;
		display: block;
		min-width: 0;
		text-align: start;
	}
	.ink {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	.editable .ink {
		visibility: hidden;
	}
	textarea {
		position: absolute;
		inset: 0;
		width: 100%;
		height: 100%;
		margin: 0;
		padding: 0;
		border: 0;
		border-radius: 0;
		outline: 0;
		background: none;
		color: inherit;
		font: inherit;
		letter-spacing: inherit;
		line-height: inherit;
		text-align: inherit;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		overflow: hidden;
		resize: none;
		appearance: none;
	}
	textarea::placeholder {
		color: var(--pencil);
		opacity: 1;
	}
	.marks {
		position: absolute;
		inset: 0;
		width: 100%;
		height: 100%;
		overflow: visible;
		pointer-events: none;
	}
	path {
		fill: none;
		stroke: var(--stroke, currentColor);
		stroke-width: 1.6;
		stroke-linecap: round;
	}
	.under {
		stroke-width: 1.8;
		opacity: 0.85;
	}
	.draw {
		stroke-dasharray: 1 2;
		stroke-dashoffset: 1.02;
		animation: draw var(--t) cubic-bezier(0.3, 0.1, 0.3, 1) var(--wait) forwards;
	}
	@keyframes draw {
		to {
			stroke-dashoffset: 0;
		}
	}
	@media (prefers-reduced-motion: reduce) {
		.draw {
			animation: none;
			stroke-dasharray: none;
		}
	}
</style>
