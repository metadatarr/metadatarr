// Thin fetch wrapper for the Metadatarr API (same origin, cookie session).

import type { CallSummary, JobCalls } from '#lib/calls.ts';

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
	let data: ReturnType<typeof JSON.parse> = {};
	try {
		data = text ? JSON.parse(text) : {};
	} catch {
		// Not JSON: an error page from a proxy in front of Metadatarr, or the server is down (#107).
		const proxy = /^\s*<(!doctype|html)/i.test(text);
		throw new ApiError(res.status, proxy
			? `The server answered HTTP ${res.status} with a web page instead of data (a proxy in front of Metadatarr, or Metadatarr is restarting): try again in a moment`
			: `The server answered HTTP ${res.status} with something that isn't data: try again in a moment`, {});
	}
	if (!res.ok && res.status !== 202) {
		throw new ApiError(res.status, data.error ?? `HTTP ${res.status}`, data);
	}
	return data as T;
}

type ServerView = { id: string; name: string; url: string; version: string };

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
	target_language: string; // the language you chose for the checks, "" = Plex's
	effective_language: string; // the one they use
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
	default?: string;
	options?: 'ai_models'; // picked from the AI endpoint's model list
};

// AI assist (OpenRouter).
export type AICase = 'translate' | 'web' | 'draft' | 'logo' | 'subtitle' | 'subtitle_prepare' | 'subtitle_translate' | 'subtitle_review' | 'subtitle_escalate' | 'image_text';

// models: each case's effective model (a step under the Saver mix: the mix's model);
// replaced: a case whose configured model OpenRouter no longer lists -> that model (#81).
export type AIStatus = { configured: boolean; web_search: boolean; models?: Record<AICase, string>; replaced?: Partial<Record<AICase, string>> | null;
	costs?: Partial<Record<AIDraft['basis'] | 'logo', number>> }; // what one costs on average, once some were made

export type AIModel = {
	id: string;
	name: string;
	context_length: number;
	pricing: { prompt?: string; completion?: string; image?: string; request?: string; web_search?: string; input_cache_read?: string };
	architecture: { input_modalities: string[] | null; output_modalities: string[] | null };
	batch?: { prompt?: string; completion?: string }; // the price of its OpenRouter batch variant (#40)
};

// A logo made by the logo model from a reference (a logo or the poster), as a transparent PNG.
export type AILogo = {
	id: string;
	mode: 'upscale' | 'translate' | 'poster';
	text?: string; // translated and poster logos
	enlarged?: number; // factor the model's logo was enlarged by to reach the minimum size
	source: 'plex' | 'tmdb' | 'fanart';
	source_width: number;
	source_height: number;
	width: number;
	height: number;
	model: string;
	cost: number;
	created_at: string;
};

export type AIDraft = {
	field: 'summary' | 'tagline' | 'title';
	lang: string;
	text: string;
	not_found: boolean;
	basis: 'translation' | 'web' | 'metadata';
	source_lang?: string;
	model: string;
	citations: { title: string; url: string }[];
	unverified: boolean;
	cost: number;
	cached: boolean;
	created_at: string;
};

// Input/output price per million tokens, from OpenRouter's per-token decimal strings.
export function modelPrice(m: AIModel): string {
	const per1M = (v?: string) => {
		const n = Number(v);
		if (!v || !Number.isFinite(n)) return '';
		const x = n * 1e6;
		return '$' + (x === 0 ? '0' : x.toFixed(x < 0.1 ? 3 : 2));
	};
	const p = per1M(m.pricing.prompt);
	const c = per1M(m.pricing.completion);
	if (p === '$0' && c === '$0') return 'free';
	const batch = m.batch ? ` (batch ${per1M(m.batch.prompt) || '?'}/${per1M(m.batch.completion) || '?'})` : '';
	return p || c ? `${p || '?'}/${c || '?'} per M${batch}` : '';
}

export type Candidate = {
	id: number;
	title: string;
	original_title: string;
	year: number;
	poster_path: string;
	popularity: number;
	overview?: string;
};

type LinkStatus = 'linked' | 'suggested' | 'unmatched' | 'pending';

type ItemType = 'movie' | 'show' | 'season' | 'collection' | 'episode';

type ItemView = {
	rating_key: string;
	type: ItemType;
	title: string;
	year: number;
	link: {
		status: LinkStatus;
		source: string;
		kind?: string;
		id?: number;
		episode_number?: number;
		url?: string;
		candidates?: Candidate[];
	};
};

export const tmdbImage = (path: string, size = 'w92') =>
	path ? `https://image.tmdb.org/t/p/${size}${path}` : '';

export type Size = { width: number; height: number };

