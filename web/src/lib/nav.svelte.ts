// In-app navigation: a history of the pages visited in this tab (so "Back" can
// name the previous page) and list state kept in the URL (filters survive Back).
import { afterNavigate, beforeNavigate, replaceState, snapshot } from '$app/navigation';
import { page } from '$app/state';
import { tick, untrack } from 'svelte';

type Entry = { url: string; title: string };
type Stack = { pos: number; entries: Entry[] };

const KEY = 'metadatarr.history';
let stack = $state<Stack>({ pos: 0, entries: [] });

const here = (): Entry => ({
	url: location.pathname + location.search,
	title: document.title.replace(/ · Metadatarr$/, '')
});

function save() {
	try {
		sessionStorage.setItem(KEY, JSON.stringify(stack));
	} catch {
		// storage unavailable: the history lasts for this page only
	}
}

// Called once, from the root layout.
export function trackHistory() {
	beforeNavigate(() => {
		// Filters change the URL through replaceState: record the URL as it is now.
		if (stack.entries[stack.pos]) stack.entries[stack.pos] = here();
	});
	afterNavigate((nav) => {
		if (nav.type === 'enter') {
			const kind = (performance.getEntriesByType('navigation')[0] as PerformanceNavigationTiming | undefined)?.type;
			let saved: Stack | null = null;
			try {
				saved = JSON.parse(sessionStorage.getItem(KEY) ?? 'null');
			} catch {
				saved = null;
			}
			// A new tab may start with a copy of the opener's sessionStorage: only reuse it on reload/back.
			if ((kind === 'reload' || kind === 'back_forward') && saved?.entries?.[saved.pos]) {
				stack = saved;
				stack.entries[stack.pos] = here();
			} else stack = { pos: 0, entries: [here()] };
		} else if (nav.type === 'popstate') {
			stack.pos = Math.max(0, Math.min(stack.entries.length - 1, stack.pos + (nav.delta ?? 0)));
			stack.entries[stack.pos] = here();
		} else {
			stack.entries = [...stack.entries.slice(0, stack.pos + 1), here()];
			stack.pos = stack.entries.length - 1;
		}
		save();
		// Titles often depend on data the page loads after navigating.
		const pos = stack.pos;
		setTimeout(() => {
			if (stack.pos === pos && stack.entries[pos]) {
				stack.entries[pos] = here();
				save();
			}
		}, 1500);
	});
}

// The page before this one in this tab, or null (opened directly).
export const previous = (): Entry | null => stack.entries[stack.pos - 1] ?? null;

type Value = string | number | boolean;

// A list's state (filters, tab, search…) kept in the URL and remembered for the
// next visit. Initial values come from the URL, else from the last visit.
export function listParams(store: string) {
	const key = `metadatarr.list.${store}`;
	let initial = new URLSearchParams(location.search);
	if (![...initial.keys()].length) {
		try {
			initial = new URLSearchParams(localStorage.getItem(key) ?? '');
		} catch {
			// storage unavailable: start from the defaults
		}
	}
	return {
		get: (k: string, fallback = '') => initial.get(k) ?? fallback,
		// Called from $effects: untrack so reading page.url doesn't re-run them.
		save: (values: Record<string, Value>, defaults: Record<string, Value> = {}) =>
			untrack(() => {
				const qs = new URLSearchParams();
				for (const [k, v] of Object.entries(values)) {
					if (v === '' || v === false || v === defaults[k]) continue;
					qs.set(k, v === true ? '1' : String(v));
				}
				const s = qs.toString();
				if (s !== page.url.searchParams.toString()) {
					try {
						replaceState(s ? `?${s}` : page.url.pathname, page.state);
					} catch {
						// router not ready yet (first render): the next save will update the URL
					}
				}
				try {
					localStorage.setItem(key, s);
				} catch {
					// storage unavailable: the URL still holds the state
				}
			})
	};
}

// Restores a list's scroll position on Back. Call during component init; call
// the returned function once the rows are loaded (it scrolls once).
export function keepScroll(id: string) {
	let y: number | null = null;
	snapshot({ id, capture: () => scrollY, restore: (v: number) => (y = v) });
	return async () => {
		if (y === null) return;
		const to = y;
		y = null;
		await tick();
		scrollTo(0, to);
	};
}
