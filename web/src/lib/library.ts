// The Library list (#257): what each item lacks, the filters with their counts,
// the views and the rows. No I/O and no state here; the page owns both.
import { episodeCode, type LinkState, type LinkSummary, type ListItem, type LogoBucket, type SubtitleOverviewRow } from '#lib/api.ts';
import { langName } from '#lib/flags.ts';

export type Tone = 'ok' | 'warn' | 'danger' | 'run' | 'wait' | 'neutral';
export type Status = { tone: Tone; label: string };

// ---- Subtitle states

type SubState = 'missing' | 'desync' | 'low' | 'unmeasured' | 'progress' | 'review' | 'no_reference' | 'forced' | 'ignored' | 'synced';
export const subStates: { value: SubState; label: string; tone: Tone; means: string; todo: string }[] = [
	{ value: 'missing', label: 'No subtitle', tone: 'danger', means: 'There is no {lang} subtitle.', todo: 'Get one' },
	{ value: 'desync', label: 'Out of sync', tone: 'warn', means: 'The lines appear too early or too late.', todo: 'Fix the timing' },
	{ value: 'low', label: 'Score under {min}', tone: 'warn', means: 'Some lines may be wrong.', todo: 'Check the lines' },
	{ value: 'unmeasured', label: 'Not measured', tone: 'neutral', means: 'We have not compared it with the film yet.', todo: 'Measure it' },
	{ value: 'progress', label: 'In progress', tone: 'run', means: 'A job is working on it.', todo: 'Wait, or open the job' },
	{ value: 'review', label: 'Waiting for review', tone: 'wait', means: 'A result is ready for you.', todo: 'Check it' },
	{ value: 'no_reference', label: 'No reference', tone: 'neutral', means: 'Nothing to compare the timing with.', todo: 'Import a file, or use the audio' },
	{ value: 'forced', label: 'Forced only', tone: 'neutral', means: 'Only the signs and foreign lines are subtitled.', todo: 'Get a full one if you need it' },
	{ value: 'ignored', label: 'Not needed', tone: 'neutral', means: 'You ignored it, or its audio is already in your language.', todo: 'Nothing to do' },
	{ value: 'synced', label: 'In sync', tone: 'ok', means: 'All good.', todo: 'Nothing to do' }
];
const metaOf = Object.fromEntries(subStates.map((s) => [s.value, s])) as Record<SubState, (typeof subStates)[number]>;
export const fill = (text: string, min: number, lang: string) => text.replace('{min}', String(min)).replace('{lang}', lang);

function subStateOf(r: SubtitleOverviewRow, min: number): SubState {
	switch (r.state) {
		case 'missing':
		case 'missing_audio': return 'missing';
		case 'desync': return 'desync';
		case 'unchecked':
		case 'error': return 'unmeasured';
		case 'in_progress': return 'progress';
		case 'ready': return 'review';
		case 'missing_no_ref':
		case 'no_reference': return 'no_reference';
		case 'forced_only': return 'forced';
		case 'ignored':
		case 'skipped_audio': return 'ignored';
		case 'synced':
		case 'validated': return r.ai_check && r.ai_check.score < min ? 'low' : 'synced';
	}
}

function progressLabel(r: SubtitleOverviewRow): string {
	const w = r.work;
	if (w?.kind === 'ai') return w.total ? `Translating ${w.done ?? 0}/${w.total}` : 'Queued';
	return w?.until ? 'Waiting for quota' : 'Searching';
}

const toFix = new Set<SubState>(['missing', 'desync', 'low']);

// The subtitles of a row as one status: the state of its only one, else what is left to do.
export function subStatus(subs: Sub[], min: number): Status | null {
	if (!subs.length) return null;
	const states = new Set(subs.map((s) => s.state));
	if (states.size === 1) {
		const m = metaOf[subs[0].state];
		if (subs.length === 1) return { tone: m.tone, label: m.value === 'progress' ? progressLabel(subs[0].row) : fill(m.label, min, '') };
		if (m.value === 'missing') return { tone: m.tone, label: `${subs.length} missing` };
		return { tone: m.tone, label: fill(m.label, min, '') };
	}
	const n = subs.filter((s) => toFix.has(s.state)).length;
	if (n) return { tone: subs.some((s) => s.state === 'missing') ? 'danger' : 'warn', label: `${n} to fix` };
	for (const v of ['review', 'progress', 'unmeasured', 'no_reference', 'forced'] as const) {
		const k = subs.filter((s) => s.state === v).length;
		if (k) return { tone: metaOf[v].tone, label: `${k} ${metaOf[v].label.toLowerCase()}` };
	}
	return { tone: 'ok', label: 'In sync' };
}