// Plex artwork kinds measured by the scan.
export type ArtKind = 'poster' | 'background' | 'logo';

export type CheckView = {
	id: string;
	name: string;
	description: string;
	applies_to: string[];
	default_enabled: boolean;
	default_weight: number;
	severity?: 'warning'; // a failure is shown as a warning
	image_kind?: ArtKind; // resolution checks
	default_min_size?: Size;
	enabled: boolean;
	weight: number;
	min_size?: Size; // resolution checks: 0 = any
};

// A measured Plex image against its resolution check.
export type Resolution = Size & {
	min_width: number;
	min_height: number;
	low: boolean; // smaller than the minimum: may look pixelated
	sharper: number; // TMDB / fanart.tv images that meet the minimum
	suggestion?: LogoCandidate; // item detail: the best sharper image
};

export const sizeText = (s: { width: number; height: number }) => `${s.width}×${s.height}`;
export const minText = (r: Resolution) =>
	r.min_width && r.min_height
		? `${r.min_width}×${r.min_height}`
		: r.min_height
			? `${r.min_height} px tall`
			: `${r.min_width} px wide`;

// One item of GET /api/items, the whole library list; also a show's seasons and a season's episodes.
export type ListItem = {
	rating_key: string;
	library_key: string;
	parent_key?: string; // a season's show, an episode's season
	type: ItemType;
	title: string;
	original_title?: string;
	year?: number;
	season_index?: number;
	episode_index?: number;
	scanned_at: string;
	added_at: number; // Unix time, 0 = unknown
	updated_at: number;
	link: LinkStatus;
	score: number | null;
	failing: string[];
	logo?: LogoBucket; // no logo in Plex: what can be found
	missing_episodes?: number; // seasons in a show's detail: aired TMDB episodes not in Plex
	kept?: boolean; // a text the user keeps out of the library language (#285)
};

type TMDBImage = {
	type: string;
	file_path: string;
	lang: string;
	width: number;
	height: number;
	vote: number;
};

// A logo a provider offers for an item.
export type LogoCandidate = {
	source: 'tmdb' | 'fanart' | 'plex';
	file_path?: string; // TMDB only
	id?: string; // Plex only: the option's ratingKey
	provider?: string; // Plex only: the agent that offered it, if Plex says
	url: string; // full size (Plex: through the image proxy)
	preview_url: string;
	lang: string;
	lang_unknown?: boolean; // Plex never says which language a logo is in
	width: number; // 0 = unknown (Plex)
	height: number;
	vote: number; // TMDB
	likes: number; // fanart.tv
};

type FanartRef = { kind: 'movie' | 'tv' | 'collection'; id: string; url: string };

export const sourceLabel = { tmdb: 'TMDB', fanart: 'fanart.tv', plex: 'Plex' } as const;

// The apply-route body for a logo candidate.
export const logoBody = (c: LogoCandidate) =>
	c.source === 'fanart'
		? { kind: 'logo', source: 'fanart', url: c.url }
		: c.source === 'plex'
			? { kind: 'logo', source: 'plex', id: c.id }
			: { kind: 'logo', file_path: c.file_path };

export type LogoBucket = 'in_language' | 'other_language' | 'none_on_tmdb' | 'not_linked';

export type CheckResult = {
	id: string;
	name: string;
	weight: number;
	result: 'pass' | 'fail' | 'na';
	severity?: 'warning';
};

export type Translation = { lang: string; region: string; title?: string; overview?: string; tagline?: string };

export type ItemDetail = {
	rating_key: string;
	library_key: string;
	library_title: string;
	type: ItemType;
	title: string;
	original_title: string;
	sort_title: string;
	summary: string;
	tagline: string;
	year: number;
	originally_available: string;
	content_rating: string;
	studio: string;
	season_index: number; // an episode's season number
	episode_index: number;
	genres: string[];
	guids: string[];
	images: string[];
	has_poster: boolean;
	has_background: boolean;
	has_logo: boolean;
	logo_preview: boolean;
	has_square_art: boolean;
	image_sizes: Partial<Record<ArtKind, Size>>;
	resolution: Partial<Record<ArtKind, Resolution>>;
	audio_languages: string[];
	subtitle_languages: string[];
	target_language: string;
	scanned_at: string;
	parent?: { rating_key: string; title: string };
	show?: { rating_key: string; title: string }; // an episode's show (parent is its season)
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
	fanart: (FanartRef & { found: boolean; logos: LogoCandidate[]; squares: LogoCandidate[]; fetched_at: string }) | null;
	plex_logos: LogoCandidate[]; // logos Plex's agents offer (items without a logo)
	score: number | null;
	checks: CheckResult[];
	kept?: { field: 'title' | 'summary'; text: string; kept_at: string }[]; // texts the user keeps (#285)
	seasons?: ListItem[];
	episodes?: ListItem[]; // a season's
	missing_episodes?: MissingEpisode[]; // a season's aired TMDB episodes not in Plex
	missing_count?: number; // seasons and shows
};

