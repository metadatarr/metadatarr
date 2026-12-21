// In-app navigation: a history of the pages visited in this tab (so "Back" can
// name the previous page) and list state kept in the URL (filters survive Back).
import { afterNavigate, beforeNavigate, goto, replaceState } from '$app/navigation';
import { page } from '$app/state';
import { untrack } from 'svelte';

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

// Goes to a page in place of this one: Back then skips this one.
let replacing = false;
export async function replace(url: string | URL) {
	replacing = true;
	try {
		await goto(url, { replace: true });
	} finally {
		replacing = false;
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
		} else if (replacing) stack.entries[stack.pos] = here();
		else {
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

// Closes a page once its work is done: back to the page it was opened from when
// that is one of from (address starts), else to fallback.
export function close(fallback: string, ...from: string[]) {
	const path = (url: string) => url.split('?')[0];
	let i = stack.pos - 1;
	while (i >= 0 && path(stack.entries[i].url) === location.pathname) i--;
	if (i >= 0 && from.some((f) => stack.entries[i].url.startsWith(f))) history.go(i - stack.pos);
	else replace(fallback);
}

// The list an item was opened from: Previous and Next walk through it.
type Trail = { name: string; keys: string[] };
const TRAIL = 'metadatarr.trail';
export function setTrail(t: Trail) {
	try {
		sessionStorage.setItem(TRAIL, JSON.stringify(t));
	} catch {
		// storage unavailable: no Previous and Next
	}
}
// Where an item is in that list, or null when it was opened another way.
export function trailAt(key: string): { name: string; at: number; total: number; prev?: string; next?: string } | null {
	try {
		const t: Trail | null = JSON.parse(sessionStorage.getItem(TRAIL) ?? 'null');
		const i = t?.keys.indexOf(key) ?? -1;
		return t && i >= 0 ? { name: t.name, at: i + 1, total: t.keys.length, prev: t.keys[i - 1], next: t.keys[i + 1] } : null;
	} catch {
		return null;
	}
}

// Work that would be lost: whoever holds it decides whether to go on.
let hold: ((go: () => void) => void) | null = null;
export function holdLeaving(ask: (go: () => void) => void) {
	hold = ask;
	return () => {
		if (hold === ask) hold = null;
	};
}
export const leave = (go: () => void) => (hold ? hold(go) : go());

type Value = string | number | boolean;

// A list's state is kept in the URL and remembered for the next visit.
const listKey = (store: string) => `metadatarr.list.${store}`;
export function savedQuery(store: string): URLSearchParams {
	try {
		return new URLSearchParams(localStorage.getItem(listKey(store)) ?? '');
	} catch {
		return new URLSearchParams(); // storage unavailable: start from the defaults
	}
}
// Called from $effects: untrack so reading page.url doesn't re-run them.
export const saveQuery = (store: string, qs: URLSearchParams, remembered = qs) =>
	untrack(() => {
		const s = qs.toString();
		// page.url stays as it was when the page opened; the address bar does not.
		if (s !== new URLSearchParams(location.search).toString()) {
			try {
				replaceState(s ? `?${s}` : location.pathname, page.state);
			} catch {
				// router not ready yet (first render): the next save will update the URL
			}
		}
		try {
			localStorage.setItem(listKey(store), remembered.toString());
		} catch {
			// storage unavailable: the URL still holds the state
		}
	});

// The same for a list whose filters are plain values: initial ones come from
// the URL, else from the last visit.
export function listParams(store: string) {
	const url = new URLSearchParams(location.search);
	const initial = url.size ? url : savedQuery(store);
	return {
		get: (k: string, fallback = '') => initial.get(k) ?? fallback,
		save: (values: Record<string, Value>, defaults: Record<string, Value> = {}) => {
			const qs = new URLSearchParams();
			for (const [k, v] of Object.entries(values)) {
				if (v === '' || v === false || v === defaults[k]) continue;
				qs.set(k, v === true ? '1' : String(v));
			}
			saveQuery(store, qs);
		}
	};
}