// What explains the status of one subtitle, as the row's tooltip.
export function subHint(r: SubtitleOverviewRow, threshold: number): string {
	const lang = langName(r.lang);
	const c = r.check;
	const ai = r.ai_check ? `, AI checks score ${r.ai_check.score}` : '';
	switch (r.state) {
		case 'missing_audio': return `No ${lang} subtitle, but the audio is ${lang}`;
		case 'missing_no_ref': return `No ${lang} subtitle, and no other subtitle to time one against`;
		case 'desync': return `Sync ${c?.score ?? 0} %, the limit is ${threshold} %${ai}`;
		case 'synced': return (r.source === 'embedded' ? 'Part of the video file, so in sync' : `Sync ${c?.score ?? 0} %`) + ai;
		case 'validated': return r.validated === 'manual' ? 'Checked by you' : r.validated === 'audio' ? 'Made from the audio, so timed on it' : 'Checked by Plex sync and the character names';
		case 'unchecked': return 'Measured in the background after a scan';
		case 'error': return 'The last measure failed: measure it again';
		case 'skipped_audio': return `The audio is ${lang}: Settings skips such videos`;
		case 'ignored': return 'You said it needs no subtitle';
		default: return fill(metaOf[subStateOf(r, 0)].means, 0, lang);
	}
}

export function trackLabel(subs: Sub[]): string {
	const of = ({ row: r, state }: Sub) => {
		const lang = langName(r.lang);
		if (state === 'review') return `${lang} · draft`;
		if (r.source) return `${lang} · ${r.source}`;
		return r.has_lang ? lang : 'None';
	};
	const all = new Set(subs.map(of));
	return all.size > 1 ? 'Mixed' : ([...all][0] ?? '');
}

// ---- Hard links (#287)

export const linkStates: { value: LinkState; label: string; tone: Tone; means: string; todo: string }[] = [
	{ value: 'unlinked', label: 'No hard link', tone: 'warn', means: 'No other file shares its data. It was copied, or its torrent is gone.', todo: 'Import it again with hard links, or say no link is needed' },
	{ value: 'linked', label: 'Hard linked', tone: 'ok', means: 'It shares its data with another file on the same disk.', todo: 'Nothing to do' },
	{ value: 'ignored', label: 'No link needed', tone: 'neutral', means: 'You said it needs no hard link.', todo: 'Flag it again from its page' },
	{ value: 'missing', label: 'File not found', tone: 'neutral', means: 'Plex lists it, but it was not there at the last check.', todo: 'Scan the library in Plex, then here' },
	{ value: 'unchecked', label: 'Not checked', tone: 'neutral', means: 'Its folder is not in the container, or the file could not be read.', todo: 'Check the folders in Settings' }
];
// The order an item's state is taken in.
const linkOrder: LinkState[] = ['unlinked', 'missing', 'unchecked', 'ignored', 'linked'];

/** What the files of an item, or of the episodes of a show or season, have. */
export type Links = {
	state: LinkState;
	items: string[]; // the films and episodes counted
	unlinked: string[]; // those with a file without a hard link
	files: number;
	unlinkedFiles: number;
	size: number;
	unlinkedSize: number;
	paths: string[]; // the files without a hard link
};
export function mergeLinks(list: Links[]): Links | undefined {
	if (!list.length) return undefined;
	const items = new Map<string, Links>();
	for (const l of list) for (const k of l.items) if (!items.has(k)) items.set(k, l);
	const all = [...new Set(items.values())];
	const sum = (f: (l: Links) => number) => all.reduce((n, l) => n + f(l), 0);
	return {
		state: linkOrder[Math.min(...all.map((l) => linkOrder.indexOf(l.state)))],
		items: [...items.keys()],
		unlinked: [...new Set(all.flatMap((l) => l.unlinked))],
		files: sum((l) => l.files), unlinkedFiles: sum((l) => l.unlinkedFiles),
		size: sum((l) => l.size), unlinkedSize: sum((l) => l.unlinkedSize),
		paths: all.flatMap((l) => l.paths)
	};
}
const oneLinks = (key: string, s: LinkSummary): Links => ({
	state: s.state, items: [key], unlinked: s.unlinked_files ? [key] : [], files: s.files, unlinkedFiles: s.unlinked_files,
	size: s.size, unlinkedSize: s.unlinked_size, paths: s.paths ?? []
});
/** The words of a line's hard link state: "1 of 2 files", "6 without". */
export function linkStatus(l: Links | undefined): Status | null {
	if (!l) return null;
	const m = linkStates.find((s) => s.value === l.state)!;
	if (l.state !== 'unlinked') return { tone: m.tone, label: m.label };
	if (l.items.length > 1) return { tone: m.tone, label: `${l.unlinked.length} without` };
	return { tone: m.tone, label: l.unlinkedFiles < l.files ? `${l.unlinkedFiles} of ${l.files} files` : m.label };
}

