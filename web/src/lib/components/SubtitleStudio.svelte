<script lang="ts">
	import { onDestroy, tick, untrack } from 'svelte';
	import { page } from '$app/state';
	import { replaceState } from '$app/navigation';
	import { api, ApiError, episodeCode, isAISource, usd, type AIJob, type AIJobDetail, type AIStatus, type Cue, type ItemDetail, type SubtitleAIEstimate, type SubtitleCandidates, type SubtitleDraft, type SubtitleDraftView, type SubtitleInfo, type SubtitleStream} from '#lib/api.ts';
	import { flag, langName, subFormat } from '#lib/flags.ts';
	import SubFormat from '#lib/components/SubFormat.svelte';
	import SyncView from '#lib/components/SyncView.svelte';
	import ClipDialog, { type Moment } from '#lib/components/ClipDialog.svelte';
	import PgsCaption from '#lib/components/PgsCaption.svelte';
	import PgsTextCard from '#lib/components/PgsTextCard.svelte';
	import TrackFlags from '#lib/components/TrackFlags.svelte';
	import PlanSheet from '#lib/components/PlanSheet.svelte';
	import AudioPlan from '#lib/components/AudioPlan.svelte';

	// Subtitle studio (#105): a target-language subtitle aligned against a
	// reference track already in Plex, checked and edited line by line, then
	// uploaded to Plex on an explicit click.
	// It lives in the item page's Subtitles tab (#157, storyboard 10b): the item page is
	// the one gateway of a movie or episode. ?draft= in the URL opens that draft.
	let { itemKey, lang }: { itemKey: string; lang: string } = $props();
	const key = $derived(itemKey);
	const base = $derived(`/api/items/${key}/subtitles`);

	let item = $state<ItemDetail | null>(null);
	let info = $state<SubtitleInfo | null>(null);
	let view = $state<SubtitleDraftView | null>(null);
	// orig: the line's timing in the downloaded file, shown under its times;
	// lines added, split or merged have none.
	type Row = Cue & { orig?: { start: number; end: number } };
	let cues = $state<Row[]>([]);
	let error = $state<string | null>(null);
	let busy = $state(false);
	let refChoice = $state(0);
	let plexSync = $state<SubtitleDraftView['plex_sync'] | null>(null);

	async function load() {
		error = null;
		try {
			[item, info] = await Promise.all([
				api<{ item: ItemDetail }>('GET', `/api/items/${key}`).then((r) => r.item),
				api<SubtitleInfo>('GET', `${base}?lang=${lang}`)
			]);
			refChoice = info.reference_id;
			// ?draft= opens that draft (a finished AI job links to it), else the latest.
			const wanted = info.drafts.find((d) => d.id === page.url.searchParams.get('draft'));
			// No draft: nothing is opened (not even one to write by hand); the sources below start one.
			if (info.drafts.length && !view) await open((wanted ?? info.drafts[0]).id);
			fromLink();
		} catch (e) {
			error = (e as Error).message;
		}
	}
	$effect(() => {
		if (key && lang) load();
	});

	function show(v: SubtitleDraftView) {
		view = v;
		aiNote = null;
		plexSync = v.plex_sync ?? null;
		// shortcut: line i of the draft is line i of the file while the counts match (alignment keeps
		// them); a reopened draft that was split and merged back to the same count pairs approximately.
		const raw = v.draft.raw.length === v.draft.cues.length ? v.draft.raw : [];
		cues = v.draft.cues.map((c, i) => ({ ...c, orig: raw[i] && { start: raw[i].start, end: raw[i].end } }));
		refChoice = v.draft.reference_id || (info?.reference_id ?? 0); // a draft made with no reference: the one there is now
		undo = [];
		redo = [];
	}
	async function open(id: string) {
		show(await api<SubtitleDraftView>('GET', `${base}/drafts/${id}`));
	}

	// --- Sources -----------------------------------------------------------
	let dragOver = $state(false);
	// upload starts a draft from a file, a track already in Plex (its id) or a
	// search candidate ("source:id", downloaded now, on this click).
	// sync: the track re-timed by Plex's voice-activity data, kept as is.
	// blank: no file, the reference's timing with empty lines to write by hand.
	async function upload(file: File | number | string | undefined, sync = false, blank = false) {
		if (!file && !blank) return;
		busy = true;
		error = null;
		const form = new FormData();
		if (blank) form.set('blank', '1');
		else if (typeof file === 'number') form.set('stream', String(file));
		else if (typeof file === 'string') form.set('candidate', file);
		else if (file) form.set('file', file);
		form.set('lang', lang);
		if (sync) form.set('plex_sync', '1');
		if (refChoice) form.set('reference', String(refChoice));
		try {
			const res = await fetch(`${base}/drafts`, { method: 'POST', body: form, credentials: 'same-origin' });
			const data = await res.json();
			if (!res.ok) throw new ApiError(res.status, data.error ?? `HTTP ${res.status}`, data);
			show(data);
			if (found?.quota && typeof data.downloads_left === 'number') found.quota.remaining = data.downloads_left;
			info = await api<SubtitleInfo>('GET', `${base}?lang=${lang}`);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
	// Without a reference (#73): "Mark as validated" records a track checked by hand (local only, nothing in Plex changes).
	async function validate(stream: number) {
		busy = true;
		error = null;
		try {
			await api('POST', `${base}/validated`, { lang, stream });
			info = await api<SubtitleInfo>('GET', `${base}?lang=${lang}`);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
	// --- Candidates: Plex's own search and OpenSubtitles.com (listing only reads) ---
	let found = $state<SubtitleCandidates | null>(null);
	let searching = $state(false);
	let tried = $state(-1);
	async function search() {
		searching = true;
		error = null;
		try {
			found = await api<SubtitleCandidates>('GET', `${base}/candidates?lang=${lang}`);
			tried = -1;
		} catch (e) {
			error = (e as Error).message;
		} finally {
			searching = false;
		}
	}
	async function tryCandidate(i: number) {
		const c = list?.candidates[i];
		if (!c) return;
		tried = i;
		await upload(`${c.source}:${c.id}`);
	}
	// Search by hand (#174, storyboard 13c): words the user types (filled with the title),
	// season and episode, searched on OpenSubtitles.com only (Plex's search takes no words).
	let findMode = $state<'auto' | 'hand'>('auto');
	let handQ = $state('');
	let handSeason = $state('');
	let handEpisode = $state('');
	let handFound = $state<SubtitleCandidates | null>(null);
	const list = $derived(findMode === 'hand' ? handFound : found);
	function prefillHand() {
		if (handQ || !item) return;
		handQ = item.type === 'episode' ? (item.show?.title ?? item.title) : item.title;
		if (item.type === 'episode') {
			handSeason = item.season_index ? String(item.season_index) : '';
			handEpisode = item.episode_index ? String(item.episode_index) : '';
		}
	}
	async function searchByHand(e?: SubmitEvent) {
		e?.preventDefault();
		if (!handQ.trim()) return;
		searching = true;
		error = null;
		try {
			const p = new URLSearchParams({ lang, q: handQ.trim() });
			if (handSeason) p.set('season', handSeason);
			if (handEpisode) p.set('episode', handEpisode);
			handFound = await api<SubtitleCandidates>('GET', `${base}/candidates?${p}`);
			tried = -1;
		} catch (e) {
			error = (e as Error).message;
		} finally {
			searching = false;
		}
	}
	function openFind(mode: 'auto' | 'hand') {
		findMode = mode;
		tried = -1;
		findDialog?.showModal();
		if (mode === 'hand') prefillHand();
		else if (!found) search();
	}
	// A Find subtitles row links here (#174): ?find=hand opens the search by hand,
	// ?try=source:id downloads that result into a draft (the user's click on the row). Once.
	let linkDone = '';
	function fromLink() {
		const p = page.url.searchParams;
		const find = p.get('find');
		const t = p.get('try');
		if ((!find && !t) || linkDone === key) return;
		linkDone = key;
		const u = new URL(page.url.href);
		u.searchParams.delete('find');
		u.searchParams.delete('try');
		replaceState(u, page.state);
		if (t) upload(t);
		else if (find === 'hand') tick().then(() => openFind('hand'));
	}
	// Pick another file (#136, storyboard 04f): the same search, on a downloaded or uploaded draft.
	function pickFile() {
		openFind('auto');
	}
	const next = $derived(found && view?.poor && tried >= 0 && tried + 1 < found.candidates.length ? found.candidates[tried + 1] : null);

	// --- AI (#20): translate the reference (cost shown first), check a draft matches the film ---
	let aiOn = $state(false);
	api<AIStatus>('GET', '/api/ai/status').then((s) => (aiOn = s.configured)).catch(() => {});
	let estimate = $state<SubtitleAIEstimate | null>(null);
	let aiBusy = $state<'' | 'estimate' | 'translate' | 'match'>('');
	let aiNote = $state<string | null>(null);
	// An estimate is for one reference track: picking another asks for a new one.
	const estimateFor = $derived(estimate && estimate.reference_id === refChoice ? estimate.estimate : null);
	async function runAI(kind: 'estimate' | 'translate' | 'match', fn: () => Promise<void>) {
		aiBusy = kind;
		error = null;
		try {
			await fn();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			aiBusy = '';
		}
	}
	const estimateAI = () =>
		runAI('estimate', async () => {
			estimate = await api<SubtitleAIEstimate>('GET', `${base}/translate?lang=${lang}&reference=${refChoice}`);
			mode = estimate.mode ?? 'batch'; // the ai_subtitle_batch setting (#102)
		});
	// A translation is a job (#40): "now" runs at once and opens its draft here
	// when done; "batch" runs in the background at about half the price.
	let mode = $state<'now' | 'batch'>('batch');
	let job = $state<AIJob | null>(null);
	let jobTimer: ReturnType<typeof setTimeout> | undefined;
	onDestroy(() => clearTimeout(jobTimer));
	async function watchJob(id: number) {
		job = (await api<AIJobDetail>('GET', `/api/jobs/${id}`)).job;
		if (job.state === 'running') {
			jobTimer = setTimeout(() => watchJob(id).catch((e) => (error = (e as Error).message)), 2000);
			return;
		}
		if (job.state === 'ready' && job.draft_id && job.mode === 'now') {
			await open(job.draft_id);
			info = await api<SubtitleInfo>('GET', `${base}?lang=${lang}`);
			aiNote = `Translated by job #${job.id} for ${usd(job.cost)}. Check it line by line before saving.`;
			estimate = null;
			aiDialog?.close();
		}
	}
	const translateAI = () =>
		runAI('translate', async () => {
			const r = await api<{ job: AIJob }>('POST', `${base}/translate`, { lang, reference: refChoice, mode });
			await watchJob(r.job.id);
		});
	const matchAI = () =>
		runAI('match', async () => {
			await flush();
			const v = await api<SubtitleDraftView>('POST', `${base}/drafts/${view!.draft.id}/match`);
			show(v);
			const m = v.match!;
			aiNote = m.mismatches
				? `${m.mismatches} of ${m.checked} sampled lines don't say what the reference says (flagged below): wrong film or release? (${usd(m.cost)})`
				: `All ${m.checked} sampled lines say what the reference says (${usd(m.cost)}).`;
		});
	const isAIDraft = $derived(!!view && isAISource(view.draft.source));

	async function realign() {
		if (!view) return;
		busy = true;
		await flush();
		try {
			show(await api<SubtitleDraftView>('POST', `${base}/drafts/${view.draft.id}/align`, { reference_id: refChoice }));
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
	// Back to the file's own timing and text (#123), as one undoable edit.
	function resetToOriginal() {
		if (!view?.draft.raw.length) return;
		commit(view.draft.raw.map((c) => ({ start: c.start, end: c.end, text: c.text })));
	}
	async function discard(id: string) {
		await api('DELETE', `${base}/drafts/${id}`);
		if (view?.draft.id === id) view = null;
		info = await api<SubtitleInfo>('GET', `${base}?lang=${lang}`);
	}

	// --- Editing: local, with undo/redo; saved to the draft after a pause ---
	let undo = $state<Row[][]>([]);
	let redo = $state<Row[][]>([]);
	let dirty = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;
	let saving = $state<Promise<void> | null>(null);

	function commit(next: Row[]) {
		undo = [...undo.slice(-199), cues];
		redo = [];
		set(next);
	}
	function set(next: Row[]) {
		cues = next.toSorted((a, b) => a.start - b.start);
		dirty = true;
		clearTimeout(timer);
		timer = setTimeout(flush, 700);
	}
	function doUndo() {
		const prev = undo.at(-1);
		if (!prev) return;
		redo = [...redo, cues];
		undo = undo.slice(0, -1);
		set(prev);
	}
	function doRedo() {
		const next = redo.at(-1);
		if (!next) return;
		undo = [...undo, cues];
		redo = redo.slice(0, -1);
		set(next);
	}
	async function flush() {
		clearTimeout(timer);
		if (saving) await saving;
		if (!dirty || !view) return;
		dirty = false;
		const sent = cues.map(({ start, end, text }) => ({ start, end, text }));
		saving = api<SubtitleDraftView>('PATCH', `${base}/drafts/${view.draft.id}`, { cues: sent })
			.then((v) => {
				// Keep local edits made meanwhile; take the server's analysis.
				if (view) view = { ...v, draft: { ...v.draft, cues: sent } };
			})
			.catch((e) => {
				error = `Could not save the draft: ${(e as Error).message}`;
				dirty = true;
			})
			.finally(() => (saving = null));
		await saving;
	}
	function keys(e: KeyboardEvent) {
		const t = e.target as HTMLElement;
		if (t.tagName === 'TEXTAREA' || t.tagName === 'INPUT') return; // native undo there
		if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'z') {
			e.preventDefault();
			if (e.shiftKey) doRedo();
			else doUndo();
		} else if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'y') {
			e.preventDefault();
			doRedo();
		}
	}

	const at = (i: number, c: Partial<Row>) => commit(cues.map((x, j) => (j === i ? { ...x, ...c } : x)));
	function split(i: number) {
		const c = cues[i];
		const mid = Math.round((c.start + c.end) / 2);
		const lines = c.text.split('\n');
		let a: string, b: string;
		if (lines.length > 1) {
			a = lines.slice(0, Math.ceil(lines.length / 2)).join('\n');
			b = lines.slice(Math.ceil(lines.length / 2)).join('\n');
		} else {
			const w = c.text.split(' ');
			a = w.slice(0, Math.ceil(w.length / 2)).join(' ');
			b = w.slice(Math.ceil(w.length / 2)).join(' ');
		}
		commit([...cues.slice(0, i), { start: c.start, end: mid, text: a }, { start: mid, end: c.end, text: b }, ...cues.slice(i + 1)]);
	}
	function merge(i: number) {
		const [a, b] = [cues[i], cues[i + 1]];
		if (!b) return;
		commit([...cues.slice(0, i), { start: a.start, end: Math.max(a.end, b.end), text: `${a.text}\n${b.text}` }, ...cues.slice(i + 2)]);
	}
	function add(i: number) {
		const s = (cues[i]?.end ?? 0) + 100;
		commit([...cues.slice(0, i + 1), { start: s, end: s + 1500, text: '' }, ...cues.slice(i + 1)]);
		selected = i + 1;
	}
	const remove = (i: number) => commit(cues.filter((_, j) => j !== i));

	let selected = $state<number | null>(null);
	let shiftBy = $state('');
	function shiftAfter() {
		const d = Math.round(parseFloat(shiftBy.replace(',', '.')) * 1000);
		if (selected === null || !Number.isFinite(d)) return;
		const from = selected;
		commit(cues.map((c, j) => (j >= from ? { ...c, start: Math.max(0, c.start + d), end: Math.max(0, c.end + d) } : c)));
		shiftBy = '';
	}
	// Shift only a stretch of lines (a slip found by the drift graph).
	function shiftRange(from: number, to: number, d: number) {
		commit(cues.map((c, j) => (j >= from && j <= to ? { ...c, start: Math.max(0, c.start + d), end: Math.max(0, c.end + d) } : c)));
	}
	function snap(i: number) {
		const m = view?.analysis.cues[i]?.match ?? -1;
		const r = view?.draft.reference[m];
		if (r) at(i, { start: r.start, end: r.end });
	}
	// A click on the timeline: the selected line is always listed, so its row exists once rendered.
	async function selectCue(i: number) {
		selected = i;
		await tick();
		document.getElementById(`cue-${i}`)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
	}
	const shiftText = (ms: number) => `${ms >= 0 ? '+' : ''}${(ms / 1000).toFixed(1)} s`;

	function stamp(ms: number) {
		const p = (n: number, w = 2) => String(n).padStart(w, '0');
		return `${Math.floor(ms / 3_600_000)}:${p(Math.floor(ms / 60_000) % 60)}:${p(Math.floor(ms / 1000) % 60)},${p(ms % 1000, 3)}`;
	}
	// Accepts h:mm:ss,mmm, mm:ss.mmm or seconds; null when unreadable.
	function parseStamp(s: string): number | null {
		const m = s.trim().match(/^(?:(\d+):)?(?:(\d+):)?(\d+(?:[.,]\d{1,3})?)$/);
		if (!m) return null;
		const [h, mi] = m[2] === undefined ? [0, Number(m[1] ?? 0)] : [Number(m[1]), Number(m[2])];
		return Math.round(((h * 60 + mi) * 60 + parseFloat(m[3].replace(',', '.'))) * 1000);
	}
	function setTime(i: number, field: 'start' | 'end', value: string, input: HTMLInputElement) {
		const t = parseStamp(value);
		if (t === null) {
			input.value = stamp(cues[i][field]);
			return;
		}
		at(i, { [field]: t });
	}

	// --- Analysis (from the server, refreshed after each save of the draft) ---
	const issueText: Record<string, string> = {
		empty: 'Empty',
		overlap: 'Overlaps the previous line',
		short: 'Too short on screen (< 0.8 s)',
		long: 'Too long on screen (> 7 s)',
		lines: 'More than 2 lines',
		chars: 'A line over 42 characters',
		speed: 'Too fast to read (> 21 characters/s)',
		unmatched: 'No reference line at this time',
		meaning: "AI: doesn't say what the reference line says"
	};
	const report = $derived(view?.analysis);
	const fresh = $derived(!!report && report.cues.length === cues.length);
	const cueMatched = $derived(cues.map((_, i) => (fresh ? report!.cues[i].match >= 0 : true)));
	// In a draft written by hand, an empty line is still to write, not an issue.
	const handMade = $derived(view?.draft.source === 'Written by hand');
	// A draft from a file (a download or an upload), not from an AI translation, a Plex track or the keyboard.
	const fileDraft = $derived(!!view && !isAIDraft && !handMade && !/^Plex (?:sync of )?track #/.test(view.draft.source));
	const realIssues = (l: string[]) => (handMade ? l.filter((x) => x !== 'empty') : l);
	const cueIssues = $derived(cues.map((_, i) => (fresh ? realIssues(report!.cues[i].issues).filter((x) => x !== 'unmatched').length : 0)));
	const quality = $derived(
		!report ? null : report.score >= (view?.threshold ?? 80) ? (report.score >= 90 ? 'Good' : 'Fair') : 'Poor sync'
	);
	const readable = $derived(info?.streams.filter((s) => s.readable && s.language !== lang) ?? []);
	const hasRef = $derived(readable.length > 0);
	// A PGS reference gives timing only: no text for AI translation or the match check (#67).
	const textRef = $derived(readable.some((s) => !s.timing_only) && !readable.find((s) => s.id === refChoice)?.timing_only);
	const refText = (i: number) => {
		const m = fresh ? report!.cues[i].match : -1;
		return m >= 0 ? view!.draft.reference[m].text : '';
	};
	const refCue = (i: number) => {
		const m = fresh ? report!.cues[i].match : -1;
		return m >= 0 ? view!.draft.reference[m] : null;
	};

	// --- Tracks: flags (as in the list) and the external subtitles as chips ---
	const streams = $derived(info?.streams ?? []);
	// A PGS reference (#170): its caption pictures in the Reference column and the clip player.
	const refPgs = $derived(streams.find((s) => s.id === view?.draft.reference_id && s.codec.toLowerCase() === 'pgs' && s.readable)?.id);
	const externals = $derived(streams.filter((s) => s.kind === 'external' && s.language === lang));
	const uniq = (l: string[]) => [...new Set(l.filter(Boolean))];
	const inFile = $derived(streams.filter((s) => s.kind !== 'external'));
	const why = (s: SubtitleStream) =>
		`${s.codec.toUpperCase()}${s.forced ? ' forced' : ''}${s.hearing_impaired ? ' SDH' : ''}${s.timing_only ? ': image subtitle, timing only' : s.kind === 'image' ? ': image subtitle, no OCR' : !s.readable ? ': not readable in this file type' : ''}`;
	// One flag per language; the hover lists each track (a forced and a full track, or two versions of the file).
	const notesOf = (list: SubtitleStream[]) => {
		const out: Record<string, string> = {};
		for (const l of uniq(list.map((s) => s.language))) out[l] = list.filter((s) => s.language === l).map(why).join('; ');
		return out;
	};
	const refStream = $derived(streams.find((s) => s.id === refChoice));
	// The track the score is about: the chosen external one, else a full embedded one.
	const chosen = $derived.by(() => {
		if (!view) return 0;
		if (view.draft.plex_stream_id && streams.some((s) => s.id === view!.draft.plex_stream_id)) return view.draft.plex_stream_id;
		return Number(view.draft.source.match(/^Plex (?:sync of )?track #(\d+)$/)?.[1] ?? 0);
	});
	const scoredKind = $derived(
		chosen ? 'external' : inFile.some((s) => s.language === lang && !s.forced) ? 'embedded' : externals.length ? 'external' : ''
	);
	let scores = $state<Record<string, number>>({});
	$effect(() => {
		const ref = refChoice;
		if (!hasRef || !externals.length) return void (scores = {});
		api<{ scores: Record<string, number> }>('GET', `${base}/scores?lang=${lang}&reference=${ref}`)
			.then((r) => (scores = r.scores))
			.catch(() => (scores = {}));
	});
	const chipName = (s: SubtitleStream) =>
		`${flag(s.language)} ${langName(s.language)}${s.forced ? ' forced' : ''}${s.hearing_impaired ? ' SDH' : ''}`;
	const chipScore = (s: SubtitleStream) => (s.id in scores ? `${scores[s.id]} %` : '—');
	// Drafts no chip stands for (an uploaded file, a download, an AI translation): chips of their own.
	const trackOf = (d: SubtitleDraft) =>
		d.plex_stream_id || Number(d.source.match(/^Plex (?:sync of )?track #(\d+)$/)?.[1] ?? 0);
	const looseDrafts = $derived(info?.drafts.filter((d) => !externals.some((s) => s.id === trackOf(d))) ?? []);
	// Where each track came from (#100): the draft Metadatarr wrote it from, if any.
	const draftOf = (s: SubtitleStream) => info?.drafts.find((d) => d.saved_at && d.plex_stream_id === s.id);
	const unchecked = $derived(externals.flatMap((s) => {
		const d = draftOf(s);
		return d && d.written_by === 'ai_checks' && !d.checked_at ? [{ s, d }] : [];
	}));
	function origin(s: SubtitleStream): { label: string; cls: string } {
		const d = draftOf(s);
		if (!d) return { label: 'Not from Metadatarr', cls: 'bg-paper' };
		const ai = d.source.startsWith('AI translation');
		if (d.written_by === 'ai_checks')
			return { label: `✦ Written by AI checks · ${d.ai_score}${d.checked_at ? ' · checked by you' : ''}`, cls: d.checked_at ? 'bg-grass' : 'bg-sky' };
		return { label: ai ? '✦ AI translation · checked by you' : 'Downloaded · checked by you', cls: 'bg-grass' };
	}
	const when = (t: string) => new Date(t).toLocaleString(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
	async function keep(d: SubtitleDraft) {
		busy = true;
		try {
			await api('POST', `${base}/drafts/${d.id}/keep`);
			info = await api<SubtitleInfo>('GET', `${base}?lang=${lang}`);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
	// The subtitle Plex plays in this language now (external or in the file), if any.
	const onPlex = $derived(streams.find((s) => s.selected && s.language === lang));
	// Selecting a track reopens its draft, or makes one (aligned to the reference when there is one).
	async function pick(s: SubtitleStream) {
		if (chosen === s.id) {
			// Clicking the open chip closes it (its edits are saved to the draft first).
			await flush();
			view = null;
			return;
		}
		// A draft made from this track but saved as another one belongs to that other chip.
		const d = info?.drafts.find((x) => x.plex_stream_id === s.id || (!x.plex_stream_id && x.source === `Plex track #${s.id}`));
		if (d) await open(d.id);
		else await upload(s.id);
	}
	let deleteDialog: HTMLDialogElement;
	let uploadDialog = $state<HTMLDialogElement>();
	let findDialog = $state<HTMLDialogElement>();
	let aiDialog = $state<HTMLDialogElement>();
	let audioDialog = $state<HTMLDialogElement>(); // subtitles from the audio (#239)
	let audioOpen = $state(false);
	// A source's dialog closes once what it made is open in the studio.
	let lastDraft = '';
	$effect(() => {
		const id = view?.draft.id ?? '';
		if (id && id !== lastDraft) [uploadDialog, findDialog, aiDialog].forEach((d) => d?.close());
		lastDraft = id;
	});
	let toDelete = $state<SubtitleStream | null>(null);
	let deleteError = $state<string | null>(null);
	function askDelete(s: SubtitleStream) {
		toDelete = s;
		deleteError = null;
		deleteDialog.showModal();
	}
	async function deleteTrack() {
		if (!toDelete) return;
		busy = true;
		try {
			await api('DELETE', `${base}/streams/${toDelete.id}`);
			deleteDialog.close();
			info = await api<SubtitleInfo>('GET', `${base}?lang=${lang}`);
		} catch (e) {
			deleteError = (e as Error).message;
		} finally {
			busy = false;
		}
	}
	// Two versions (#121, storyboard 03c): the tabs show the chosen file's tracks.
	const versions = $derived(info?.versions ?? []);
	let versionPick = $state(-1);
	const version = $derived.by(() => {
		if (versions.length < 2) return -1;
		if (versionPick >= 0) return versionPick;
		const ref = streams.find((s) => s.id === (info?.reference_id ?? 0));
		return Math.max(0, versions.findIndex((v) => ref && v.part_ids.includes(ref.part_id)));
	});
	const inVersion = (s: SubtitleStream) => version < 0 || versions[version].part_ids.includes(s.part_id);
	const tabTracks = $derived(externals.filter(inVersion));
	// Where a tab's track came from, in a few words.
	function originShort(s: SubtitleStream): string {
		const d = draftOf(s);
		if (!d) return s.title || 'not from Metadatarr';
		if (d.written_by === 'ai_checks') return `✦ AI checks ${d.ai_score}${d.checked_at ? ' · checked' : ''}`;
		return d.source.startsWith('AI translation') ? '✦ AI translation' : 'downloaded';
	}
	const openTrack = $derived(tabTracks.find((s) => s.id === chosen) ?? null);
	const openDraft = $derived(looseDrafts.find((d) => d.id === view?.draft.id) ?? null);

	// ▶ Watch this moment (#125): the clip dialog, at that time (ms).
	let watchAt = $state<number | null>(null);
	// ▶ Check on video… (#168, storyboard 11a–11c): the same dialog over a few
	// moments in film order: the start, up to 3 doubtful lines spread over the
	// film (AI meaning first, then no reference line, then the rest), the middle, the end.
	let checkVideo = $state(false);
	const moments = $derived.by((): Moment[] => {
		if (!cues.length) return [];
		const lineNote = (i: number) => {
			const is = issuesOf(i);
			return is.length ? `Line ${i + 1}: ${is.map((x) => issueText[x] ?? x).join(', ')}` : `Line ${i + 1}`;
		};
		const ranked = [
			cues.flatMap((_, i) => (issuesOf(i).includes('meaning') ? [i] : [])),
			cues.flatMap((_, i) => (issuesOf(i).includes('unmatched') && !issuesOf(i).includes('meaning') ? [i] : [])),
			cues.flatMap((_, i) => (issuesOf(i).length && !issuesOf(i).some(isWarning) ? [i] : []))
		];
		const doubtful: number[] = [];
		for (const group of ranked) {
			const want = 3 - doubtful.length;
			if (want <= 0) break;
			const step = group.length / want;
			for (let k = 0; k < Math.min(want, group.length); k++) doubtful.push(group[Math.floor(k * step + step / 2)]);
		}
		const mid = Math.floor(cues.length / 2);
		const all: Moment[] = [
			{ at: cues[0].start, label: 'Start', note: lineNote(0) },
			...doubtful.map((i) => ({ at: cues[i].start, label: `Doubtful · line ${i + 1}`, note: lineNote(i) })),
			{ at: cues[mid].start, label: 'Middle', note: lineNote(mid) },
			{ at: cues.at(-1)!.start, label: 'End', note: lineNote(cues.length - 1) }
		].sort((a, b) => a.at - b.at);
		// Two moments in the same 30 seconds are one clip: the first one stays.
		const kept: Moment[] = [];
		for (const m of all) if (!kept.some((x) => Math.abs(x.at - m.at) < 30_000)) kept.push(m);
		return kept;
	});
	// What the summary can mark: an AI checks upload not checked yet, or a track without a reference.
	const checkMark = $derived.by(() => {
		if (!openTrack) return null;
		const d = draftOf(openTrack);
		const track = openTrack;
		if (d && d.written_by === 'ai_checks' && !d.checked_at) return { label: 'Keep this track · checked by me', run: () => keep(d) };
		if (!hasRef && info?.validated !== track.id) return { label: 'Mark this track as validated (checked by you)', run: () => validate(track.id) };
		return null;
	});

	// Find subtitles for this item (#121, #136): the list's plan sheet, for one item.
	let autoPlan = $state(false);
	// ✦ Check with AI (#157): a job of 1 item, the same as from the list.
	let checkPlan = $state(false);
	const hasLangSub = $derived(streams.some((x) => x.language === lang && !x.forced && x.readable));
	const planLabel = $derived(item ? (item.show ? `${item.show.title} ${episodeCode(item)}` : item.title) : '');

	let copied = $state('');
	const copy = (name: string) => navigator.clipboard.writeText(name).then(() => (copied = name)).catch(() => {});

	// --- The line list follows the timeline's window: 5 random lines, all of them, or the warnings / errors ---
	const isWarning = (x: string) => x === 'unmatched' || x === 'meaning';
	let win = $state({ start: 0, end: 0, whole: true });
	let filter = $state<'all' | 'warn' | 'error'>('all');
	let showAll = $state(false);
	let sample = $state<number[]>([]);
	const inWin = $derived(
		cues.flatMap((c, i) => (win.whole || (c.end >= win.start && c.start <= win.end) ? [i] : []))
	);
	const issuesOf = (i: number) => (fresh ? realIssues(report!.cues[i].issues) : []);
	const warned = $derived(inWin.filter((i) => issuesOf(i).some(isWarning)));
	const errored = $derived(inWin.filter((i) => issuesOf(i).some((x) => !isWarning(x))));
	function draw() {
		const pool = [...inWin];
		for (let i = pool.length - 1; i > 0; i--) {
			const j = Math.floor(Math.random() * (i + 1));
			[pool[i], pool[j]] = [pool[j], pool[i]];
		}
		sample = pool.slice(0, 5);
	}
	// Drawn again only when the window or the draft changes, not on edits.
	$effect(() => {
		void [win.start, win.end, win.whole, view?.draft.id];
		untrack(draw);
	});
	const listed = $derived.by(() => {
		const base = filter === 'warn' ? warned : filter === 'error' ? errored : showAll ? inWin : sample.filter((i) => i < cues.length);
		return selected !== null && selected < cues.length && !base.includes(selected) ? [...base, selected].toSorted((a, b) => a - b) : base.toSorted((a, b) => a - b);
	});
	const clock = (ms: number) => stamp(Math.round(ms)).replace(/,\d+$/, '').replace(/^0:/, '');

	// --- Save to Plex ------------------------------------------------------
	let saveDialog: HTMLDialogElement;
	let opts = $state({ forced: false, hearing_impaired: false, select: false, override: false });
	let saveError = $state<string | null>(null);
	let saved = $state(false);
	const fileName = $derived(
		`${(item?.title ?? 'Subtitle').replace(/[^\p{L}\p{N} _'()&,!-]+/gu, ' ').trim() || 'Subtitle'}${
			opts.forced || opts.hearing_impaired ? ` (${[opts.forced && 'forced', opts.hearing_impaired && 'SDH'].filter(Boolean).join(', ')})` : ''
		}.${lang}.srt`
	);
	async function openSave() {
		await flush();
		saveError = null;
		opts.override = false;
		saveDialog.showModal();
	}
	async function save() {
		if (!view) return;
		busy = true;
		saveError = null;
		try {
			await api('POST', `${base}/drafts/${view.draft.id}/save`, opts);
			saveDialog.close();
			saved = true;
			await open(view.draft.id);
			info = await api<SubtitleInfo>('GET', `${base}?lang=${lang}`);
		} catch (e) {
			saveError = (e as Error).message;
		} finally {
			busy = false;
		}
	}
	async function download(e: MouseEvent) {
		if (!dirty && !saving) return;
		e.preventDefault();
		await flush();
		location.href = (e.currentTarget as HTMLAnchorElement).href;
	}
</script>

<svelte:window onkeydown={keys} onbeforeunload={(e) => (dirty ? (flush(), e.preventDefault()) : undefined)} />


{#if error}<p class="mt-3 text-danger" role="alert">{error}</p>{/if}

{#if item && info}
	<!-- Header -->
	<header class="mt-4 flex flex-wrap items-start gap-4 card-sticker p-4">
		<!-- min-w: on a phone the actions take the whole width and the score wraps below them (#189) -->
		<div class="min-w-[min(100%,20rem)] flex-1">
			<!-- The actions, on top (#121, storyboard 03c); each source opens in a dialog -->
			<div class="flex flex-wrap items-center gap-2 text-sm" role="toolbar" aria-label="Get a subtitle">
				<!-- One way to get a file on top (#136, storyboard 04f): Find subtitles. Picking a search result by hand
				     lives on a downloaded draft; without a readable reference Find subtitles can't time a file, so the
				     manual pick takes its place. -->
				{#if hasRef}
					<button type="button" class="btn-sticker px-3 py-1 font-semibold" disabled={busy} onclick={() => (autoPlan = true)}
						title="Plex's subtitle search, then OpenSubtitles.com; re-timed and checked: the plan says what goes to Plex">Find subtitles…</button>
					<button type="button" class="btn-sticker bg-card text-ink px-3 py-1" disabled={busy} onclick={() => openFind('hand')}
						title="Type the words to search on OpenSubtitles.com (another title, a release name) and pick a result yourself">Search by hand…</button>
				{:else}
					<button type="button" class="btn-sticker px-3 py-1 font-semibold" disabled={busy} onclick={pickFile}
						title="No readable reference: pick a search result yourself, judged on the film's length">Find a subtitle…</button>
				{/if}
				{#if aiOn && textRef}
					<button type="button" class="btn-sticker bg-card text-ink px-3 py-1" onclick={() => aiDialog?.showModal()}>
						✦ {job?.state === 'running' ? `Translating… (job #${job.id})` : 'Translate…'}
					</button>
				{/if}
				{#if aiOn}
					<button type="button" class="btn-sticker {textRef ? 'bg-card text-ink' : 'font-semibold'} px-3 py-1" onclick={() => { audioOpen = true; audioDialog?.showModal(); }}
						title={textRef ? 'Listen to the audio and write the subtitle from what is said' : 'No subtitle to translate: Metadatarr can listen to the audio'}>✦ From the audio…</button>
				{/if}
				{#if aiOn && hasRef && hasLangSub}
					<button type="button" class="btn-sticker bg-card text-ink px-3 py-1" onclick={() => (checkPlan = true)}
						title="Scores the subtitle Plex has: its sync and the AI's reading of its lines. Nothing is written to Plex.">✦ Check with AI…</button>
				{/if}
				<button type="button" class="btn-sticker bg-card text-ink px-3 py-1" disabled={busy} onclick={() => uploadDialog?.showModal()}>Upload a file</button>
				{#if hasRef}
					<button type="button" class="btn-sticker bg-card text-ink px-3 py-1" disabled={busy} onclick={() => upload(undefined, false, true)}
						title="The reference's timing with empty lines: type the translation next to each one. Empty lines are never saved.">Write by hand</button>
				{/if}
			</div>
			{#if versions.length > 1}
				<div class="mt-1 flex flex-wrap items-center gap-2 text-xs" role="group" aria-label="Versions">
					<span class="text-muted">{versions.length} versions:</span>
					{#each versions as v, k (k)}
						<button type="button" class="max-w-96 truncate rounded-full border-2 border-line px-2 py-0.5 {version === k ? 'bg-sun text-on-fill' : 'bg-card'}"
							aria-pressed={version === k} title={v.file} onclick={() => (versionPick = k)}>{v.resolution || `Version ${k + 1}`} · {v.file}</button>
					{/each}
				</div>
			{/if}
			{#each versions.length > 1 ? [] : info.files as f (f)}
				<p class="mt-0.5 flex min-w-0 items-center gap-1 text-xs text-muted">
					<span class="truncate font-mono" title={f}>{f}</span>
					<button type="button" class="shrink-0 rounded border border-line/40 px-1 hover:text-ink" onclick={() => copy(f)}
						aria-label="Copy the file name" title="Copy the file name">{copied === f ? '✓ Copied' : '⧉ Copy'}</button>
				</p>
			{/each}
			<!-- The item's tracks, as in the list: the scored track highlighted, the reference outlined -->
			<div class="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted">
				<span class="flex items-center gap-1">Audio <TrackFlags langs={item.audio_languages} {lang} limit={8} /></span>
				<span class="flex items-center gap-1">Embedded subs
					<TrackFlags langs={uniq(inFile.map((s) => s.language))} {lang} limit={8} scored={scoredKind === 'embedded'}
						refLang={refStream?.kind === 'embedded' ? refStream.language : ''} notes={notesOf(inFile)}
						dim={uniq(inFile.map((s) => s.language)).filter((l) => !inFile.some((s) => s.language === l && s.readable))} /></span>
				<span class="flex items-center gap-1">External subs
					<TrackFlags langs={uniq(streams.filter((s) => s.kind === 'external').map((s) => s.language))} {lang} limit={8}
						scored={scoredKind === 'external'} refLang={refStream?.kind === 'external' ? refStream.language : ''}
						notes={notesOf(streams.filter((s) => s.kind === 'external'))} /></span>
			</div>
			{#if hasRef}
				<div class="mt-2 flex flex-wrap items-center gap-2 text-sm">
					<label for="ref">New subtitle in <b>{langName(lang)}</b>, timed against</label>
					<select id="ref" bind:value={refChoice} class="rounded border-2 border-line bg-card px-2 py-1">
						{#each readable as s (s.id)}
							<option value={s.id}>{s.language || '??'} · {subFormat(s.codec)}{s.timing_only ? ' (timing only)' : s.ai_text ? ' (read by AI)' : ''} · {s.title || s.codec}{s.forced ? ' · forced' : ''}{s.hearing_impaired ? ' · SDH' : ''}{s.kind === 'embedded' ? ' · embedded' : ''}{s.reading !== undefined ? ` · reading the file ${s.reading} %` : ''}</option>
						{/each}
					</select>
					<SubFormat codec={refStream?.codec ?? ''} />
					{#if refStream?.timing_only}<span class="text-xs text-muted">image subtitle: its timing aligns and scores, AI translation needs a text one</span>{/if}
					{#if refStream?.ai_text}<a class="text-xs underline" href="/items/{key}/subtitles/{lang}/pgs/{refStream.id}">text read by AI: see it</a>{/if}
					{#if view && refChoice !== view.draft.reference_id}
						<button type="button" class="btn-sticker px-2 py-0.5" onclick={realign} disabled={busy}>Re-align against this track (replaces edits)</button>
					{/if}
				</div>
				{#if refStream?.timing_only && aiOn}
					<PgsTextCard {base} {lang} stream={refStream} onready={() => load()} />
				{/if}
			{:else}
				<p class="mt-2 text-sm">
					No subtitle to time against (a text one, or PGS in the MKV): alignment and AI translation need one. Add an English sidecar subtitle in Plex to unlock them.
				</p>
			{/if}
			<p class="mt-2 text-xs text-muted">
				{#if onPlex}On Plex now: <span class="text-ink">{chipName(onPlex)}</span>{onPlex.kind === 'external' ? ` (${chipScore(onPlex)})` : ', in the file'}
				{:else}On Plex now: no {langName(lang)} subtitle selected{/if}
			</p>
			{#if info.ai_check}
				{@const c = info.ai_check}
				<p class="mt-1 text-xs">✦ AI checks score <b>{c.score}</b> (sync {c.sync} %, AI confidence {Math.round(c.confidence * 100)} %{c.verdict !== 'match' ? `, ${c.verdict.replace('_', ' ')}` : ''})
					<span class="text-muted">· checked {new Date(c.checked_at).toLocaleDateString()} on {streams.find((x) => x.id === c.stream_id)?.title || 'its track'}</span></p>
			{/if}
		</div>
		{#if view && report}
			<div class="text-right" aria-live="polite">
				{#if view.length}
					<p class="rounded-lg px-3 py-1 text-lg font-bold badge-sticker {view.poor ? 'bg-cherry' : 'bg-grass'}">
						{view.poor ? '⚠ Length doesn\'t match the film' : '✓ Length matches the film'}
					</p>
					<p class="mt-1 text-xs text-muted">
						Last line at {clock(view.length.last_end)}{view.length.film ? ` of ${clock(view.length.film)}` : ''} · no reference, so no sync score
					</p>
					{#if view.length.reason}<p class="mt-1 text-xs">{view.length.reason}</p>{/if}
				{:else}
					<p class="rounded-lg px-3 py-1 text-lg font-bold badge-sticker {view.poor ? 'bg-cherry' : 'bg-grass'}">
						{view.poor ? '⚠' : '✓'} {view.draft.fit?.segments?.length ? 'After alignment' : 'Sync quality'} {report.score} %, {quality}
					</p>
					<p class="mt-1 text-xs text-muted">
						{Math.round(report.coverage * 100)} % of reference speech covered · {Math.round(report.matched * 100)} % of lines matched
					</p>
					{#if handMade}
						<p class="mt-1 text-xs">{cues.filter((c) => c.text.trim()).length.toLocaleString()} of {cues.length.toLocaleString()} lines written: empty ones are not saved.</p>
					{/if}
					{#if chosen && chosen in scores && scores[chosen] !== report.score}
						<p class="mt-1 text-xs">The track in Plex scores {scores[chosen]} % as it is{view.draft.saved_at ? '' : ': save this draft to apply the re-timing'}.</p>
					{/if}
				{/if}
				<p class="mt-1 text-sm">
					{#if view.draft.saved_at}✓ Saved to Plex {new Date(view.draft.saved_at).toLocaleString()}{dirty || undo.length ? ' · edited since' : ''}
					{:else}Not saved yet{/if}
				</p>
			</div>
		{/if}
	</header>

	<!-- The tracks as tabs (#121, storyboard 03c): the open tab is the subtitle the editor below shows -->
	<section class="mt-4" aria-label="{langName(lang)} subtitles">
		<div role="tablist" aria-label="{langName(lang)} subtitle tracks" class="flex flex-wrap items-end gap-1 border-b-2 border-line">
			{#each tabTracks as s (s.id)}
				<button type="button" role="tab" aria-selected={chosen === s.id} disabled={busy}
					class="-mb-0.5 rounded-t-xl border-2 border-line px-3 py-1.5 text-left text-sm {chosen === s.id ? 'border-b-card bg-card' : 'bg-paper hover:bg-sun/20'}"
					title="{s.title || s.codec}{s.selected ? ' · selected in Plex' : ''}" onclick={() => pick(s)}>
					<b>{s.selected ? '▶ ' : ''}{chipName(s)} ·
						<span class={s.id in scores ? (scores[s.id] < (info?.threshold ?? 80) ? 'text-danger' : 'text-ok') : 'opacity-70'}>{chipScore(s)}</span></b>
					<span class="block max-w-56 truncate text-xs text-muted">in Plex · {originShort(s)}</span>
				</button>
			{/each}
			{#each looseDrafts as d (d.id)}
				<button type="button" role="tab" aria-selected={view?.draft.id === d.id} disabled={busy}
					class="-mb-0.5 rounded-t-xl border-2 border-dashed border-line px-3 py-1.5 text-left text-sm {view?.draft.id === d.id ? 'border-b-card bg-card' : 'bg-paper hover:bg-sun/20'}"
					title="Draft, not in Plex yet: {d.source}" onclick={() => (view?.draft.id === d.id ? flush().then(() => (view = null)) : open(d.id))}>
					<b>{d.source.startsWith('AI translation') ? '✦ ' : '✎ '}{langName(lang)} · draft</b>
					<span class="block max-w-56 truncate text-xs text-muted">{d.source}</span>
				</button>
			{/each}
			{#if !tabTracks.length && !looseDrafts.length}
				<p class="px-1 pb-2 text-sm text-muted">No {langName(lang)} subtitle{versions.length > 1 ? ' in this version' : ''} yet: get one with the actions above.</p>
			{/if}
		</div>
		{#if openTrack || openDraft}
			<div role="tabpanel" class="flex flex-wrap items-center gap-2 rounded-b-xl border-2 border-t-0 border-line bg-card px-3 py-2 text-sm">
				{#if openTrack}
					<span>Sync <b>{chipScore(openTrack)}</b> · {openTrack.selected ? 'in Plex, selected' : 'in Plex'} · {origin(openTrack).label}</span>
					<span class="flex-1"></span>
					{#if view && moments.length}
						<button type="button" class="btn-sticker px-2 py-0.5 text-xs font-semibold" disabled={busy} onclick={() => (checkVideo = true)}
							title="A final check on the real video: the start, the doubtful lines, the middle and the end. Nothing goes to Plex.">▶ Check on video…</button>
					{/if}
					{#if openTrack.can_auto_sync}
						<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5 text-xs" disabled={busy} onclick={() => upload(openTrack!.id, true)}
							title="Plex re-times the track from its voice-activity analysis of the audio">Plex sync</button>
					{/if}
					{#if !hasRef}
						{#if info?.validated === openTrack.id}<span class="badge-sticker rounded-full bg-grass px-2 py-0.5 text-xs font-semibold">✓ Validated</span>
						{:else}<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5 text-xs" disabled={busy} onclick={() => validate(openTrack!.id)}
							title="You checked this track by hand: the list counts it as in sync (until its file changes). Nothing in Plex changes.">Mark as validated</button>{/if}
					{/if}
					<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5 text-xs" disabled={busy} onclick={() => askDelete(openTrack!)}>Delete from Plex…</button>
				{:else if openDraft}
					<span>Draft, not in Plex yet · {openDraft.source}</span>
					<span class="flex-1"></span>
					{#if fileDraft}
						<button type="button" class="btn-sticker px-2 py-0.5 text-xs font-semibold" disabled={busy} onclick={pickFile}
							title="Wrong release or cut? Pick another file from the same search">Pick another file…</button>
					{/if}
					<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5 text-xs" disabled={busy} onclick={() => discard(openDraft!.id)}
						title="Nothing in Plex changes">Discard the draft</button>
				{/if}
			</div>
		{/if}
		{#if next}
			<p class="mt-2 flex flex-wrap items-center gap-2 rounded-lg bg-sun/30 p-2 text-sm" role="status">
				{view?.length ? 'Its length doesn\'t match the film.' : 'Poor sync with this one.'}
				<button type="button" class="btn-sticker px-2 py-0.5 text-xs" disabled={busy} onclick={() => tryCandidate(tried + 1)}>Try the next one: {next.release || next.id}</button>
			</p>
		{/if}
	</section>

	{#each unchecked as { s, d } (s.id)}
		<section class="mt-4 card-sticker bg-sky/20 p-4" aria-label="Written by AI checks">
			<div class="flex flex-wrap items-center gap-3">
				<span class="badge-sticker rounded-full bg-sky px-2.5 py-0.5 text-sm font-semibold">✦ Written by AI checks · {d.ai_score}</span>
				<span class="text-sm text-muted">Not checked by you yet</span>
				<span class="flex-1"></span>
				<button type="button" class="btn-sticker px-3 py-1 font-semibold" disabled={busy} onclick={() => keep(d)}>Keep · checked by me</button>
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={busy} onclick={() => pick(s)}>Check</button>
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={busy} onclick={() => askDelete(s)}>Reject…</button>
			</div>
			<p class="mt-2 text-sm">{d.source} · sync {chipScore(s)}</p>
			<p class="text-xs text-muted">Written to Plex on {when(d.saved_at)} by Find subtitles, without a review (AI checks score at the minimum).</p>
		</section>
	{/each}

	{#if streams.length}
		<details class="mt-4 card-sticker p-3 text-sm">
			<summary class="cursor-pointer font-semibold">All subtitle tracks ({streams.length}) · where each came from</summary>
			<ul class="mt-2 flex flex-col gap-1">
				{#each streams as s (s.id)}
					{@const o = origin(s)}
					<li class="flex flex-wrap items-center gap-3 border-t border-line/15 pt-1">
						<b class="w-24">{langName(s.language)}</b>
						<span class="min-w-0 flex-1 basis-48 truncate">{draftOf(s)?.source || s.title || s.codec.toUpperCase()}
							<span class="text-xs text-muted">· {s.kind === 'external' ? 'external' : 'in the file'}{s.selected ? ' · selected in Plex' : ''}{s.id === info?.reference_id ? ' · the reference' : ''}</span></span>
						<span class="badge-sticker rounded-full px-2 py-0.5 text-xs font-semibold {o.cls}">{o.label}</span>
					</li>
				{/each}
			</ul>
		</details>
	{/if}


	<dialog bind:this={uploadDialog} class="relative m-auto w-[min(56rem,94vw)] card-sticker p-4 text-sm text-ink backdrop:bg-night/60" aria-label="Upload your own file">
		<button type="button" class="absolute top-2 right-3 text-lg text-muted hover:text-ink" aria-label="Close" onclick={() => uploadDialog?.close()}>✕</button>
		<label
			class="flex cursor-pointer flex-col items-center justify-center gap-1 rounded-xl border-3 border-dashed border-line p-5 text-center text-sm {dragOver ? 'bg-sun/30' : 'bg-card'}"
			ondragover={(e) => (e.preventDefault(), (dragOver = true))}
			ondragleave={() => (dragOver = false)}
			ondrop={(e) => (e.preventDefault(), (dragOver = false), upload(e.dataTransfer?.files[0]))}
		>
			<span class="font-semibold">{busy ? (hasRef ? 'Aligning…' : 'Reading…') : 'Upload your own file'}</span>
			<span class="text-muted">Drop or pick a .srt, .ass, .ssa or .vtt (2 MB max). Any encoding; {hasRef ? 'it is aligned to the reference automatically' : 'saved as is, no automatic alignment'}.</span>
			<input type="file" accept=".srt,.ass,.ssa,.vtt,text/plain" class="sr-only" disabled={busy}
				onchange={(e) => upload((e.currentTarget as HTMLInputElement).files?.[0])} />
		</label>
	</dialog>

	<dialog bind:this={findDialog} class="relative m-auto w-[min(56rem,94vw)] card-sticker p-4 text-sm text-ink backdrop:bg-night/60" aria-labelledby="find-title">
		<button type="button" class="absolute top-2 right-3 text-lg text-muted hover:text-ink" aria-label="Close" onclick={() => findDialog?.close()}>✕</button>
			<div class="flex flex-wrap items-center gap-2 pr-6">
				<h2 id="find-title" class="font-semibold">{view && fileDraft ? 'Pick another file' : 'Find a subtitle'} · {langName(lang)}</h2>
				{#if list?.quota}
					<span class="ml-auto text-xs text-muted">OpenSubtitles.com: {list.quota.remaining} of {list.quota.allowed} downloads left today</span>
				{/if}
			</div>
			<div class="mt-2 flex flex-wrap gap-2" role="group" aria-label="How to search">
				<button type="button" class="badge-sticker rounded-full px-3 py-0.5 {findMode === 'auto' ? 'bg-sun font-semibold text-on-fill' : 'bg-card'}" aria-pressed={findMode === 'auto'}
					onclick={() => openFind('auto')}>Automatic search{found ? ` (${found.candidates.length})` : ''}</button>
				<button type="button" class="badge-sticker rounded-full px-3 py-0.5 {findMode === 'hand' ? 'bg-sun font-semibold text-on-fill' : 'bg-card'}" aria-pressed={findMode === 'hand'}
					onclick={() => openFind('hand')}>Search by hand</button>
				{#if findMode === 'auto'}
					<button type="button" class="btn-sticker px-2 py-0.5 text-xs" onclick={search} disabled={searching || busy}>
						{searching ? 'Searching…' : found ? 'Search again' : 'Search for subtitles'}
					</button>
				{/if}
			</div>
			{#if findMode === 'hand'}
				<form class="mt-2 grid grid-cols-2 gap-2 rounded-xl border-2 border-line bg-paper p-3 sm:grid-cols-[1fr_5rem_5rem_auto] sm:items-end" onsubmit={searchByHand}>
					<label class="col-span-2 flex flex-col gap-1 text-xs sm:col-span-1">Words to search (title, release name…)
						<input class="input-sticker px-2 py-1 text-base" bind:value={handQ} maxlength="200" required /></label>
					{#if item?.type === 'episode'}
						<label class="flex flex-col gap-1 text-xs">Season<input class="input-sticker w-full px-2 py-1 text-base" inputmode="numeric" pattern="[0-9]*" bind:value={handSeason} /></label>
						<label class="flex flex-col gap-1 text-xs">Episode<input class="input-sticker w-full px-2 py-1 text-base" inputmode="numeric" pattern="[0-9]*" bind:value={handEpisode} /></label>
					{:else}<span class="hidden sm:block"></span><span class="hidden sm:block"></span>{/if}
					<button type="submit" class="col-span-2 btn-sticker px-3 py-1 font-semibold sm:col-span-1" disabled={searching || busy || !handQ.trim()}>{searching ? 'Searching…' : 'Search OpenSubtitles.com'}</button>
					<p class="col-span-2 text-xs text-muted sm:col-span-4">Filled in with the {item?.type === 'episode' ? "show's" : "film's"} title; try its original title, another spelling or a release name.
						Plex's search can't take words, so this searches OpenSubtitles.com only. Searching is free; trying a result uses one download.</p>
				</form>
			{/if}
			{#if list}
				{#each Object.entries(list.errors) as [src, msg] (src)}<p class="mt-1 text-danger">{src === 'plex' ? 'Plex' : 'OpenSubtitles.com'}: {msg}</p>{/each}
				{#if !list.opensubtitles}<p class="mt-1 text-xs text-muted">Add an OpenSubtitles.com API key in Settings to search it{findMode === 'hand' ? '' : ' too, by file hash'}.</p>{/if}
				{#if list.candidates.length}
					<p class="mt-1 text-xs text-muted">{list.query ? `${list.candidates.length} result${list.candidates.length === 1 ? '' : 's'} for "${list.query}". ` : ''}Ranked by file hash match, then how close the release name is to <span class="font-mono">{list.release || 'the file'}</span>{list.fps ? `, frame rate (${list.fps} fps)` : ''}, then downloads; a name that says another show, episode or film comes last{hasRef ? '' : ' (no sync score can be measured without a reference)'}. Trying one downloads it.</p>
					<div class="mt-2 max-h-[50vh] overflow-auto">
					<table class="w-full text-left text-xs">
						<thead class="text-muted"><tr><th class="py-1">Release</th><th>Source</th><th>Name says</th><th>Hash</th><th>fps</th><th>Downloads / score</th><th></th></tr></thead>
						<tbody>
							{#each list.candidates as c, i (c.source + c.id)}
								<tr class="border-t border-line/20 {tried === i ? 'bg-sun/15 font-semibold' : ''} {c.name_check === 'other' && !c.hash_match ? 'text-muted' : ''}">
									<td class="max-w-[20rem] truncate py-1 font-mono" title={c.release}>{c.release || '—'}{c.hearing_impaired ? ' · SDH' : ''}{c.machine_made ? ' · machine translated' : ''}</td>
									<td>{c.source === 'plex' ? `Plex${c.provider ? ` (${c.provider})` : ''}` : 'OpenSubtitles.com'}</td>
									<td class="whitespace-nowrap {c.name_check === 'other' ? 'text-danger' : c.name_check === 'same' ? 'text-ok' : ''}">{c.name_check === 'same' ? `✓ ${c.name_says}` : c.name_check === 'other' ? `✗ ${c.name_says}` : '—'}</td>
									<td>{c.hash_match ? '✓' : ''}</td>
									<td class={c.fps_match < 0 ? 'text-danger' : ''}>{c.fps ? c.fps : '—'}</td>
									<td>{c.source === 'plex' ? `score ${c.downloads}` : c.downloads}</td>
									<td class="text-right">
										<button type="button" class="btn-sticker px-2 py-0.5" disabled={busy} onclick={() => tryCandidate(i)}>
											{busy && tried === i ? 'Downloading…' : 'Try this one'}
										</button>
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
					</div>
					{#if findMode === 'auto'}<p class="mt-1 text-xs text-muted">A Plex result is downloaded by Plex onto the item and stays there as its own track: once you have saved yours, delete it with 🗑 on its chip.</p>{/if}
				{:else}<p class="mt-1 text-muted">No subtitle found in {langName(lang)}{list.query ? ` for "${list.query}"` : ''}.</p>{/if}
			{/if}
	</dialog>

	{#if aiOn}
		<dialog bind:this={audioDialog} class="relative m-auto w-[min(40rem,94vw)] card-sticker p-4 text-ink backdrop:bg-night/60" aria-labelledby="audio-title" onclose={() => (audioOpen = false)}>
			<button type="button" class="absolute top-2 right-3 text-lg text-muted hover:text-ink" aria-label="Close" onclick={() => audioDialog?.close()}>✕</button>
			{#if audioOpen}<AudioPlan itemKey={key} {lang} title={planLabel} onclose={() => audioDialog?.close()} />{/if}
		</dialog>
	{/if}

	{#if aiOn && textRef}
		<dialog bind:this={aiDialog} class="relative m-auto w-[min(56rem,94vw)] card-sticker p-4 text-sm text-ink backdrop:bg-night/60" aria-labelledby="ai-title">
			<button type="button" class="absolute top-2 right-3 text-lg text-muted hover:text-ink" aria-label="Close" onclick={() => aiDialog?.close()}>✕</button>
				<div class="flex flex-wrap items-center gap-2">
					<h2 id="ai-title" class="font-semibold">✨ Translate with AI</h2>
					<span class="text-xs text-muted">The reference track ({readable.find((s) => s.id === refChoice)?.language ?? '—'}) translated into {lang}, line by line, keeping its timing.</span>
				</div>
				{#if !estimateFor}
					<button type="button" class="btn-sticker mt-2 px-2 py-0.5 text-xs" onclick={estimateAI} disabled={!!aiBusy || busy}>
						{aiBusy === 'estimate' ? 'Reading the reference…' : 'Estimate the cost'}
					</button>
				{:else}
					{#if estimate?.merged_from}
						<p class="mt-2 rounded-lg bg-sun/30 p-2 text-xs" role="status">
							⚠ The reference is live roll-up captions (a new cue for every word): its {estimate.merged_from.toLocaleString()} cues
							are merged into {(estimateFor.cues + estimate.lyrics).toLocaleString()} whole lines before translating, so each line is sent once.
						</p>
					{/if}
					<p class="mt-2 text-xs">
						{estimateFor.cues.toLocaleString()} lines{#if estimate?.lyrics} (♪ {estimate.lyrics.toLocaleString()} lines of song lyrics kept as they are){/if}{#if estimateFor.wordless}, {estimateFor.wordless.toLocaleString()} without words kept as they are{/if}:
						<b>{estimateFor.sent.toLocaleString()} sent</b> to the model, by number only.
					</p>
					{#if !estimateFor.sent}
						<p class="mt-2">Nothing to translate: <b>no cost</b>.</p>
					{:else if estimateFor.cached}
						<p class="mt-2">Already translated by these models: <b>no cost</b>.</p>
					{:else}
						<!-- On a phone the steps stack, one block each, so no column is cut (#189) -->
						<ul class="mt-2 divide-y divide-line/20 border-b-2 border-line text-xs sm:hidden">
							{#each estimateFor.steps as st (st.step)}
								<li class="py-1.5">
									<p><b>{st.step}</b> <span class="font-mono [overflow-wrap:anywhere]">{st.model}{st.reasoning ? ` · reasoning ${st.reasoning}` : ''}</span></p>
									{#if st.reused}
										<p class="text-muted">reused from another episode: no cost</p>
									{:else}
										<p class="text-muted">{st.step === 'escalate' ? '≤ ' : ''}{st.requests} request{st.requests === 1 ? '' : 's'} · tokens {st.input_tokens.toLocaleString()} ({st.cached_tokens.toLocaleString()}) / {st.output_tokens.toLocaleString()}{st.calibrated ? ' ✓' : ''}</p>
										<p>Now <b>{usd(st.cost)}</b> · Batch <b>{usd(st.batch_cost)}</b>{st.has_batch ? '' : ' *'}</p>
									{/if}
								</li>
							{/each}
						</ul>
						<p class="mt-1 text-xs font-semibold sm:hidden">Total: now {usd(estimateFor.cost)} · batch {usd(estimateFor.batch_cost)}</p>
						<p class="text-xs text-muted sm:hidden">{estimateFor.steps.every((st) => st.reused || st.calibrated) ? '✓ calibrated on past jobs, reasoning included' : '✓ = calibrated on past jobs; the others leave out reasoning'}</p>
						<div class="mt-2 hidden sm:block">
						<table class="w-full text-left text-xs [&_td]:px-1.5 [&_th]:px-1.5">
							<thead class="text-muted">
								<tr><th class="py-1">Step</th><th>Model</th><th class="text-right">Requests</th><th class="text-right">Tokens in (cached) / out</th><th class="text-right">Now</th><th class="text-right">Batch</th></tr>
							</thead>
							<tbody>
								{#each estimateFor.steps as st (st.step)}
									<tr class="border-t border-line/20">
										<td class="py-1 font-semibold">{st.step}</td>
										<td class="max-w-[16rem] truncate font-mono" title={st.model}>{st.model}{st.reasoning ? ` · reasoning ${st.reasoning}` : ''}</td>
										{#if st.reused}
											<td colspan="4" class="text-right text-muted">reused from another episode: no cost</td>
										{:else}
											<td class="text-right">{st.step === 'escalate' ? '≤ ' : ''}{st.requests}</td>
											<td class="text-right" title={st.calibrated ? `Corrected with the real tokens of ${st.calibrated} finished job${st.calibrated > 1 ? 's' : ''} (reasoning included)` : 'Raw estimate: no finished job with this model yet'}>{st.input_tokens.toLocaleString()} ({st.cached_tokens.toLocaleString()}) / {st.output_tokens.toLocaleString()}{st.calibrated ? ' ✓' : ''}</td>
											<td class="text-right">{usd(st.cost)}</td>
											<td class="text-right" title={st.has_batch ? '' : 'This model has no batch variant: batch costs the same'}>{usd(st.batch_cost)}{st.has_batch ? '' : ' *'}</td>
										{/if}
									</tr>
								{/each}
								<tr class="border-t-2 border-line font-semibold">
									<td class="py-1" colspan="4">Total{estimateFor.steps.every((st) => st.reused || st.calibrated) ? ' (✓ calibrated on past jobs, reasoning included)' : ' (✓ = calibrated on past jobs; the others leave out reasoning)'}</td>
									<td class="text-right">{usd(estimateFor.cost)}</td>
									<td class="text-right">{usd(estimateFor.batch_cost)}</td>
								</tr>
							</tbody>
						</table>
						</div>
					{/if}
					<fieldset class="mt-3 flex flex-wrap gap-4 text-sm">
						<legend class="sr-only">How to run it</legend>
						<label class="inline-flex flex-wrap items-baseline gap-x-1"><input type="radio" bind:group={mode} value="now" /> Translate now <span class="text-xs text-muted">({usd(estimateFor.cost)})</span></label>
						<label class="inline-flex flex-wrap items-baseline gap-x-1"><input type="radio" bind:group={mode} value="batch" /> Run as a background job <span class="text-xs text-muted">({usd(estimateFor.batch_cost)}, within 24 h, usually minutes)</span></label>
					</fieldset>
					<button type="button" class="btn-sticker mt-2 px-2 py-0.5 text-xs font-semibold" onclick={translateAI}
						disabled={!!aiBusy || busy || job?.state === 'running'}>
						{aiBusy === 'translate' ? 'Starting…' : estimateFor.cached || !estimateFor.sent ? 'Open the translation' : 'Start ▶'}
					</button>
				{/if}
				{#if job}
					<p class="mt-2 rounded-lg bg-paper p-2 text-xs" aria-live="polite">
						Job <a href="/jobs/{job.id}" class="font-semibold underline">#{job.id}</a>:
						{#if job.state === 'running'}{job.step}{job.step_total > 1 ? ` ${job.step_done}/${job.step_total}` : ''}… {usd(job.cost)} spent so far.
							{job.mode === 'batch' ? 'It runs in the background: you can leave this page, it is listed under Jobs.' : ''}
						{:else if job.state === 'ready'}ready ({usd(job.cost)}). {#if job.mode === 'batch'}<button type="button" class="underline" onclick={() => open(job!.draft_id)}>Open its draft</button>{/if}
						{:else}{job.state}: {job.error}{/if}
					</p>
				{/if}
				<p class="mt-1 text-xs text-muted">
					The model reads the whole script first (a bible of characters, tu/vous and names), translates it, then a review
					fixes what is wrong; it sees the title, synopsis and character names, and only the lines' text: their timing never
					changes. The draft is labelled AI, and so is the file saved to Plex.
				</p>
		</dialog>
	{/if}

	{#if view}
		<!-- Fit and toolbar -->
		<section class="mt-4 flex flex-wrap items-center gap-2 text-sm">
			<span class="badge-sticker bg-paper px-2 py-0.5 text-ink">Auto-alignment: {view.fit_label || (view.draft.reference_id ? 'none, kept as Plex timed it' : 'none, no reference')}</span>
			<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5" onclick={doUndo} disabled={!undo.length}>↶ Undo</button>
			<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5" onclick={doRedo} disabled={!redo.length}>↷ Redo</button>
			{#if hasRef}
				<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5" onclick={realign} disabled={busy}>Reset to auto-alignment</button>
			{/if}
			{#if view.draft.raw.length && !handMade}
				<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5" onclick={resetToOriginal} disabled={busy}
					title="Back to the file's own timing and text, as downloaded or uploaded. Undo with Ctrl+Z.">Reset to the original file</button>
			{/if}
			<span class="text-xs text-muted">{dirty || saving ? 'Saving draft…' : 'Draft saved'}</span>
			<span class="ml-auto flex flex-wrap gap-2">
				{#if aiOn && hasRef && !isAIDraft && !streams.find((s) => s.id === view?.draft.reference_id)?.timing_only}
					<button type="button" class="btn-sticker bg-card text-ink px-3 py-1" onclick={matchAI} disabled={busy || !!aiBusy}
						title="Sends 40 sampled line pairs (this subtitle and the reference) to the AI model, which says which ones don't mean the same thing: a wrong {item?.show ? 'episode' : 'film'} or release shows up as many. Costs a fraction of a cent.">
						✦ {aiBusy === 'match' ? 'Checking…' : `Is it the right ${item?.show ? 'episode' : 'film'}?`}
						{#if view.draft.ai_checked_at && aiBusy !== 'match'}<span class="text-xs font-normal text-muted">Last check: {view.draft.ai_mismatches.length ? `${view.draft.ai_mismatches.length} sampled line${view.draft.ai_mismatches.length === 1 ? '' : 's'} don't match` : 'every sampled line matches'}</span>{/if}
					</button>
				{/if}
				{#if moments.length}
					<button type="button" class="btn-sticker bg-card text-ink px-3 py-1" onclick={() => (checkVideo = true)} disabled={busy}
						title="A final check on the real video before or after saving: the start, the doubtful lines, the middle and the end. Nothing goes to Plex.">▶ Check on video…</button>
				{/if}
				<a class="btn-sticker bg-card text-ink px-3 py-1" href="{base}/drafts/{view.draft.id}/file" download onclick={download}>Download .srt</a>
				<button type="button" class="btn-sticker px-3 py-1 font-semibold" onclick={openSave} disabled={busy}>Save to Plex…</button>
			</span>
		</section>
		{#if hasRef}
			<details class="mt-2 text-xs text-muted">
				<summary class="cursor-pointer">How does auto-alignment work?</summary>
				<p class="mt-1 max-w-3xl">
					It compares only <em>when</em> lines are on screen, not the words, with the reference track. It first tries the usual
					frame-rate differences (25, 24, 23.976 fps): a subtitle made for another frame rate drifts further off as the film goes on,
					so all its times are stretched (“×1.043 (25 → 23.976 fps)”). Then it finds the shift that makes the most speech overlap
					(“+2.4 s”). When the releases differ (an extra or missing scene), it can cut the subtitle into parts with their own
					shift (“cut at 41:12”). It can't fix one line placed wrong inside a part, and needs a reference with most of the dialogue.
					The “Downloaded” lane and the “was …” under each line show the file's own timing; the score compares the aligned lines with the reference.
				</p>
			</details>
		{/if}
		{#if aiNote}<p class="mt-2 text-sm" role="status">{aiNote}</p>{/if}
		{#if plexSync}
			<p class="mt-2 text-sm" role="status">
				{#if !plexSync.changed}<span class="text-danger">⚠ Plex found no match: this may be the wrong film.</span> Plex returns a track unchanged when its voice-activity sync can't fit it.
				{:else if plexSync.plex === undefined}Re-timed by Plex (one shift of {((plexSync.shift_ms ?? 0) / 1000).toFixed(1)} s).
					{#if plexSync.validated}<b class="text-ok">✓ Validated:</b> a small shift, and the film's character names are in it.
					{:else if Math.abs(plexSync.shift_ms ?? 0) > 500}The track on Plex is off by that much: save this draft, then run Plex sync on the new track to validate it.{/if}
				{:else}Plex sync (voice activity): <b>{plexSync.plex} %</b>{plexSync.ours !== undefined ? ` · our alignment: ${plexSync.ours} %` : ''}.{/if}
				{#if plexSync.names}{@const n = plexSync.names}
					{n.verdict === 'right' ? 'Right film' : n.verdict === 'wrong' ? '⚠ Probably another film' : "Can't tell the film"}
					from the characters' names (TMDB): {n.names.length ? `${n.found.length} of ${n.names.length} found, ${n.mentions} mentions` : 'none usable'}.
				{/if}
				{#if plexSync.ours !== undefined}“Reset to auto-alignment” switches to ours.{/if}
			</p>
		{/if}
		{#if saved}<p class="mt-2 text-sm text-ok" role="status">Uploaded to Plex. The item was re-read and its checks updated.</p>{/if}
		{#if view.draft.raw_stream_id && externals.some((s) => s.id === view!.draft.raw_stream_id)}
			<p class="mt-2 text-xs text-muted">Plex's raw download of this subtitle (track #{view.draft.raw_stream_id}) stays in Plex next to what you save: delete it from its tab above.</p>
		{/if}

		<!-- One synced view (#123, storyboard 03d): the whole film's sync over the lanes -->
		<div class="mt-3">
			<SyncView reference={view.draft.reference} {cues} raw={view.draft.raw} fit={view.draft.fit}
				matches={fresh && view.draft.reference.length ? report!.cues.map((c) => c.match) : null}
				refMatched={view.analysis.ref_matched} {cueMatched} {cueIssues} {selected}
				refLabel={langName(streams.find((s) => s.id === view?.draft.reference_id)?.language ?? '') || 'Reference'} label={langName(lang)}
				onselect={selectCue} onretime={(i, start, end) => at(i, { start, end })} onshift={shiftRange} onwindow={(w) => (win = w)}
				onwatch={(t) => (watchAt = t)} />
		</div>

		{#if selected !== null && cues[selected]}
			<div class="sticky top-0 z-10 mt-3 flex flex-wrap items-center gap-2 card-sticker p-2 text-sm">
				<span class="font-semibold">Line {selected + 1}</span>
				<label class="flex items-center gap-1">Shift this and every later line by
					<input class="w-20 rounded border-2 border-line bg-card px-1" inputmode="decimal" placeholder="+1.5" bind:value={shiftBy}
						onkeydown={(e) => e.key === 'Enter' && shiftAfter()} /> s</label>
				<button type="button" class="btn-sticker px-2 py-0.5" onclick={shiftAfter} disabled={!shiftBy}>Shift</button>
				<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5" onclick={() => snap(selected!)} disabled={!fresh || report!.cues[selected].match < 0}>Snap to reference</button>
			</div>
		{/if}

		<!-- Side-by-side line list: the lines in the timeline's window -->
		<section class="mt-3" aria-label="Lines">
			<div class="mb-2 flex flex-wrap items-center gap-2 text-sm">
				<div class="flex overflow-hidden rounded-lg border-2 border-line" role="group" aria-label="Lines shown">
					<button type="button" class="px-2 py-0.5 {filter === 'all' ? 'bg-sun text-on-fill' : 'bg-card'}" aria-pressed={filter === 'all'} onclick={() => (filter = 'all')}>All {inWin.length.toLocaleString()}</button>
					<button type="button" class="border-l-2 border-line px-2 py-0.5 {filter === 'warn' ? 'bg-sun text-on-fill' : 'bg-card'}" aria-pressed={filter === 'warn'} onclick={() => (filter = 'warn')}>⚠ Warnings {warned.length.toLocaleString()}</button>
					<button type="button" class="border-l-2 border-line px-2 py-0.5 {filter === 'error' ? 'bg-sun text-on-fill' : 'bg-card'}" aria-pressed={filter === 'error'} onclick={() => (filter = 'error')}>✕ Errors {errored.length.toLocaleString()}</button>
				</div>
				<span class="text-xs text-muted" aria-live="polite">
					{inWin.length.toLocaleString()} line{inWin.length === 1 ? '' : 's'} {win.whole ? 'in the whole film' : `between ${clock(win.start)} and ${clock(win.end)}`}
					{#if filter === 'all' && !showAll && inWin.length > sample.length}
						· {sample.length} at random ·
						<button type="button" class="text-link hover:underline" onclick={() => (showAll = true)}>Show all {inWin.length.toLocaleString()} lines</button>
						· <button type="button" class="text-link hover:underline" onclick={draw}>🔀 Other lines</button>
					{:else if filter === 'all' && showAll && inWin.length > 5}
						· <button type="button" class="text-link hover:underline" onclick={() => ((showAll = false), draw())}>Show 5 at random</button>
					{/if}
				</span>
			</div>
			<div class="hidden grid-cols-[3rem_9rem_1fr_1fr_8rem] gap-2 px-2 text-xs font-semibold text-muted md:grid">
				<span>#</span><span>Time</span><span>Reference{#if refPgs}<span class="font-normal text-muted">{' · PGS, pictures from the file'}</span>{/if}</span><span>Proposed</span><span></span>
			</div>
			<ol class="space-y-1">
				{#each listed as i (i)}
					{@const c = cues[i]}
					{@const issues = issuesOf(i)}
					{@const rc = refCue(i)}
					<li id="cue-{i}" style="content-visibility:auto;contain-intrinsic-size:auto 5rem"
						class="grid grid-cols-1 gap-2 rounded-lg border-2 p-2 text-sm md:grid-cols-[3rem_9rem_1fr_1fr_8rem] {selected === i ? 'border-ink bg-sun/15' : 'border-line/20 bg-card'}">
						<button type="button" class="text-left font-mono text-muted" onclick={() => (selected = i)} aria-label="Select line {i + 1}">{i + 1}</button>
						<div>
							<div class="flex gap-1 md:flex-col">
								<input aria-label="Line {i + 1} start" class="w-full rounded border border-line/40 bg-paper px-1 font-mono text-xs" value={stamp(c.start)}
									onchange={(e) => setTime(i, 'start', e.currentTarget.value, e.currentTarget)} onfocus={() => (selected = i)} />
								<input aria-label="Line {i + 1} end" class="w-full rounded border border-line/40 bg-paper px-1 font-mono text-xs" value={stamp(c.end)}
									onchange={(e) => setTime(i, 'end', e.currentTarget.value, e.currentTarget)} onfocus={() => (selected = i)} />
							</div>
							{#if c.orig && c.orig.start !== c.start}
								<span class="mt-0.5 block font-mono text-[10px] whitespace-nowrap text-muted" title="Timing in the downloaded file">was {stamp(c.orig.start).slice(0, -2)} ({shiftText(c.start - c.orig.start)})</span>
							{/if}
						</div>
						{#if refPgs && rc && rc.text === '[image subtitle]'}
							<p><span class="text-xs text-muted md:hidden">Reference: </span><PgsCaption itemKey={key} stream={refPgs} at={Math.round((rc.start + rc.end) / 2)} fallback={rc.text} /></p>
						{:else}
							<p class="whitespace-pre-line text-muted"><span class="text-xs md:hidden">Reference: </span>{refText(i).replace(/<[^>]+>/g, '') || '—'}</p>
						{/if}
						<div>
							<textarea aria-label="Line {i + 1} text" rows={Math.max(2, c.text.split('\n').length)} class="w-full rounded border border-line/40 bg-paper px-1"
								value={c.text} onchange={(e) => at(i, { text: e.currentTarget.value })} onfocus={() => (selected = i)}></textarea>
							{#if issues.length}
								<ul class="mt-1 flex flex-wrap gap-1">
									{#each issues as is (is)}
										<li class="badge-sticker rounded-full px-1.5 text-xs {isWarning(is) ? 'bg-sun' : 'bg-cherry'}">{isWarning(is) ? '⚠' : '✕'} {issueText[is] ?? is}</li>
									{/each}
								</ul>
							{/if}
						</div>
						<div class="flex flex-wrap content-start gap-1 text-xs">
							<button type="button" class="rounded border border-line px-1.5" onclick={() => split(i)} title="Split in two">Split</button>
							<button type="button" class="rounded border border-line px-1.5" onclick={() => merge(i)} disabled={i === cues.length - 1} title="Merge with the next line">Merge ↓</button>
							<button type="button" class="rounded border border-line px-1.5" onclick={() => add(i)} title="Add a line after">Add</button>
							<button type="button" class="rounded border border-line px-1.5 text-danger" onclick={() => remove(i)} title="Delete">Delete</button>
						</div>
					</li>
				{:else}
					<li class="p-2 text-sm text-muted">{filter === 'all' ? 'No line in this part of the timeline.' : `No ${filter === 'warn' ? 'warning' : 'error'} in this part of the timeline.`}</li>
				{/each}
			</ol>
		</section>
		{#if report}
			<p class="mt-3 text-sm text-muted">
				Issues: {Object.entries(report.issues).map(([k, n]) => `${issueText[k] ?? k}: ${n}`).join(' · ') || 'none'}
			</p>
		{/if}
	{/if}
{:else if !error}
	<p class="mt-4 text-muted">Loading…</p>
{/if}

<dialog bind:this={saveDialog} class="m-auto w-[min(32rem,92vw)] card-sticker p-5 text-ink backdrop:bg-night/60" aria-labelledby="save-title">
	{#if view && report}
		<h2 id="save-title" class="text-lg font-semibold">Upload this subtitle to Plex?</h2>
		<dl class="mt-3 grid grid-cols-[9rem_1fr] gap-y-1 text-sm">
			<dt class="text-muted">File name</dt><dd class="[overflow-wrap:anywhere] font-mono text-xs">{fileName}</dd>
			<dt class="text-muted">Language</dt><dd>{lang}</dd>
			<dt class="text-muted">Lines</dt><dd>{cues.length}</dd>
			<dt class="text-muted">Sync quality</dt><dd>{report.score} % ({quality})</dd>
			<dt class="text-muted">Source</dt><dd>{view.draft.source}</dd>
			<dt class="text-muted">Alignment</dt><dd>{view.fit_label}</dd>
		</dl>
		<fieldset class="mt-3 space-y-1 text-sm">
			<label class="flex items-center gap-2"><input type="checkbox" bind:checked={opts.forced} /> Forced (foreign parts only)</label>
			<label class="flex items-center gap-2"><input type="checkbox" bind:checked={opts.hearing_impaired} /> SDH (for the deaf and hard of hearing)</label>
			<label class="flex items-center gap-2"><input type="checkbox" bind:checked={opts.select} /> Make it the selected subtitle in Plex</label>
			{#if view.poor}
				<label class="flex items-center gap-2 font-semibold text-danger">
					<input type="checkbox" bind:checked={opts.override} /> {view.length ? 'Length doesn\'t match the film' : `Sync is below ${view.threshold} %`}: save anyway
				</label>
			{/if}
		</fieldset>
		{#if view.draft.saved_at}<p class="mt-2 text-xs text-muted">Saved before: Plex will list a second track.</p>{/if}
		{#if saveError}<p class="mt-2 text-sm text-danger" role="alert">{saveError}</p>{/if}
		<div class="mt-4 flex justify-end gap-2">
			<button type="button" class="btn-sticker bg-card text-ink px-3 py-1" onclick={() => saveDialog.close()}>Cancel</button>
			<button type="button" class="btn-sticker px-3 py-1 font-semibold" onclick={save} disabled={busy || (view.poor && !opts.override)}>
				{busy ? 'Uploading…' : 'Upload to Plex'}
			</button>
		</div>
	{/if}
</dialog>

<dialog bind:this={deleteDialog} class="m-auto w-[min(32rem,92vw)] card-sticker p-5 text-ink backdrop:bg-night/60" aria-labelledby="delete-title">
	{#if toDelete}
		<h2 id="delete-title" class="text-lg font-semibold">Delete <em>{langName(toDelete.language)}{toDelete.forced ? ' forced' : ''} ({chipScore(toDelete)})</em> from Plex?</h2>
		<p class="mt-2 text-sm">This can't be undone. <span class="font-mono text-xs [overflow-wrap:anywhere]">{toDelete.title || toDelete.codec}</span></p>
		<p class="mt-2 text-xs text-muted">
			A subtitle Plex downloaded, or one that was uploaded, is deleted. A .srt file sitting next to the media file may only be hidden by Plex
			and come back at the next library scan: remove that file on disk to get rid of it.
		</p>
		{#if deleteError}<p class="mt-2 text-sm text-danger" role="alert">{deleteError}</p>{/if}
		<div class="mt-4 flex justify-end gap-2">
			<button type="button" class="btn-sticker bg-card text-ink px-3 py-1" onclick={() => deleteDialog.close()}>Cancel</button>
			<button type="button" class="btn-sticker bg-cherry px-3 py-1 font-semibold" onclick={deleteTrack} disabled={busy}>{busy ? 'Deleting…' : 'Delete from Plex'}</button>
		</div>
	{/if}
</dialog>

{#if autoPlan && item}
	<PlanSheet title="Find subtitles · 1 {item.show ? 'episode' : 'item'}" subtitle={planLabel} mode="ai_checks"
		items={[{ rating_key: key, lang, state: externals.length ? 'desync' : 'missing', label: planLabel }]} onclose={() => (autoPlan = false)} />
{/if}
{#if checkPlan && item}
	<PlanSheet title="✦ Check with AI · 1 {item.show ? 'episode' : 'item'}" subtitle={planLabel} mode="check"
		items={[{ rating_key: key, lang, state: 'synced', label: planLabel }]} onclose={() => (checkPlan = false)} />
{/if}
{#if checkVideo && view && moments.length}
	<ClipDialog itemKey={key} version={Math.max(0, version)} {moments} reference={view.draft.reference} {cues}
		refLabel={langName(streams.find((s) => s.id === view?.draft.reference_id)?.language ?? '') || 'Reference'} pgs={refPgs} label={langName(lang)}
		onnudge={isAIDraft ? undefined : shiftRange} validateLabel={checkMark?.label} onvalidate={checkMark?.run} onclose={() => (checkVideo = false)} />
{/if}
{#if watchAt !== null && view}
	<ClipDialog itemKey={key} version={Math.max(0, version)} at={watchAt} reference={view.draft.reference} {cues}
		refLabel={langName(streams.find((s) => s.id === view?.draft.reference_id)?.language ?? '') || 'Reference'} pgs={refPgs} label={langName(lang)}
		onnudge={shiftRange} onclose={() => (watchAt = null)} />
{/if}
