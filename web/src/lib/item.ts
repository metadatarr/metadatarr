// The item page (#267): its images, its texts and what to fix. No I/O here.
import { api, episodeCode, logoBody, sizeText, sourceLabel, tmdbImage, type AILogo, type ArtKind, type ItemDetail, type LogoCandidate, type Resolution } from '#lib/api.ts';
import { langName } from '#lib/flags.ts';
import type { Status } from '#lib/library.ts';

export const isVideo = (it: ItemDetail) => it.type === 'movie' || it.type === 'episode';
/** Seasons and episodes have a title, a summary and one image, and follow their show's match. */
export const isChild = (it: ItemDetail) => it.type === 'season' || it.type === 'episode';
export const nounOf = (it: ItemDetail) => (it.type === 'movie' ? 'film' : it.type);

export function titleOf(it: ItemDetail): string {
	if (it.type === 'season') return it.title || `Season ${it.season_index}`;
	return it.title;
}
/** The title with what it belongs to, for the tab and the status bar. */
export function fullTitle(it: ItemDetail): string {
	if (it.type === 'episode') return `${it.show?.title ?? ''} ${episodeCode(it)}`.trim();
	if (it.type === 'season') return [it.parent?.title, titleOf(it)].filter(Boolean).join(' · ');
	return it.year ? `${it.title} ${it.year}` : it.title;
}
export const failingChecks = (it: ItemDetail) => it.checks.filter((c) => c.result === 'fail').map((c) => c.id);

// ---- Texts

export type TextKey = 'title' | 'tagline' | 'summary' | 'original_title' | 'sort_title' | 'year';
export type TextField = {
	key: TextKey; label: string; value: string; tmdb: string; status: Status; needs: boolean;
	foreign: boolean; // not in the library language: it can be kept as it is
	kept: boolean; // the user keeps it (#285)
};
/** Keeps a title or summary as it is, or checks it again; gives the item back. */
export const setKept = async (key: string, field: string, keep: boolean) =>
	(await api<{ item: ItemDetail }>(keep ? 'PUT' : 'DELETE', `/api/items/${key}/kept/${field}`)).item;
export const aiFields: TextKey[] = ['title', 'tagline', 'summary'];

export function textFields(it: ItemDetail): TextField[] {
	const target = it.tmdb?.target;
	const failing = failingChecks(it);
	const field = (key: TextKey, label: string, value: string, tmdb: string): TextField => {
		const wanted = aiFields.includes(key);
		const kept = !!it.kept?.some((k) => k.field === key);
		const status: Status = kept
			? { tone: 'neutral', label: 'Kept by you' }
			: !value
				? wanted ? { tone: 'danger', label: 'Empty' } : { tone: 'neutral', label: 'Not set' }
			: failing.includes(`${key}_in_target_lang`)
				? { tone: 'warn', label: `Not in ${langName(it.target_language)}` }
				: key === 'title' && failing.includes('generic_title') ? { tone: 'warn', label: 'No real title' } : { tone: 'ok', label: 'Good' };
		return { key, label, value, tmdb, status, needs: wanted && !kept && status.tone !== 'ok', foreign: failing.includes(`${key}_in_target_lang`), kept };
	};
	const title = field('title', 'Title', it.title, target?.title || it.tmdb?.title || '');
	const summary = field('summary', 'Summary', it.summary, target?.overview ?? '');
	if (isChild(it)) return [title, summary];
	return [
		title,
		field('tagline', 'Tagline', it.tagline, target?.tagline ?? ''),
		summary,
		field('original_title', 'Original title', it.original_title, it.tmdb?.original_title ?? ''),
		field('sort_title', 'Sort title', it.sort_title, ''),
		field('year', 'Year', it.year ? String(it.year) : '', it.tmdb?.year ? String(it.tmdb.year) : '')
	];
}

// ---- Images

export type ImageKind = ArtKind | 'square';
type ItemImage = {
	kind: ImageKind;
	label: string;
	ratio: string; // the aspect-* class
	has: boolean;
	hidden: boolean; // in Plex, but its address is not known before the next scan
	size?: { width: number; height: number };
	res?: Resolution;
	status: Status;
};

const kinds: { kind: ImageKind; label: string; ratio: string }[] = [
	{ kind: 'poster', label: 'Poster', ratio: 'aspect-[2/3]' },
	{ kind: 'background', label: 'Background', ratio: 'aspect-video' },
	{ kind: 'logo', label: 'Logo', ratio: 'aspect-[5/2]' },
	{ kind: 'square', label: 'Square art', ratio: 'aspect-square' }
];

export function imagesFor(it: ItemDetail): ItemImage[] {
	const has = { poster: it.has_poster, background: it.has_background, logo: it.has_logo, square: it.has_square_art };
	return kinds.filter((k) => !isChild(it) || k.kind === 'poster').map((k) => {
		const res = k.kind === 'square' ? undefined : it.resolution?.[k.kind];
		return {
			...k, ...(it.type === 'episode' ? { label: 'Thumbnail', ratio: 'aspect-video' } : {}),
			has: has[k.kind], hidden: k.kind === 'logo' && it.has_logo && !it.logo_preview, res,
			size: k.kind === 'square' ? undefined : it.image_sizes?.[k.kind],
			status: !has[k.kind] ? { tone: 'danger', label: 'Missing' } : res?.low ? { tone: 'warn', label: 'Too small' } : { tone: 'ok', label: 'Good' }
		};
	});
}