// ---- Items

export type Sub = { row: SubtitleOverviewRow; state: SubState };
// An item with what surrounds it: its show and season, its episodes' subtitles, what it lacks.
export type Entry = {
	item: ListItem;
	show?: ListItem;
	season?: ListItem;
	library: string;
	subs: Sub[];
	images: Status[];
	text: Status[];
	noLogo?: ListItem; // the item without a logo: itself, or an episode's show
	links?: Links; // with the media folders in the container
	facets: Record<Facet, string[]>;
};

const imageIssues: Record<string, Status> = {
	has_logo: { tone: 'danger', label: 'No logo' },
	has_poster: { tone: 'danger', label: 'No poster' },
	has_background: { tone: 'danger', label: 'No background' },
	has_thumb: { tone: 'danger', label: 'No thumbnail' },
	has_square_art: { tone: 'warn', label: 'No square art' },
	poster_resolution: { tone: 'warn', label: 'Small poster' },
	background_resolution: { tone: 'warn', label: 'Small background' },
	logo_resolution: { tone: 'warn', label: 'Small logo' }
};
const foreign = ['title_in_target_lang', 'summary_in_target_lang'];
const textIssues: Record<string, Status> = {
	has_summary: { tone: 'danger', label: 'No summary' },
	generic_title: { tone: 'warn', label: 'No real title' },
	has_tagline: { tone: 'warn', label: 'No tagline' }
};
type Failing = { failing: string[] };
const foreignText = (it: Failing) => foreign.some((c) => it.failing.includes(c));
const pick = (it: Failing, issues: Record<string, Status>) => Object.keys(issues).filter((c) => it.failing.includes(c)).map((c) => issues[c]);

export const imageStatus = (it: Failing) => pick(it, imageIssues);
export const textStatus = (it: Failing, lang: string): Status[] => [
	...(foreignText(it) ? [{ tone: 'warn' as const, label: `Not in ${langName(lang || 'en')}` }] : []),
	...pick(it, textIssues)
];

// A failing check as what is missing: "12 logos".
const lackNames: Record<string, string> = {
	tmdb_linked: 'TMDB match', has_poster: 'poster', has_background: 'background', has_logo: 'logo', has_square_art: 'square art', poster_resolution: 'sharp poster',
	background_resolution: 'sharp background', logo_resolution: 'sharp logo', has_summary: 'summary', has_thumb: 'thumbnail', generic_title: 'real title', has_tagline: 'tagline',
	title_in_target_lang: 'translated title', summary_in_target_lang: 'translated summary', audio_target_lang: '{lang} audio track', audio_original_lang: 'original audio track',
	subtitle_target_lang: '{lang} subtitle'
};
export function lacks(check: { id: string; name: string; count: number }, lang: string): string {
	const name = fill(lackNames[check.id] ?? check.name, 0, lang);
	return `${check.count.toLocaleString()} ${check.count === 1 || check.id === 'has_square_art' ? name : name.replace(/y$/, 'ie').replace(/(ch)$/, '$1e') + 's'}`;
}

const DAY = 86_400;
const scoreRange = (s: number | null) => (s === null ? 'none' : s >= 100 ? 'full' : s >= 80 ? 'high' : s >= 50 ? 'mid' : 'low');

type LibraryInfo = { key: string; title: string; effective_language: string };