// Files without a hard link (#287). A file's state, or an item's: the first of
// these that one of its files has.
export type LinkState = 'unlinked' | 'missing' | 'unchecked' | 'ignored' | 'linked';
export type FileLink = { path: string; size: number; links: number; state: LinkState; ignored_at?: string; folder?: string };
export type LinkSummary = {
	state: LinkState;
	files: number;
	unlinked_files: number;
	size: number;
	unlinked_size: number;
	paths?: string[]; // the files without a hard link
};
export type LinkRow = { rating_key: string; path: string };
export type MediaFolder = { library: string; path: string; found: boolean; files: number; unlinked: number };
export type HardlinkStatus = { active: boolean; checking: boolean; checked_at?: string; folders: MediaFolder[]; unlinked: number };

// What Metadatarr did for an item, from what it keeps (GET /api/items/{key}/history).
export type HistoryEvent = {
	at: string;
	kind: 'draft' | 'saved' | 'checked' | 'ai_check' | 'job' | 'text' | 'logo' | 'bulk';
	text: string;
	cost?: number;
	href?: string;
	lang?: string;
};

type MissingEpisode = { season: number; number: number; title: string; air_date: string };

// "S01E05": an episode's number in its show.
export const episodeCode = (it: { season_index?: number; episode_index?: number }) =>
	`S${String(it.season_index ?? 0).padStart(2, '0')}E${String(it.episode_index ?? 0).padStart(2, '0')}`;

type LibraryHealth = {
	average_score: number | null;
	top_failing: { id: string; name: string; count: number }[];
};

export type VersionInfo = { version: string; commit: string; date: string };

type ReleaseLink = { label: string; url: string; kind: 'pr' | 'issue' | 'commit' };
type ReleaseChange = { scope?: string; text: string; breaking?: boolean; links?: ReleaseLink[] };
export type Release = {
	version: string;
	date: string;
	url: string;
	sections: { title: string; changes: ReleaseChange[] }[];
};
export type ReleaseNotes = { current: string; repo_url: string; releases: Release[] };

// Plex webhook (#9): path holds the secret; last_event is the last event received.
export type WebhookInfo = { path: string; last_event?: string; last_event_at?: string; queued: number };

