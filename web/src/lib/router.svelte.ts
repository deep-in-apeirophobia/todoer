// A router small enough to read: the path is state, links are plain <a href>.

export const router = $state({
	path: location.pathname,
	/** 1 when going deeper, -1 when coming back to today. Pages slide by it. */
	dir: 1,
});

function set(path: string) {
	router.dir = path === "/" ? -1 : 1;
	router.path = path;
}

export function go(path: string, replace = false) {
	if (path === router.path) return;
	history[replace ? "replaceState" : "pushState"](null, "", path);
	set(path);
	window.scrollTo(0, 0);
}

window.addEventListener("popstate", () => set(location.pathname));

// Links to this site change the page without loading it again.
document.addEventListener("click", (e) => {
	if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
	const a = (e.target as Element).closest?.("a");
	if (!a || a.target || a.origin !== location.origin || a.hasAttribute("download")) return;
	e.preventDefault();
	go(a.pathname);
});