export function buildEntries(items: ListItem[], rows: SubtitleOverviewRow[], libraries: LibraryInfo[], min: number, hardlinks: Record<string, LinkSummary> | null = null, now = Date.now()): Entry[] {
	const byKey = new Map(items.map((it) => [it.rating_key, it]));
	// A season's and a show's files are their episodes'.
	const linksOf = new Map<string, Links[]>();
	for (const [key, s] of Object.entries(hardlinks ?? {})) {
		const one = oneLinks(key, s);
		let it = byKey.get(key);
		for (let k: string | undefined = key; k; k = it?.parent_key, it = k ? byKey.get(k) : undefined) {
			const l = linksOf.get(k);
			if (l) l.push(one);
			else linksOf.set(k, [one]);
		}
	}
	const libs = new Map(libraries.map((l) => [l.key, l]));
	const subs = new Map<string, Sub[]>();
	for (const row of rows) {
		const sub = { row, state: subStateOf(row, min) };
		for (const k of [row.rating_key, row.season_key, row.show_key]) {
			if (!k) continue;
			const l = subs.get(k);
			if (l) l.push(sub);
			else subs.set(k, [sub]);
		}
	}
	return items.map((it) => {
		const parent = it.parent_key ? byKey.get(it.parent_key) : undefined;
		const season = it.type === 'episode' ? parent : undefined;
		const show = it.type === 'season' ? parent : season?.parent_key ? byKey.get(season.parent_key) : undefined;
		const lib = libs.get(it.library_key);
		const mine = subs.get(it.rating_key) ?? [];
		const noLogo = [it, show].find((x) => x?.failing.includes('has_logo'));
		const images = [...(noLogo && noLogo !== it ? [imageIssues.has_logo] : []), ...imageStatus(it)];
		const text = textStatus(it, lib?.effective_language ?? '');
		const age = now / 1000 - it.added_at;
		const states = [...new Set(mine.map((s) => s.state))];
		const missing = [
			...(noLogo ? ['logo'] : []),
			...(states.includes('missing') ? ['subtitle'] : []),
			...(states.includes('desync') ? ['desync'] : []),
			...(foreignText(it) ? ['text'] : [])
		];
		if (!missing.length && !images.length && !text.length && !states.includes('low')) missing.push('nothing');
		if (it.kept) missing.push('kept');
		const links = mergeLinks(linksOf.get(it.rating_key) ?? []);
		return {
			item: it, show, season, library: lib?.title ?? '', subs: mine, images, text, noLogo, links,
			facets: {
				state: states,
				missing,
				library: [it.library_key],
				type: [it.type],
				added: it.added_at ? [...(age < DAY ? ['today'] : []), ...(age < 7 * DAY ? ['week'] : []), ...(age < 30 * DAY ? ['month'] : [])] : [],
				audio: [...new Set(mine.flatMap((s) => [...s.row.audio, ...(s.row.audio.includes(s.row.lang) ? [] : [OTHER_AUDIO])]))],
				link: [it.link],
				logo: it.logo ? [it.logo] : [],
				score: [scoreRange(it.score)],
				check: it.failing,
				hardlink: links ? [links.state] : []
			}
		};
	});
}

export const misses = (e: Entry) => !e.facets.missing.includes('nothing');

// ---- Filters

export type Facet = 'state' | 'missing' | 'library' | 'type' | 'added' | 'audio' | 'link' | 'logo' | 'score' | 'check' | 'hardlink';
export const facetNames: Record<Facet, string> = {
	state: 'Subtitle state', missing: 'What is missing', library: 'Library', type: 'Type', added: 'Added', audio: 'Audio',
	link: 'TMDB', logo: 'Logo found', score: 'Health', check: 'Failing check', hardlink: 'Hard link'
};
// The same in one word, for the phone's filter buttons.
export const facetShort: Record<Facet, string> = {
	state: 'State', missing: 'Missing', library: 'Library', type: 'Type', added: 'Added', audio: 'Audio', link: 'TMDB', logo: 'Logo', score: 'Health', check: 'Check', hardlink: 'Hard link'
};
export const facets = Object.keys(facetNames) as Facet[];
export const OTHER_AUDIO = 'other'; // no audio track in the library's language
export type Filters = Partial<Record<Facet, string[]>>;
export type Option = { value: string; label: string; tone?: Tone };