// Subtitles of an item (#105). Times are in milliseconds.
export type Cue = { start: number; end: number; text: string };
export type SubtitleStream = {
	id: number;
	part_id: number;
	language: string;
	title: string;
	codec: string;
	forced: boolean;
	hearing_impaired: boolean;
	selected: boolean;
	kind: 'external' | 'embedded' | 'image'; // embedded: read out of the MKV/MP4 file
	readable: boolean;
	timing_only?: boolean; // PGS in an MKV: a reference for its timing, no text (#67)
	ai_text?: boolean; // PGS whose text was read by AI (#104): a text reference
	reading?: number; // % of the whole-file read of an embedded track, while it runs
	can_auto_sync: boolean; // Plex can re-time it from its voice-activity analysis ("Plex sync")
};
type SubtitleFit = { ratio: number; fps: string; segments: { from: number; at: number; offset: number }[] };
export type SubtitleDraft = {
	id: string;
	lang: string;
	source: string;
	reference_id: number;
	reference?: Cue[];
	raw?: Cue[];
	cues?: Cue[];
	fit: SubtitleFit;
	plex_stream_id: number;
	raw_stream_id: number; // Plex's raw download, for a draft from its own search
	ai_mismatches: string[]; // line texts the AI match check flagged (#20)
	ai_checked_at: string; // '' = never checked
	saved_at: string;
	// Origin (#100): who wrote it to Plex, its AI checks score (-1: none), when you checked it.
	written_by: '' | 'you' | 'ai_checks';
	ai_score: number;
	checked_at: string;
	// The AI fix of the doubtful lines (#155): its changes, cost and model ('' = never run).
	ai_fixes?: SubtitleFix[];
	ai_fix_cost?: number;
	ai_fix_model?: string;
	created_at: string;
	updated_at: string;
};
// One change (or verdict) of the AI fix: the lines it replaced and put in their place.
export type SubtitleFix = { id: number; kind: 'ok' | 'retime' | 'rewrite' | 'add' | 'wrong'; why: string; refs: number[]; before: Cue[]; after: Cue[] };
// A row of a download's review (#155): reference lines and draft lines that say the same thing.
export type SubtitleRow = { start: number; refs: number[]; cues: number[]; issues: string[]; fix: number; fix_kind: SubtitleFix['kind'] | ''; doubt: boolean };
// Whether the AI fix is offered for a draft, and its estimate (cost -1: price unknown).
export type SubtitleFixEstimate = { offered: boolean; reason: string; rows: number; requests: number; model: string; cost: number };
type SubtitleReport = {
	score: number;
	coverage: number;
	matched: number;
	cues: { match: number; issues: string[] }[];
	ref_matched: boolean[];
	issues: Record<string, number>;
};
export type SubtitleDraftView = {
	draft: SubtitleDraft & { reference: Cue[]; raw: Cue[]; cues: Cue[] };
	analysis: SubtitleReport;
	rows?: SubtitleRow[];
	fix?: { fixed: number; ok: number; wrong: number; failed: number; cost: number; model: string }; // after an AI fix
	fit_label: string;
	threshold: number;
	poor: boolean;
	// Set when there is no reference: the subtitle is judged on the film's length instead (ms).
	length?: { last_end: number; film: number; ok: boolean; reason?: string };
	downloads_left?: number; // OpenSubtitles.com quota left after this download
	// Set when the draft was made with Plex sync (#114): its score, ours (when
	// there is a reference) and whether Plex changed the timing at all.
	// plex: absent without a reference; then names (right-film check), shift_ms and validated (#73).
	plex_sync?: { plex?: number; ours?: number; changed: boolean; names?: NameMatch; shift_ms?: number; validated?: boolean };
	merged_from?: number; // the reference's cue count when roll-up captions were merged into lines (0: not)
	lyrics?: number; // lines of song lyrics (♪) kept as they are, not translated
	match?: { checked: number; mismatches: number; model: string; cost: number }; // an AI match check
};
// The expected size and cost of an AI translation of the reference (#40),
// step by step; costs -1: the model's price is unknown. Reasoning tokens are not counted.
type AIStepEstimate = {
	step: AIStep;
	model: string;
	reasoning: string;
	requests: number;
	input_tokens: number;
	cached_tokens: number;
	output_tokens: number;
	cost: number;
	batch_cost: number;
	has_batch: boolean; // the model has a batch variant (else batch costs the same)
	reused?: boolean; // a bible made for another episode of the show is reused
	calibrated: number; // finished jobs of this step and model that corrected the token counts (0: raw estimate)
};
export type SubtitleAIEstimate = {
	// cues: lines given; sent: with a letter (sent to the model); wordless: kept as they are.
	estimate: { cues: number; sent: number; wordless: number; steps: AIStepEstimate[]; cost: number; batch_cost: number; cached: boolean };
	reference_id: number;
	reference_lang: string;
	merged_from: number; // the reference's cue count when it was roll-up captions merged into lines, else 0
	lyrics: number; // lines of song lyrics (♪) kept as they are: estimate.cues counts the others
	mode: 'now' | 'batch'; // the default mode: the preset's Batch API (#180)
	// The preset it is priced with (#180): the plan's choice, else the show's or film's, else the default.
	preset?: { id: number; name: string; own: boolean; chosen: boolean; steps: AIPresetSteps; owner: { rating_key: string; title: string; type: string } };
};

// AI translation presets (#180, storyboard page 14).
export type AIPresetSteps = Partial<Record<AIStep, AIStepConfig>>;
type AIPresetUse = { rating_key: string; title: string; type: string; preset_id: number };
// Cost of a typical episode (600 lines): cost/batch_cost with the season bible made,
// bible/bible_batch added for the first episode of a season.
type AIPresetEstimate = { cost: number; batch_cost: number; bible: number; bible_batch: number };
export type AIPreset = {
	id: number;
	name: string;
	is_default: boolean;
	steps: AIPresetSteps;
	batch: boolean;
	used_by: AIPresetUse[];
	estimate?: AIPresetEstimate;
};
export type ItemAIPreset = { preset: AIPreset; own_preset_id: number; owner: { rating_key: string; title: string; type: string }; estimate?: AIPresetEstimate };

