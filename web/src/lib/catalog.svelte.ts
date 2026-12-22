// Every item with its subtitles and libraries, read whole and kept from one page
// to the next: the Overview counts it, the Library lists it.
import { api, type Library, type LinkSummary, type ListItem, type SubtitleOverviewRow } from '#lib/api.ts';
import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';
import { langName } from '#lib/flags.ts';
import { buildEntries } from '#lib/library.ts';

let items = $state.raw<ListItem[]>([]);
let subtitles = $state.raw<SubtitleOverviewRow[]>([]);
let libraries = $state.raw<Library[]>([]);
// The files' hard links: null when the media folders are not in the container (#287).
let hardlinks = $state.raw<Record<string, LinkSummary> | null>(null);
let loaded = $state(false);
let threshold = $state(80);
let measuring = $state.raw<string[]>([]); // items whose sync is being measured

const entries = $derived(buildEntries(items, subtitles, libraries, checksMin.value, hardlinks));
const lang = $derived.by(() => {
	const all = new Set(libraries.map((l) => l.effective_language).filter(Boolean));
	return all.size === 1 ? langName([...all][0]) : '';
});

export const catalog = {
	get loaded() { return loaded; },
	get entries() { return entries; },
	get libraries() { return libraries; },
	get hardlinks() { return hardlinks !== null; },
	get lang() { return lang; }, // the libraries' language, "" when they differ
	get threshold() { return threshold; },
	get working() { return subtitles.some((r) => r.state === 'in_progress'); },
	get measuring() { return measuring; },
	set measuring(keys) { measuring = keys; }
};

export async function loadSubtitles() {
	const r = await api<{ items: SubtitleOverviewRow[]; threshold: number; measuring: string[] | null }>('GET', '/api/subtitles');
	subtitles = r.items;
	threshold = r.threshold;
	measuring = r.measuring ?? [];
}
export async function loadCatalog() {
	const [i, l] = await Promise.all([
		api<{ items: ListItem[]; hardlinks?: Record<string, LinkSummary> | null }>('GET', '/api/items'),
		api<{ libraries: Library[] }>('GET', '/api/libraries'),
		loadSubtitles(),
		loadChecksMin()
	]);
	items = i.items;
	hardlinks = i.hardlinks ?? null;
	libraries = l.libraries;
	loaded = true;
}
