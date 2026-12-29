// Calendar days, "YYYY-MM-DD", in words.

const at = (day: string) => {
	const [y, m, d] = day.split("-").map(Number);
	return new Date(y, m - 1, d);
};

const fmt = (day: string, options: Intl.DateTimeFormatOptions) => at(day).toLocaleDateString("en-GB", options);

/** The day where the browser is. */
export function localDay(now = new Date()): string {
	const p = (v: number) => String(v).padStart(2, "0");
	return `${now.getFullYear()}-${p(now.getMonth() + 1)}-${p(now.getDate())}`;
}

/** Whole days from a to b. */
export function daysBetween(a: string, b: string): number {
	return Math.round((at(b).getTime() - at(a).getTime()) / 86_400_000);
}

export const weekday = (day: string) => fmt(day, { weekday: "long" });

/** "29 December", with the year when it is not this one. */
export function dayMonth(day: string, today: string): string {
	const year = day.slice(0, 4) === today.slice(0, 4) ? undefined : "numeric";
	return fmt(day, { day: "numeric", month: "long", year });
}

function short(day: string, today: string): string {
	const year = day.slice(0, 4) === today.slice(0, 4) ? undefined : "numeric";
	return fmt(day, { day: "numeric", month: "short", year });
}

/** A past day as a heading: "Yesterday", "Monday", then "Monday 21 December". */
export function pastDay(day: string, today: string): { name: string; date: string } {
	const ago = daysBetween(day, today);
	return { name: ago === 1 ? "Yesterday" : weekday(day), date: dayMonth(day, today) };
}

export interface Due {
	text: string;
	late: boolean;
	soon: boolean;
}

/** A deadline as someone would say it on the given day. */
export function due(deadline: string, today: string): Due {
	const d = daysBetween(today, deadline);
	const soon = d === 0 || d === 1;
	if (d < -1) return { text: `${-d} days late`, late: true, soon };
	if (d === -1) return { text: "due yesterday", late: true, soon };
	if (d === 0) return { text: "due today", late: false, soon };
	if (d === 1) return { text: "due tomorrow", late: false, soon };
	if (d < 7) return { text: `due ${weekday(deadline)}`, late: false, soon };
	return { text: `due ${short(deadline, today)}`, late: false, soon };
}

/** A deadline with nothing relative about it, for days that are over. */
export const dueOn = (deadline: string, today: string) => `due ${short(deadline, today)}`;

/** A moment as a day: "today", "yesterday", "12 Dec". */
export function ago(iso: string | null, today: string): string {
	if (!iso) return "never";
	const day = localDay(new Date(iso));
	const d = daysBetween(day, today);
	if (d <= 0) return "today";
	if (d === 1) return "yesterday";
	return short(day, today);
}