// AI translation jobs (#40).
export type AIStep = 'prepare' | 'translate' | 'review' | 'escalate';
export const aiSteps: AIStep[] = ['prepare', 'translate', 'review', 'escalate'];
export type AIJob = {
	id: number;
	rating_key: string;
	reference_id: number;
	lang: string;
	kind: 'subtitle_translation' | 'subtitle_lab'; // a lab test translates a sample and makes no draft
	mode: 'now' | 'batch';
	state: 'running' | 'ready' | 'failed' | 'cancelled';
	step: AIStep | 'listen' | 'correct' | 'ready';
	title: string;
	steps: Partial<Record<AIStep | 'listen' | 'correct', AIStepConfig>>;
	estimate: number;
	cost: number; // spent: reported, or the batch's cost shared out
	est_cost: number; // the same requests at the listed prices
	error: string;
	draft_id: string;
	batch?: string; // jobs started together from one plan (#157)
	preset?: string; // the preset it ran with (#180); steps hold its values at Start
	// A finished translation (#138): where its subtitle is, read from its draft.
	outcome?: 'uploaded' | 'in_review' | 'discarded';
	written_by?: 'you' | 'ai_checks';
	ai_score?: number; // the AI checks score it was written with
	created_at: string;
	updated_at: string;
	step_done: number;
	step_total: number;
	// Detail only: started to be written to Plex on its own, its AI checks
	// score and the minimum, and why it waits in review.
	auto_write?: boolean;
	checks_score?: number;
	checks_min?: number;
	held?: string;
	bible?: string;
	flags: { n: number; issues: string[] }[] | null;
	corrections: { n: number; step: AIStep; before: string; after: string; why: string }[] | null;
	log: { at: string; msg: string }[] | null;
	calls?: CallSummary; // where its OpenRouter requests are (#199), Jobs list only
	audio?: AIJobAudio; // a subtitle made from the audio (#239)
};
// What a job made from the audio heard and corrected (#239, storyboard 19).
// A draft made by an AI job: translated from a track, or made from the audio (#239).
export const isAudioSource = (source: string) => source.startsWith('AI from the audio');
export const isAISource = (source: string) => source.startsWith('AI translation') || isAudioSource(source);
type AIJobAudio = {
	lang: string;
	stream: number;
	seconds: number;
	outputs: ('target' | 'audio')[];
	lines: number;
	doubtful: number;
	flags: Record<string, number>;
	name_fixes: Record<string, string> | null;
	fixed: number;
	dropped: number;
	timing: number;
};
type AudioTrack = { id: number; language: string; codec?: string; channels: number; title?: string; default?: boolean };
export type AudioEstimate = {
	estimate: {
		cues: number; sent: number; wordless: number; steps: (Omit<AIStepEstimate, 'step'> & { step: string })[];
		cost: number; batch_cost: number; cached: boolean; lines: number; minutes: number; translated: boolean;
	};
	audio: { tracks: AudioTrack[]; stream: number; language: string; original_language: string; seconds: number; version: number };
	outputs: ('target' | 'audio')[];
	lang: string;
	same_language: boolean;
	mode: 'now' | 'batch';
	preset?: SubtitleAIEstimate['preset'];
};
export type AIJobRequest = {
	id: number;
	step: AIStep;
	chunk: number;
	attempt: number;
	nums: number[];
	model: string;
	reasoning: string;
	max_tokens: number;
	state: 'pending' | 'submitted' | 'done' | 'failed';
	batch_id: string;
	provider: string;
	user: string;
	answer: string;
	prompt_tokens: number;
	cached_tokens: number;
	cache_write_tokens: number;
	output_tokens: number;
	reasoning_tokens: number;
	est_cost: number;
	cost: number;
	error: string;
	created_at: string;
	finished_at: string;
};
type AIJobBatch = { id: string; model: string; state: string; provider: string; requests: number; cost: number; submitted_at: string; finished_at: string };
export type AIJobDetail = { job: AIJob; requests: AIJobRequest[]; batches: AIJobBatch[]; prefix: string; calls?: JobCalls };
// The jobs one plan started (#157) with their OpenRouter calls (#199).
export type AIJobGroup = { jobs: AIJob[]; calls: JobCalls };
// The AI translation plan kept on the server (#222, storyboard page 18): priced in the
// background, listed on Jobs until it is started or discarded.
type PlanGroup = {
	key: string; // the show's or film's rating key
	title: string;
	type: string;
	preset_id: number;
	name: string;
	steps: AIPresetSteps;
	n: number;
	cost: number;
	chosen: boolean; // a preset picked for this job only
	batch: boolean;
};
export type TranslatePlan = {
	id: string;
	state: 'pricing' | 'priced' | 'starting' | 'started';
	lang: string;
	items: number;
	priced: number; // looked at so far
	groups: PlanGroup[];
	skipped: string[];
	pgs: number;
	pgs_cost: number;
	total: number;
	projected: number;
	all_batch: boolean;
	none_batch: boolean;
	failed: string[];
	started: number;
	created_at: string;
	priced_at?: string;
	start?: { review_all: boolean; read_pgs: boolean; limit: number; over?: number }; // "start when priced"
};
export type AIJobList = { jobs: AIJob[]; others: OtherJob[]; plans: TranslatePlan[]; running: number; spent_month: number; balance: number | null };
// Background work listed beside the AI translations (#59): the Find subtitles run and the batch action.
export type OtherJob = {
	kind: 'find_subtitles' | 'bulk' | 'ai_check' | 'import_subtitles';
	title: string;
	state: 'running' | 'ready';
	step: string;
	until?: string; // a quota pause ends then
	href: string; // its page
	updated_at: string;
	items: number;
	done: number; // of total, while it runs
	total: number;
	waiting?: boolean; // finished, with something for you to review (#157)
};

