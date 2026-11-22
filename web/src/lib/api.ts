// Thin fetch wrapper for the Metadatarr API (same origin, cookie session).

export class ApiError extends Error {
	constructor(
		public status: number,
		message: string,
		public body: Record<string, unknown> = {}
	) {
		super(message);
	}
}

export async function api<T>(method: string, path: string, body?: unknown): Promise<T> {
	const res = await fetch(path, {
		method,
		headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body),
		credentials: 'same-origin'
	});
	const text = await res.text();
	const data = text ? JSON.parse(text) : {};
	if (!res.ok && res.status !== 202) {
		throw new ApiError(res.status, data.error ?? `HTTP ${res.status}`, data);
	}
	return data as T;
}

export type ServerView = { id: string; name: string; url: string; version: string };

export type Me = {
	authenticated: boolean;
	setup_required: boolean;
	user?: { username: string; thumb: string };
	server?: ServerView | null;
};

export type ServerInfo = {
	id: string;
	name: string;
	version: string;
	online: boolean;
	connections: number;
};

export type Library = {
	key: string;
	title: string;
	type: 'movie' | 'show';
	language: string;
	scanned_at: string | null;
	counts: Record<string, number>;
	health?: LibraryHealth;
};

export type Scan = {
	id: number;
	library_key: string;
	status: 'running' | 'completed' | 'failed' | 'cancelled';
	phase: 'plex' | 'tmdb' | 'fanart';
	message?: string;
	total: number;
	done: number;
	error?: string;
	started_at: string;
	finished_at?: string;
};

export type Setting = {
	key: string;
	description: string;
	secret: boolean;
	value: string | null;
	is_set: boolean;
	source: 'default' | 'db' | 'env';
	read_only: boolean;
	env?: string;
};

export type Candidate = {
	id: number;
	title: string;
	original_title: string;
	year: number;
	poster_path: string;
	popularity: number;
};

export type LinkStatus = 'linked' | 'suggested' | 'unmatched' | 'pending';

export type ItemView = {
	rating_key: string;
	type: 'movie' | 'show' | 'season' | 'collection';
	title: string;
	year: number;
	link: {
		status: LinkStatus;
		source: string;
		kind?: string;
		id?: number;
		url?: string;
		candidates?: Candidate[];
	};
};

export const tmdbImage = (path: string, size = 'w92') =>
	path ? `https://image.tmdb.org/t/p/${size}${path}` : '';

export type CheckView = {
	id: string;
	name: string;
	description: string;
	applies_to: string[];
	default_enabled: boolean;
	default_weight: number;
	enabled: boolean;
	weight: number;
};

export type HealthItem = ItemView & {
	library_key: string;
	parent_title?: string;
	season_index?: number;
	score: number | null;
	failing: string[];
	results: Record<string, 'pass' | 'fail'>; // per enabled check; absent: n/a
};
export type ScoreBucket = 'full' | 'high' | 'mid' | 'low' | 'none';

export type LibrarySummary = {
	library_language: string;
	target_language: string;
	effective_language: string;
	links: Record<string, number>;
	average_score: number | null;
	scored: number;
	failing: Record<string, number>;
	types: Record<string, { count: number; links: Record<string, number>; scores: Record<string, number> }>;
};

export const scoreClass = (s: number | null) =>
	s === null
		? 'badge-sticker bg-card text-ink'
		: s >= 80
			? 'badge-sticker bg-grass'
			: s >= 50
				? 'badge-sticker bg-sun'
				: 'badge-sticker bg-cherry';

export type TMDBImage = {
	type: string;
	file_path: string;
	lang: string;
	width: number;
	height: number;
	vote: number;
};

// A logo a provider offers for an item (Missing logos view, item detail).
export type LogoCandidate = {
	source: 'tmdb' | 'fanart';
	file_path?: string; // TMDB only
	url: string; // full size
	preview_url: string;
	lang: string;
	width: number;
	height: number;
	vote: number; // TMDB
	likes: number; // fanart.tv
};

export type FanartRef = { kind: 'movie' | 'tv' | 'collection'; id: string; url: string };

export const sourceLabel = { tmdb: 'TMDB', fanart: 'fanart.tv' } as const;

// The apply-route body for a logo candidate.
export const logoBody = (c: LogoCandidate) =>
	c.source === 'fanart' ? { kind: 'logo', source: 'fanart', url: c.url } : { kind: 'logo', file_path: c.file_path };

export type LogoBucket = 'in_language' | 'other_language' | 'none_on_tmdb' | 'not_linked';

export type LogoItem = {
	rating_key: string;
	library_key: string;
	type: 'movie' | 'show' | 'collection';
	title: string;
	year: number;
	has_poster: boolean;
	target_language: string;
	bucket: LogoBucket;
	link: ItemView['link'];
	fanart: FanartRef | null;
	logos: LogoCandidate[];
	logo_count: number;
};

export type LogoReport = {
	items: LogoItem[];
	total: number;
	counts: Record<LogoBucket, number>;
	libraries: { key: string; title: string; missing: number; fixable: number }[];
};

export type CheckResult = {
	id: string;
	name: string;
	weight: number;
	result: 'pass' | 'fail' | 'na';
};

export type Translation = { lang: string; region: string; title?: string; overview?: string; tagline?: string };

export type ItemDetail = {
	rating_key: string;
	library_key: string;
	library_title: string;
	type: 'movie' | 'show' | 'season' | 'collection';
	title: string;
	original_title: string;
	sort_title: string;
	summary: string;
	tagline: string;
	year: number;
	originally_available: string;
	content_rating: string;
	studio: string;
	season_index: number;
	genres: string[];
	guids: string[];
	images: string[];
	has_poster: boolean;
	has_background: boolean;
	has_logo: boolean;
	logo_preview: boolean;
	audio_languages: string[];
	subtitle_languages: string[];
	target_language: string;
	scanned_at: string;
	parent?: { rating_key: string; title: string };
	link: ItemView['link'];
	tmdb: {
		kind: string;
		id: number;
		season_number: number;
		url: string;
		title: string;
		original_title: string;
		original_language: string;
		year: number;
		target: Translation | null;
		languages: string[];
		images: Record<'poster' | 'backdrop' | 'logo', TMDBImage[]>;
		image_counts: Record<'poster' | 'backdrop' | 'logo', number>;
		fetched_at: string;
	} | null;
	fanart: (FanartRef & { found: boolean; logos: LogoCandidate[]; fetched_at: string }) | null;
	score: number | null;
	checks: CheckResult[];
	seasons?: HealthItem[];
};

export type LibraryHealth = {
	average_score: number | null;
	top_failing: { id: string; name: string; count: number }[];
};