export const fixedOptions: Partial<Record<Facet, Option[]>> = {
	hardlink: linkStates.map(({ value, label, tone }) => ({ value, label, tone })),
	missing: [
		{ value: 'logo', label: 'Logo', tone: 'danger' },
		{ value: 'subtitle', label: 'Subtitle', tone: 'danger' },
		{ value: 'desync', label: 'Subtitle out of sync', tone: 'warn' },
		{ value: 'text', label: 'Text not in {lang}', tone: 'warn' },
		{ value: 'kept', label: 'Text kept by you', tone: 'neutral' },
		{ value: 'nothing', label: 'Nothing', tone: 'ok' }
	],
	type: [
		{ value: 'movie', label: 'Films' }, { value: 'show', label: 'Shows' }, { value: 'season', label: 'Seasons' },
		{ value: 'episode', label: 'Episodes' }, { value: 'collection', label: 'Collections' }
	],
	added: [{ value: 'today', label: 'Today' }, { value: 'week', label: 'This week' }, { value: 'month', label: 'This month' }],
	link: [
		{ value: 'linked', label: 'Linked', tone: 'ok' }, { value: 'suggested', label: 'To confirm', tone: 'warn' },
		{ value: 'unmatched', label: 'No match found', tone: 'danger' }, { value: 'pending', label: 'Not searched yet', tone: 'neutral' }
	],
	logo: [
		{ value: 'in_language', label: 'In {lang}, or without text', tone: 'ok' }, { value: 'other_language', label: 'In another language', tone: 'warn' },
		{ value: 'none_on_tmdb', label: 'None found', tone: 'danger' }, { value: 'not_linked', label: 'Not linked to TMDB', tone: 'neutral' }
	] satisfies { value: LogoBucket; label: string; tone: Tone }[],
	score: [
		{ value: 'full', label: '100 %' }, { value: 'high', label: '80 to 99 %' }, { value: 'mid', label: '50 to 79 %' },
		{ value: 'low', label: 'Under 50 %' }, { value: 'none', label: 'No score' }
	]
};
// Its choices contain one another, so one at a time.
export const single: Facet[] = ['added'];

const fold = (s: string) => s.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase();
function matches(e: Entry, q: string): boolean {
	const it = e.item;
	return [it.title, it.original_title, e.show?.title, e.show?.original_title, ...e.facets.audio.map(langName)].some((s) => s && fold(s).includes(q));
}

export type Counts = Record<Facet, Record<string, number>>;
// The entries the filters keep, and per choice how many it would keep with the other filters.
export function applyFilters(entries: Entry[], filters: Filters, query: string): { kept: Entry[]; counts: Counts } {
	const q = fold(query.trim());
	const counts = Object.fromEntries(facets.map((f) => [f, {}])) as Counts;
	const active = facets.filter((f) => filters[f]?.length);
	const kept: Entry[] = [];
	const count = (e: Entry, f: Facet) => {
		for (const v of e.facets[f]) counts[f][v] = (counts[f][v] ?? 0) + 1;
	};
	for (const e of entries) {
		if (q && !matches(e, q)) continue;
		const out = active.filter((f) => !e.facets[f].some((v) => filters[f]!.includes(v)));
		if (!out.length) {
			kept.push(e);
			for (const f of facets) count(e, f);
		} else if (out.length === 1) count(e, out[0]);
	}
	return { kept, counts };
}

// ---- Views

export type Column = 'library' | 'type' | 'added' | 'images' | 'text' | 'audio' | 'track' | 'sync' | 'ai' | 'state' | 'logo' | 'link' | 'health' | 'checks' | 'updated' | 'hardlink' | 'size';
export const columnNames: Record<Column, string> = {
	library: 'Library', type: 'Type', added: 'Added', images: 'Images', text: 'Text', audio: 'Audio', track: '{lang} subtitle', sync: 'Sync',
	ai: 'Score', state: 'State', logo: 'Logo found', link: 'TMDB', health: 'Health', checks: 'Failing checks', updated: 'Updated', hardlink: 'Hard link', size: 'File size'
};
export type SortKey = 'title' | 'worst' | Column;
export type Sort = { by: SortKey; desc: boolean };
export type View = { id: string; name: string; filters: Filters; sort: Sort; columns: Column[]; compact: Column[]; facets: Facet[]; own?: boolean };