// Translation lab (#42): variants of the AI translation tried on a sample.
export type AIStepConfig = { model: string; reasoning: string; scope?: 'doubtful' | 'flagged' | 'all' }; // model '' = off; reasoning '' = the model's default
export type LabVariant = { name: string; steps: Partial<Record<AIStep, AIStepConfig>>; job_id?: number; estimate?: SubtitleAIEstimate['estimate'] };
export type LabRun = {
	id: number;
	rating_key: string;
	title: string;
	reference_id: number;
	lang: string;
	from: number;
	to: number;
	total: number;
	human_id: number;
	mode: 'now' | 'batch';
	new_bible: boolean;
	variants: LabVariant[];
	created_at: string;
	states?: (AIJob['state'] | 'gone')[];
	costs?: number[];
};
export type LabEstimate = {
	from: number;
	to: number;
	total: number;
	reference_id: number;
	reference_lang: string;
	human_lines: number; // sample cues the human subtitle has a line for; -1: no human subtitle
	estimates: SubtitleAIEstimate['estimate'][];
};
type LabStep = {
	step: AIStep;
	model: string;
	reasoning: string;
	requests: number;
	prompt_tokens: number;
	cached_tokens: number;
	output_tokens: number;
	reasoning_tokens: number;
	cost: number;
	est_cost: number;
	estimate: number; // before the run, in its mode; -1 unknown
	reused?: boolean;
};
export type LabResult = {
	name: string;
	job: AIJob | null; // null: the job is gone
	seconds: number;
	steps: LabStep[];
	estimate: number;
	retries: number;
	shifted: number;
	flags_translate: number; // -1: not there yet
	flags_end: number;
	corrections: number;
	reasons: { reason: string; count: number }[];
	chrf: number; // 0–100 vs the human subtitle; -1 none
	texts: string[];
};
export type LabRunDetail = { run: LabRun; source: string[]; human: string[]; results: LabResult[] };

// usd prints a cost: -1 is unknown, tiny amounts keep two significant digits.
export const usd = (n: number) => (n < 0 ? 'unknown' : n === 0 ? '$0' : n < 0.01 ? `$${n.toPrecision(2)}` : `$${n.toFixed(2)}`);
/** A size in bytes, as people read it: "58.2 GB". */
export const bytes = (n: number) => {
	const unit = n >= 1e12 ? 'TB' : n >= 1e9 ? 'GB' : n >= 1e6 ? 'MB' : 'KB';
	const v = n / { TB: 1e12, GB: 1e9, MB: 1e6, KB: 1e3 }[unit];
	const digits = v < 100 ? 1 : 0;
	return `${v.toLocaleString(undefined, { maximumFractionDigits: digits, minimumFractionDigits: digits })} ${unit}`;
};

// A subtitle to try (#108): from Plex's own search or OpenSubtitles.com.
export type SubtitleCandidate = {
	source: 'plex' | 'opensubtitles';
	id: string;
	release: string;
	provider?: string;
	hash_match: boolean;
	fps?: number;
	fps_match: number; // 1 same as the movie, -1 different, 0 unknown
	downloads: number; // Plex: its score
	hearing_impaired: boolean;
	machine_made: boolean;
	similarity: number;
	name_check?: 'same' | 'other'; // what the release name says about the item (#88), with name_says
	name_says?: string;
};
export type SubtitleCandidates = {
	candidates: SubtitleCandidate[];
	errors: Partial<Record<'plex' | 'opensubtitles', string>>;
	release: string;
	fps: number;
	opensubtitles: boolean;
	quota: { allowed: number; remaining: number; reset_time?: string } | null;
	query?: string; // a search by hand (#174): the words searched
};
export type SubtitleInfo = {
	lang: string;
	ai_check?: SubtitleAICheck | null; // the ✦ AI check of a track still in Plex (#157)
	target_language: string;
	streams: SubtitleStream[];
	files: string[]; // the media files' names (not paths), one per version
	reference_id: number;
	has_lang: boolean;
	drafts: SubtitleDraft[];
	threshold: number;
	voice_activity: boolean; // Plex has analysed the voice of a version ("Plex sync" possible)
	// An item Plex holds more than once (#121): each file, for the version switch.
	versions?: { resolution: string; file: string; part_ids: number[] }[];
	validated: number; // the track in lang validated without a reference (0: none)
};

