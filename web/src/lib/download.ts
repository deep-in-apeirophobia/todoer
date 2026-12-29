// The file with every todo, fetched and then handed to the browser to save,
// so that a failure can be said on the page instead of replacing it.

import { ApiError, exportUrl } from "./api";

/** The name the server gave the file. */
function named(disposition: string | null): string | undefined {
	if (!disposition) return;
	const star = /filename\*\s*=\s*UTF-8''([^;]+)/i.exec(disposition)?.[1];
	if (star) {
		try {
			return decodeURIComponent(star.trim());
		} catch {
			// Not what it said it was: the plain name will do.
		}
	}
	return /filename\s*=\s*(?:"([^"]*)"|([^;\s]+))/i.exec(disposition)?.slice(1).find(Boolean);
}

/** Downloads every todo in one file and answers with the file's name.
 *  Throws an ApiError when the server refuses, like every other call. */
export async function download(format: "json" | "csv"): Promise<string> {
	const res = await fetch(exportUrl(format), {
		headers: { "X-Timezone": Intl.DateTimeFormat().resolvedOptions().timeZone },
	});
	if (!res.ok) {
		const { error, reason } = await res.json().catch(() => ({ error: res.statusText }));
		throw new ApiError(res.status, error, reason);
	}
	const file = await res.blob();
	// No folders, whatever the header says.
	const name = named(res.headers.get("Content-Disposition"))?.replace(/[/\\]/g, "") || `todoer.${format}`;

	const link = document.createElement("a");
	link.href = URL.createObjectURL(file);
	link.download = name;
	link.hidden = true;
	document.body.append(link);
	link.click();
	link.remove();
	// The browser needs the address a little longer than the click.
	setTimeout(() => URL.revokeObjectURL(link.href), 60_000);
	return name;
}