const titles = ['movie', 'show', 'collection'];
export const views: View[] = [
	{
		id: 'new', name: 'New this week', filters: { added: ['week'], type: ['movie', 'episode'] }, sort: { by: 'added', desc: true },
		columns: ['library', 'added', 'images', 'text', 'state'], compact: ['state'], facets: ['added', 'missing', 'library']
	},
	{
		id: 'subtitles', name: 'Subtitles to fix', sort: { by: 'worst', desc: false },
		filters: { state: ['missing', 'desync', 'low', 'unmeasured', 'progress', 'review', 'no_reference'], audio: [OTHER_AUDIO], type: ['movie', 'episode'] },
		columns: ['library', 'audio', 'track', 'sync', 'ai', 'state', 'updated'], compact: ['ai', 'state'], facets: ['state', 'library', 'audio']
	},
	{
		id: 'logos', name: 'Missing logo', filters: { missing: ['logo'], type: titles }, sort: { by: 'title', desc: false },
		columns: ['library', 'type', 'logo', 'added'], compact: ['logo'], facets: ['logo', 'library', 'type']
	},
	{
		id: 'unmatched', name: 'Unmatched on TMDB', filters: { link: ['suggested', 'unmatched', 'pending'], type: titles }, sort: { by: 'title', desc: false },
		columns: ['library', 'type', 'link', 'added'], compact: ['link'], facets: ['link', 'library', 'type']
	},
	{
		id: 'hardlink', name: 'No hard link', filters: { hardlink: ['unlinked'], type: ['movie', 'episode'] }, sort: { by: 'size', desc: true },
		columns: ['library', 'hardlink', 'size', 'added'], compact: ['hardlink', 'size'], facets: ['hardlink', 'library']
	},
	{
		id: 'all', name: 'Everything', filters: { type: titles }, sort: { by: 'added', desc: true },
		columns: ['library', 'images', 'text', 'state', 'link', 'health', 'added'], compact: ['health', 'state'], facets: ['type', 'library', 'missing']
	}
];

export const sameFilters = (a: Filters, b: Filters) =>
	facets.every((f) => (a[f] ?? []).toSorted().join() === (b[f] ?? []).toSorted().join());

// A view and what was changed on it, as a query string and back.
export function toQuery(view: View, filters: Filters, sort: Sort, query: string): URLSearchParams {
	const qs = new URLSearchParams({ view: view.id });
	for (const f of facets) {
		const now = filters[f] ?? [];
		if (now.toSorted().join() !== (view.filters[f] ?? []).toSorted().join()) qs.set(f, now.join(','));
	}
	if (sort.by !== view.sort.by || sort.desc !== view.sort.desc) qs.set('sort', (sort.desc ? '-' : '') + sort.by);
	if (query.trim()) qs.set('q', query.trim());
	return qs;
}
export function fromQuery(qs: URLSearchParams, all: View[]): { view: View; filters: Filters; sort: Sort; query: string } {
	const view = all.find((v) => v.id === qs.get('view')) ?? views[0];
	const filters: Filters = { ...view.filters };
	for (const f of facets) if (qs.has(f)) filters[f] = qs.get(f)!.split(',').filter(Boolean);
	const s = qs.get('sort');
	return { view, filters, sort: s ? { by: s.replace(/^-/, '') as SortKey, desc: s.startsWith('-') } : view.sort, query: qs.get('q') ?? '' };
}
/** The Library page on a view, with some of its filters changed. */
export function viewHref(id: string, filters: Filters = {}): string {
	const v = views.find((x) => x.id === id)!;
	return `/library?${toQuery(v, { ...v.filters, ...filters }, v.sort, '')}`;
}
/** The Library page showing one library, or the items failing a check in it. */
export const libraryHref = (library: string, check = '') =>
	`/library?${new URLSearchParams({ view: 'all', library, ...(check ? { check, type: '' } : {}) })}`;

// ---- Rows

// One line of the list: an item, or the episodes of one season kept by the filters.
export type Row = { key: string; entries: Entry[]; open: ListItem; title: string; detail: string; kids: number };