// Right-film check without a reference (#73): mentions of the TMDB character names.
type NameMatch = {
	verdict: 'right' | 'wrong' | 'unknown';
	names: string[];
	found: string[];
	mentions: number;
};

type SyncCheck = {
	lang: string;
	status: 'checked' | 'missing' | 'not_external' | 'no_reference' | 'error';
	stream_id: number;
	stream_title: string;
	reference_id: number;
	reference_lang: string; // '' for checks stored before it was recorded
	reference_kind: '' | 'embedded' | 'external' | 'image';
	reference_codec: string; // Plex's codec (srt, ass, pgs…): '' for checks stored before it was recorded
	score: number; // as is
	aligned_score: number; // after auto-alignment
	fit: string;
	checked_at: string;
};
export type SubtitleOverviewRow = {
	rating_key: string;
	ignored_at?: string; // when the user ignored its show or movie (#195)
	type: 'movie' | 'episode';
	title: string;
	year: number;
	// An episode's show and season (absent for movies).
	show_key?: string;
	show_title?: string;
	season_key?: string;
	season_index?: number;
	episode_index?: number;
	library_key: string;
	library_title: string;
	lang: string;
	has_lang: boolean; // the last scan saw a subtitle in lang
	audio: string[]; // languages of the audio tracks
	embedded: string[]; // languages of the full (not forced) embedded tracks
	external: string[]; // and of the external ones
	// One entry per file when Plex holds the item more than once (#117).
	versions?: { resolution: string; external: string[]; embedded: string[] }[];
	source: '' | 'embedded' | 'external'; // the kind of track check was scored on
	scanned_at: string;
	check: SyncCheck | null;
	applied_at?: string; // when Metadatarr last uploaded a subtitle for it
	validated?: 'auto' | 'manual' | 'audio'; // no reference, but the checked track was validated (#73) or made from the audio
	// The row's status, computed by the server (includes the work in flight).
	state: SubtitleState;
	work?: SubtitleWork;
	ai_check?: SubtitleAICheck; // the ✦ AI check's final score of the checked track (#157)
};

// The ✦ AI check of the subtitle Plex has (#157): its sync as it is, the AI's verdict, the final score.
type SubtitleAICheck = {
	stream_id: number;
	sync: number;
	verdict: 'match' | 'partial' | 'wrong_file' | string;
	confidence: number;
	reason?: string;
	score: number;
	lines: number;
	bad: number;
	cost: number;
	model?: string;
	checked_at: string;
};
export type CheckJobItem = {
	rating_key: string;
	lang: string;
	title: string;
	status: 'pending' | 'done' | 'skipped' | 'failed';
	step?: 'measure' | 'ai' | 'score';
	reason?: string;
	check?: SubtitleAICheck;
};
export type CheckJob = { id: number; state: 'running' | 'done'; started_at: string; updated_at: string; items: CheckJobItem[] };

export type SubtitleState =
	| 'missing'
	| 'missing_audio'
	| 'skipped_audio' // the audio is in the library language and the setting skips such videos (#145)
	| 'ignored' // the user ignores its show or movie for subtitles (#195)
	| 'missing_no_ref' // no subtitle, and no readable text track to time one against
	| 'desync'
	| 'unchecked'
	| 'synced'
	| 'no_reference'
	| 'validated' // no reference, validated (Plex sync + character names, or by hand)
	| 'forced_only'
	| 'error'
	| 'in_progress'
	| 'ready';

// An AI translation or a batch-fix result for an overview row.
type SubtitleWork = {
	kind: 'ai' | 'batch';
	state: 'running' | 'ready' | 'skipped';
	job_id?: number;
	step?: string; // a running AI job's step, and its requests done / total
	done?: number;
	total?: number;
	draft_id?: string; // a ready draft, and its sync score (-1: unknown)
	score: number;
	ai_score: number; // a ready draft's score, timing and meaning (-1: not scored)
	created_at?: string;
	reason?: string; // why Find subtitles skipped it
	until?: string; // a Find subtitles run paused on the download quota resumes then
};