/** An image of the item as Plex has it; the scan's date refreshes the browser's copy after an edit. */
export const plexImage = (it: ItemDetail, kind: ImageKind, width: number) =>
	`/api/items/${it.rating_key}/image/${kind}?w=${width}&v=${encodeURIComponent(it.scanned_at)}`;
export const aiLogoURL = (it: ItemDetail, id: string) => `/api/items/${it.rating_key}/ai/logos/${id}`;

/** An image to choose. */
export type Choice = {
	id: string;
	source: 'plex' | 'tmdb' | 'fanart' | 'ai';
	thumb: string;
	src: string; // full size
	lang: string | null; // "" = no text, null = not known
	width: number; // 0 = not known
	height: number;
	small: boolean;
	likes?: number;
	body: unknown; // of PUT /api/items/{key}/artwork
	from?: Record<string, string>; // as the model's starting point
	ai?: AILogo;
};
export const sourceName = { ...sourceLabel, ai: 'AI' };
export const langText = (lang: string | null) => (lang === null ? 'Language not known' : lang ? langName(lang) : 'No text');
export const sizeOf = (c: { width: number; height: number }) => (c.width ? sizeText(c).replace('×', ' × ') : 'Size not known');

function logoChoice(c: LogoCandidate, kind: 'logo' | 'square', small: boolean): Choice {
	const id = `${c.source}:${c.file_path ?? c.id ?? c.url}`;
	return {
		id, source: c.source, thumb: c.preview_url, src: c.url, lang: c.lang_unknown ? null : c.lang, width: c.width, height: c.height, small,
		likes: c.source === 'fanart' ? c.likes : undefined,
		body: kind === 'square' ? { kind, source: 'fanart', url: c.url } : logoBody(c),
		from: c.source === 'fanart' ? { source: 'fanart', url: c.url } : undefined
	};
}

/** Every image the sources have for it, the best first. */
export function choicesFor(it: ItemDetail, kind: ImageKind): Choice[] {
	const res = kind === 'square' ? undefined : it.resolution?.[kind];
	const small = (w: number, h: number) => !!w && !!h && (res ? w < res.min_width || h < res.min_height : kind === 'logo' && w < 800);
	const tmdbType = ({ poster: 'poster', background: 'backdrop', logo: 'logo', square: null } as const)[kind];
	const tmdb = (tmdbType ? (it.tmdb?.images[tmdbType] ?? []) : []).map((im): Choice => ({
		id: `tmdb:${im.file_path}`, source: 'tmdb', thumb: tmdbImage(im.file_path, kind === 'background' ? 'w500' : 'w342'), src: tmdbImage(im.file_path, 'original'),
		lang: im.lang, width: im.width, height: im.height, small: small(im.width, im.height),
		body: { kind, file_path: im.file_path }, from: { source: 'tmdb', file_path: im.file_path }
	}));
	if (kind === 'square') return (it.fanart?.squares ?? []).map((c) => logoChoice(c, kind, false));
	if (kind !== 'logo') return tmdb;
	const others = [...(it.fanart?.logos ?? []), ...(it.plex_logos ?? [])].map((c) => logoChoice(c, kind, small(c.width, c.height)));
	const rank = (c: Choice) => (c.lang === it.target_language ? 0 : c.lang === '' ? 2 : c.lang === null ? 4 : 6) + Number(c.small);
	return [...tmdb, ...others].sort((a, b) => rank(a) - rank(b));
}
export const aiChoice = (it: ItemDetail, l: AILogo): Choice => ({
	id: `ai:${l.id}`, source: 'ai', thumb: aiLogoURL(it, l.id), src: aiLogoURL(it, l.id), lang: l.mode === 'upscale' ? null : it.target_language,
	width: l.width, height: l.height, small: false, body: { kind: 'logo', source: 'ai', id: l.id }, ai: l
});

/** The one to propose: the sharper version of a small image, else the first that is large enough. */
export function bestOf(it: ItemDetail, kind: ImageKind, all: Choice[]): Choice | undefined {
	const s = kind === 'square' ? undefined : it.resolution?.[kind];
	if (s?.low) return s.suggestion && all.find((c) => c.id === `${s.suggestion!.source}:${s.suggestion!.file_path ?? s.suggestion!.url}`);
	return all.find((c) => !c.small) ?? all[0];
}
/** "4 on TMDB, 2 on fanart.tv" */
export function whereFrom(all: Choice[]): string {
	return (['tmdb', 'fanart', 'plex'] as const).flatMap((s) => {
		const n = all.filter((c) => c.source === s).length;
		return n ? [`${n} ${s === 'plex' ? 'offered by Plex' : `on ${sourceName[s]}`}`] : [];
	}).join(', ');
}
export const chooseHref = (it: ItemDetail, kind: ImageKind) => `/items/${it.rating_key}/images/${kind}`;
/** "Choose a poster", "Choose square art" */
export const chooseLabel = (im: ItemImage) => `Choose ${im.kind === 'square' ? '' : 'a '}${im.label.toLowerCase()}`;
export const matchHref = (key: string) => `/items/${key}/match`;