const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`;
export const seasonName = (n: number) => (n ? `S${n}` : 'Specials');

function itemRow(e: Entry, inShow = false): Row {
	const it = e.item;
	const base = { key: it.rating_key, entries: [e], open: it };
	switch (it.type) {
		case 'episode': {
			const code = episodeCode(it);
			return inShow ? { ...base, title: it.title, detail: code, kids: 0 } : { ...base, title: e.show?.title ?? it.title, detail: `${code} · ${it.title}`, kids: 0 };
		}
		case 'season': {
			const name = it.title || seasonName(it.season_index ?? 0);
			const detail = plural(e.subs.length, 'episode');
			return inShow ? { ...base, title: name, detail, kids: e.subs.length } : { ...base, title: e.show?.title ?? name, detail: `${name} · ${detail}`, kids: e.subs.length };
		}
		case 'show': return { ...base, title: it.title, detail: [it.year || '', plural(e.subs.length, 'episode')].filter(Boolean).join(' · '), kids: e.subs.length };
		case 'collection': return { ...base, title: it.title, detail: 'Collection', kids: 0 };
		default: return { ...base, title: it.title, detail: it.year ? String(it.year) : '', kids: 0 };
	}
}

// Several episodes of a season make one row, which opens on them.
export function toRows(entries: Entry[], isNew: boolean): Row[] {
	const seasons = new Map<string, Entry[]>();
	for (const e of entries) {
		if (e.item.type !== 'episode' || !e.season) continue;
		const l = seasons.get(e.season.rating_key);
		if (l) l.push(e);
		else seasons.set(e.season.rating_key, [e]);
	}
	const done = new Set<string>();
	const out: Row[] = [];
	for (const e of entries) {
		const group = e.item.type === 'episode' && e.season ? seasons.get(e.season.rating_key)! : [e];
		if (group.length < 2) {
			out.push(itemRow(e));
			continue;
		}
		const season = e.season!;
		if (done.has(season.rating_key)) continue;
		done.add(season.rating_key);
		out.push({
			key: `eps-${season.rating_key}`, entries: group, open: season, title: e.show?.title ?? season.title,
			detail: `${seasonName(season.season_index ?? 0)} · ${group.length} ${isNew ? 'new ' : ''}episodes`, kids: group.length
		});
	}
	return out;
}

const byNumber = (a: Entry, b: Entry) =>
	(a.item.season_index ?? 0) - (b.item.season_index ?? 0) || (a.item.episode_index ?? 0) - (b.item.episode_index ?? 0);

// What an opened row shows: its episodes; for a show, its seasons.
export function kidsOf(row: Row, entries: Entry[]): Row[] {
	if (row.entries.length > 1) return row.entries.toSorted(byNumber).map((e) => itemRow(e, true));
	const key = row.open.rating_key;
	return entries.filter((e) => e.item.parent_key === key).sort(byNumber).map((e) => itemRow(e, true));
}

export const imagesOf = (r: Row) => dedupe(r.entries.flatMap((e) => e.images));
export const textOf = (r: Row) => dedupe(r.entries.flatMap((e) => e.text));
export const subsOf = (r: Row) => (r.entries.length === 1 ? r.entries[0].subs : r.entries.flatMap((e) => e.subs));
function dedupe(list: Status[]): Status[] {
	return [...new Map(list.map((s) => [s.label, s])).values()].sort((a, b) => Number(b.tone === 'danger') - Number(a.tone === 'danger'));
}
// What a line lacks, the subtitle first.
export function problemsOf(r: Row, min: number): Status[] {
	const sub = subStatus(subsOf(r), min);
	return [...(sub && sub.tone !== 'ok' && sub.tone !== 'neutral' ? [sub] : []), ...imagesOf(r), ...textOf(r)];
}
export const audioOf = (r: Row) => [...new Set(subsOf(r).flatMap((s) => s.row.audio))].map(langName).join(', ');
export const addedOf = (r: Row) => Math.max(...r.entries.map((e) => e.item.added_at));
export function updatedOf(r: Row): number {
	const applied = subsOf(r).map((s) => (s.row.applied_at ? Date.parse(s.row.applied_at) / 1000 : 0));
	return Math.max(0, ...applied, ...r.entries.map((e) => e.item.updated_at));
}
// A figure of the one subtitle of a row; several have none.
export const syncOf = (r: Row) => {
	const subs = subsOf(r);
	const c = subs.length === 1 ? subs[0].row.check : null;
	return c && c.status === 'checked' ? c.score : null;
};
export const aiOf = (r: Row) => {
	const subs = subsOf(r);
	return subs.length === 1 ? (subs[0].row.ai_check?.score ?? null) : null;
};
export const healthOf = (r: Row) => (r.entries.length === 1 ? r.entries[0].item.score : null);
export const failingOf = (r: Row) => [...new Set(r.entries.flatMap((e) => e.item.failing))];

export const linksOfRow = (r: Row) => mergeLinks(r.entries.flatMap((e) => e.links ?? []));
/** The size of a line's files; with unlinkedOnly, of those without a hard link. */
export function sizeOf(r: Row, unlinkedOnly: boolean): number | null {
	const l = linksOfRow(r);
	return l ? (unlinkedOnly ? l.unlinkedSize : l.size) : null;
}

// The worst subtitle first: none, then the lowest sync, then what needs less.
const order: SubState[] = ['missing', 'desync', 'low', 'review', 'unmeasured', 'no_reference', 'progress', 'forced', 'synced', 'ignored'];
const severity = (r: Row) =>
	Math.min(9999, ...subsOf(r).map((s) => order.indexOf(s.state) * 1000 + (s.state === 'desync' ? (s.row.check?.score ?? 0) : s.state === 'low' ? (s.row.ai_check?.score ?? 0) : 0)));

export function sortRows(rows: Row[], sort: Sort, unlinkedOnly = false): Row[] {
	const libraryOf = (r: Row) => r.entries[0].library;
	const value: Record<SortKey, (r: Row) => number | string | null> = {
		title: (r) => r.title, library: libraryOf, type: (r) => r.open.type, audio: audioOf, track: (r) => trackLabel(subsOf(r)),
		link: (r) => r.open.link, logo: (r) => r.open.logo ?? '', checks: (r) => failingOf(r).length, added: addedOf, updated: updatedOf,
		sync: syncOf, ai: aiOf, health: healthOf, size: (r) => sizeOf(r, unlinkedOnly), hardlink: (r) => { const l = linksOfRow(r); return l ? linkOrder.indexOf(l.state) : null; }, images: (r) => -imagesOf(r).length, text: (r) => -textOf(r).length, state: severity, worst: severity
	};
	const get = value[sort.by] ?? value.title;
	const dir = sort.desc ? -1 : 1;
	return rows
		.map((r) => ({ r, v: get(r) }))
		.sort((a, b) => {
			if (a.v === null || b.v === null) return Number(a.v === null) - Number(b.v === null); // nothing to compare: last
			const c = typeof a.v === 'number' && typeof b.v === 'number' ? a.v - b.v : String(a.v).localeCompare(String(b.v));
			return c * dir || a.r.title.localeCompare(b.r.title) || a.r.detail.localeCompare(b.r.detail);
		})
		.map((x) => x.r);
}

// ---- What the selected items need

export type Needs = { subs: Sub[]; getSubs: Sub[]; logos: string[]; texts: { keys: string[]; count: number }; matches: string[]; titles: ListItem[]; ignored: Sub[] };
export function needsOf(entries: Entry[]): Needs {
	const subs = [...new Map(entries.flatMap((e) => e.subs).map((s) => [s.row.rating_key, s])).values()];
	const items = entries.map((e) => e.item);
	return {
		subs,
		getSubs: subs.filter((s) => s.state === 'missing' || s.state === 'desync' || s.row.state === 'error'),
		logos: [...new Set(entries.flatMap((e) => e.noLogo?.rating_key ?? []))],
		texts: {
			keys: items.filter(foreignText).map((it) => it.rating_key),
			count: items.reduce((n, it) => n + foreign.filter((c) => it.failing.includes(c)).length, 0)
		},
		matches: items.filter((it) => it.link === 'suggested').map((it) => it.rating_key),
		titles: items.filter((it) => titles.includes(it.type)),
		ignored: subs.filter((s) => s.row.state === 'ignored')
	};
}
/** Whether an item's text field is empty or not in the library's language. */
export const lacksText = (it: ListItem, field: string) =>
	it.failing.includes(`${field}_in_target_lang`) || it.failing.includes(`has_${field}`) || (field === 'title' && it.failing.includes('generic_title'));
