// Pen strokes. Every line on the page that is not a letter is drawn here, a
// little differently each time but the same way for the same seed, so that a
// box does not change shape when the list is read again.

export type Rand = () => number;

export function seeded(seed: number): Rand {
	let s = Math.imul(seed | 0, 0x9e3779b1) >>> 0 || 0x2545f491;
	return () => {
		s ^= s << 13;
		s >>>= 0;
		s ^= s >>> 17;
		s ^= s << 5;
		s >>>= 0;
		return s / 0x100000000;
	};
}

/** A number in -amount..amount. */
const jitter = (r: Rand, amount: number) => (r() * 2 - 1) * amount;
const n = (v: number) => Math.round(v * 10) / 10;

/** The curve from one point to the next: almost straight, bowed as a hand
 *  bows it. Continues a path; start with `M`. */
function to(r: Rand, x0: number, y0: number, x1: number, y1: number, waver: number): string {
	const dx = x1 - x0;
	const dy = y1 - y0;
	const len = Math.hypot(dx, dy) || 1;
	const bow = Math.min(2.4, 0.5 + len / 140) * waver;
	const nx = -dy / len;
	const ny = dx / len;
	const a = 0.3 + jitter(r, 0.1);
	const b = 0.7 + jitter(r, 0.1);
	const ba = jitter(r, bow);
	const bb = jitter(r, bow);
	return (
		`C${n(x0 + dx * a + nx * ba)} ${n(y0 + dy * a + ny * ba)} ` +
		`${n(x0 + dx * b + nx * bb)} ${n(y0 + dy * b + ny * bb)} ${n(x1)} ${n(y1)}`
	);
}

/** One stroke from a to b. */
export function line(r: Rand, x0: number, y0: number, x1: number, y1: number, waver = 1): string {
	return `M${n(x0)} ${n(y0)}` + to(r, x0, y0, x1, y1, waver);
}

/** A box drawn in one go, corners not quite meeting. */
export function box(r: Rand, x: number, y: number, w: number, h: number, loose = 1): string {
	const j = (v: number) => v + jitter(r, loose);
	const p = [
		[j(x), j(y)],
		[j(x + w), j(y)],
		[j(x + w), j(y + h)],
		[j(x), j(y + h)],
	];
	// Ends a little past where it began, as a pen does.
	const end = [p[0][0] + jitter(r, loose), p[0][1] - 1 - r() * loose * 1.5];
	let d = `M${n(p[0][0])} ${n(p[0][1])}`;
	for (let i = 0; i < 4; i++) {
		const [x0, y0] = p[i];
		const [x1, y1] = i === 3 ? end : p[i + 1];
		d += to(r, x0, y0, x1, y1, 0.5 * loose);
	}
	return d;
}

/** A highlighter pulled once across a word: a band, not quite level, with
 *  the slanted ends a chisel tip leaves. */
export function swipe(r: Rand, w: number, h: number): string {
	const tilt = jitter(r, Math.min(1, h * 0.04));
	const lean = 1.5 + r() * 2;
	const top = h * 0.08 + r();
	const bottom = h * 0.94 - r();
	const left = r() * 1.5;
	const right = w - r() * 1.5;
	return (
		`M${n(left + lean)} ${n(top - tilt)}` +
		to(r, left + lean, top - tilt, right, top + tilt, 0.5) +
		`L${n(right - lean)} ${n(bottom + tilt)}` +
		to(r, right - lean, bottom + tilt, left, bottom - tilt, 0.5) +
		"Z"
	);
}

/** A ring around something, going round a bit more than once. */
export function ring(r: Rand, cx: number, cy: number, rx: number, ry: number): string {
	const start = -2.4 + jitter(r, 0.3);
	const turn = Math.PI * 2 + 0.7;
	const steps = 9;
	const pts: [number, number][] = [];
	for (let i = 0; i <= steps; i++) {
		const t = i / steps;
		const a = start + turn * t;
		const grow = 1 + (t - 0.5) * 0.14 + jitter(r, 0.03);
		pts.push([cx + Math.cos(a) * rx * grow, cy + Math.sin(a) * ry * grow]);
	}
	return through(pts);
}

/** A smooth stroke through points (Catmull-Rom). */
export function through(pts: [number, number][]): string {
	let d = `M${n(pts[0][0])} ${n(pts[0][1])}`;
	for (let i = 0; i < pts.length - 1; i++) {
		const p0 = pts[Math.max(0, i - 1)];
		const p1 = pts[i];
		const p2 = pts[i + 1];
		const p3 = pts[Math.min(pts.length - 1, i + 2)];
		d +=
			`C${n(p1[0] + (p2[0] - p0[0]) / 6)} ${n(p1[1] + (p2[1] - p0[1]) / 6)} ` +
			`${n(p2[0] - (p3[0] - p1[0]) / 6)} ${n(p2[1] - (p3[1] - p1[1]) / 6)} ${n(p2[0])} ${n(p2[1])}`;
	}
	return d;
}

/** A tick that starts inside a box of the given size and flies out of it. */
export function tick(r: Rand, size: number): string {
	const s = size / 20;
	const j = (v: number) => n(v * s + jitter(r, 0.6 * s));
	return (
		`M${j(4.5)} ${j(10)}` +
		`Q${j(7)} ${j(12.5)} ${j(8.8)} ${j(16.5)}` +
		`Q${j(12.5)} ${j(7.5)} ${j(21.5)} ${j(0.5)}`
	);
}