// Batch fix of missing subtitles (#38): drafts prepared in the background,
// applied to Plex only on a click.
export type SubtitleBatchItem = {
	rating_key: string;
	lang: string;
	// kept: Plex's download, in sync, left on the item (#65); written: Find subtitles' AI checks uploaded it (#94)
	status: 'pending' | 'ready' | 'poor' | 'skipped' | 'kept' | 'written';
	reason: string;
	draft_id: string;
	release: string;
	score: number;
	tried: number;
	ai_score: number; // Find subtitles' AI checks (#94): -1 not checked
	ai_verdict: '' | 'match' | 'partial' | 'wrong_file';
	ai_reason: string;
	saved_at: string; // the draft was uploaded to Plex ('' = not yet)
	step: string; // what the job is doing on it now (#174), '' when not running on it
	searched: string; // where and how it was searched, with the counts
	result_count: number; // its search results: GET /api/subtitles/batch/items/{key}/results
	type: 'movie' | 'episode';
	title: string;
	year: number;
	show_title?: string;
	season_index?: number;
	episode_index?: number;
};
// One search result of a Find subtitles row and what happened to it (#174, storyboard 13b).
export type SubtitleBatchResult = {
	source: 'plex' | 'opensubtitles';
	id: string;
	release: string;
	outcome: 'not_tried' | 'failed' | 'tried' | 'rejected' | 'best' | 'kept' | 'written';
	why?: string;
	score: number;
};
export type SubtitleBatch = {
	batch: { state: '' | 'running' | 'paused' | 'done'; source: 'opensubtitles' | 'plex'; mode: '' | 'manual' | 'ai_checks'; paused_until: string; started_at: string; items: SubtitleBatchItem[] };
	threshold: number;
};

// A batch action from a list (#59): prepared in the background, reviewed, then
// applied (only then written to Plex) on the user's click.
export type BulkAction = 'match' | 'logo' | 'poster' | 'background' | 'ai_text' | 'fix_texts';
export type BulkItem = {
	rating_key: string;
	title: string;
	status: 'pending' | 'ready' | 'skipped' | 'applied' | 'failed' | 'kept';
	field?: 'title' | 'summary'; // fix_texts: an item has a row per text
	source?: 'tmdb' | 'ai'; // fix_texts: where the proposed text comes from
	reason?: string;
	before?: string; // text, or an image URL when image
	after?: string;
	image?: boolean;
	queued?: boolean; // ticked, not written yet
	lang?: string; // an image's language: 'none' = no text, absent = unknown
	doubt?: 'language' | 'small' | 'title' | 'year'; // why it starts unticked
};
export type BulkJob = {
	id: number;
	action: BulkAction;
	field?: 'summary' | 'tagline' | 'title'; // ai_text (fix_texts lists its sources here)
	state: 'preparing' | 'ready' | 'applying' | 'done';
	cost: number;
	items: BulkItem[];
};

// Reading a PGS track's text with AI (#104).
export type ImageLine = { start: number; end: number; text: string; sure: boolean; fixed: boolean };
type ImageTextEstimate = { captions: number; requests: number; model: string; cost: number; batch_cost: number; calibrated: number };
export type PGSText = {
	stream: SubtitleStream;
	state: 'none' | 'reading' | 'ready' | 'failed';
	progress?: { stage: 'pictures' | 'text'; done: number; total: number; cost: number; error?: string };
	estimate?: ImageTextEstimate;
	ai_error?: string; // why no estimate (no key, no model)
	text?: { lang: string; model: string; cost: number; read_at: string; lines: ImageLine[] };
	unsure?: number;
};

// A film's or an episode's subtitles: the item page's Subtitles tab (#157).
export const subtitlesHref = (key: string, lang: string, extra: Record<string, string> = {}) => `/items/${key}?${new URLSearchParams({ tab: 'subtitles', lang, ...extra })}`;

// The editor of one draft (#257).
// at: open on a line of the draft, or a moment of the film (ms).
export const editorHref = (key: string, lang: string, draft: string, at?: { line: number } | { at: number }) =>
	`/items/${key}/subtitles/${encodeURIComponent(lang)}?draft=${encodeURIComponent(draft)}${!at ? '' : 'line' in at ? `&line=${at.line}` : `&at=${at.at}`}`;

// How a track fits the subtitle it is timed against, as it is: its sync, how late it is over the
// film (ms, below 0: early) and its sync once lined up.
export type SubtitleScores = { reference_id: number; scores: Record<string, number>; drift: Record<string, { aligned: number; points: { at: number; late: number }[] | null }> };

// Whether an item is ignored for subtitles (#195): its own ignore, or its show's (by_show).
export type ItemIgnore = {
	ignored: boolean;
	ignored_at: string;
	by_show: boolean;
	owner: { rating_key: string; title: string; type: string };
};

// "15 Dec": a short date for an ignore.
export const shortDate = (iso: string) =>
	iso ? new Date(iso).toLocaleDateString(undefined, { day: 'numeric', month: 'short' }) : '';
