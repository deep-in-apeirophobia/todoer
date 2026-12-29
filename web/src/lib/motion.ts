// How things arrive and leave. Only opacity and transform move, and nothing
// moves for someone who asked for less motion.
import { cubicOut } from "svelte/easing";
import type { TransitionConfig } from "svelte/transition";

const still = matchMedia("(prefers-reduced-motion: reduce)");
export const ms = (n: number) => (still.matches ? 0 : n);

/** Fades in, rising into place. */
export function arrive(_: Element, { delay = 0, x = 0, y = 6 } = {}): TransitionConfig {
	return {
		delay: ms(delay),
		duration: ms(240),
		easing: cubicOut,
		css: (t, u) => `opacity:${t};transform:translate(${u * x}px,${u * y}px)`,
	};
}

/** Fades out, sliding off toward where it is going. */
export function leave(_: Element, { x = 0, y = 0 } = {}): TransitionConfig {
	return {
		duration: ms(200),
		easing: cubicOut,
		css: (t, u) => `opacity:${t};transform:translate(${u * x}px,${u * y}px)`,
	};
}

/** For rows that change places. */
export const settle = { duration: (d: number) => ms(170 + Math.min(d, 500) * 0.28), easing: cubicOut };
