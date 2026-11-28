<script lang="ts">
	import { page } from '$app/state';
	import { api, ApiError, episodeCode, type AIStatus, type Cue, type ItemDetail, type SubtitleAIEstimate, type SubtitleCandidates, type SubtitleDraftView, type SubtitleInfo} from '#lib/api.ts';
	import SubtitleTimeline from '#lib/components/SubtitleTimeline.svelte';

	// Subtitle studio (#105): a target-language subtitle aligned against a
	// reference track already in Plex, checked and edited line by line, then
	// uploaded to Plex on an explicit click.
	const key = $derived(page.params.key ?? '');
	const lang = $derived(page.params.lang ?? '');
	const base = $derived(`/api/items/${key}/subtitles`);

	let item = $state<ItemDetail | null>(null);
	let info = $state<SubtitleInfo | null>(null);
	let view = $state<SubtitleDraftView | null>(null);
	let cues = $state<Cue[]>([]);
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
			if (info.drafts.length && !view) await open(info.drafts[0].id);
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
		cues = v.draft.cues.map((c) => ({ ...c }));
		refChoice = v.draft.reference_id;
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
	async function upload(file: File | number | string | undefined, sync = false) {
		if (!file) return;
		busy = true;
		error = null;
		const form = new FormData();
		if (typeof file === 'number') form.set('stream', String(file));
		else if (typeof file === 'string') form.set('candidate', file);
		else form.set('file', file);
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
		const c = found?.candidates[i];
		if (!c) return;
		tried = i;
		await upload(`${c.source}:${c.id}`);
	}
	const next = $derived(found && view?.poor && tried >= 0 && tried + 1 < found.candidates.length ? found.candidates[tried + 1] : null);

	// --- AI (#20): translate the reference (cost shown first), check a draft matches the film ---
	let aiOn = $state(false);
	api<AIStatus>('GET', '/api/ai/status').then((s) => (aiOn = s.configured)).catch(() => {});
	let estimate = $state<SubtitleAIEstimate | null>(null);
	let aiBusy = $state<'' | 'estimate' | 'translate' | 'match'>('');
	let aiNote = $state<string | null>(null);
	const usd = (n: number) => (n < 0 ? 'unknown' : n < 0.01 ? `$${n.toPrecision(2)}` : `$${n.toFixed(2)}`);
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
		});
	// Lines translated so far while a translation runs (the server counts finished requests).
	let progress = $state<{ done: number; total: number } | null>(null);
	const progressPct = $derived(progress ? Math.round((progress.done * 100) / Math.max(progress.total, 1)) : 0);
	const translateAI = () =>
		runAI('translate', async () => {
			let v: SubtitleDraftView;
			const ref = refChoice;
			const poll = setInterval(async () => {
				const p = await api<{ running: boolean; done: number; total: number }>(
					'GET', `${base}/translate/progress?lang=${lang}&reference=${ref}`).catch(() => null);
				if (p?.running) progress = { done: p.done, total: p.total };
			}, 1500);
			try {
				v = await api<SubtitleDraftView>('POST', `${base}/translate`, { lang, reference: ref });
			} catch (e) {
				// The finished batches are kept: show what is left to translate.
				estimate = await api<SubtitleAIEstimate>('GET', `${base}/translate?lang=${lang}&reference=${ref}`).catch(() => estimate);
				throw e;
			} finally {
				clearInterval(poll);
				progress = null;
			}
			show(v);
			info = await api<SubtitleInfo>('GET', `${base}?lang=${lang}`);
			aiNote = v.ai?.cached
				? `Translated earlier by ${v.ai.model}: no new cost.`
				: `Translated by ${v.ai?.model} for ${usd(v.ai?.cost ?? -1)}. Check it line by line before saving.`;
			estimate = null;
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
	const isAIDraft = $derived(!!view?.draft.source.startsWith('AI translation'));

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
	async function discard(id: string) {
		await api('DELETE', `${base}/drafts/${id}`);
		if (view?.draft.id === id) view = null;
		info = await api<SubtitleInfo>('GET', `${base}?lang=${lang}`);
	}

	// --- Editing: local, with undo/redo; saved to the draft after a pause ---
	let undo = $state<Cue[][]>([]);
	let redo = $state<Cue[][]>([]);
	let dirty = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;
	let saving = $state<Promise<void> | null>(null);

	function commit(next: Cue[]) {
		undo = [...undo.slice(-199), cues];
		redo = [];
		set(next);
	}
	function set(next: Cue[]) {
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
		const sent = cues;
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

	const at = (i: number, c: Partial<Cue>) => commit(cues.map((x, j) => (j === i ? { ...x, ...c } : x)));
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
	function snap(i: number) {
		const m = view?.analysis.cues[i]?.match ?? -1;
		const r = view?.draft.reference[m];
		if (r) at(i, { start: r.start, end: r.end });
	}
	function selectCue(i: number) {
		selected = i;
		document.getElementById(`cue-${i}`)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
	}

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
	const cueIssues = $derived(cues.map((_, i) => (fresh ? report!.cues[i].issues.filter((x) => x !== 'unmatched').length : 0)));
	const quality = $derived(
		!report ? null : report.score >= (view?.threshold ?? 80) ? (report.score >= 90 ? 'Good' : 'Fair') : 'Poor sync'
	);
	const readable = $derived(info?.streams.filter((s) => s.readable && s.language !== lang) ?? []);
	const existing = $derived(info?.streams.filter((s) => s.readable && s.language === lang) ?? []);
	const refText = (i: number) => {
		const m = fresh ? report!.cues[i].match : -1;
		return m >= 0 ? view!.draft.reference[m].text : '';
	};
	let before = $state(false);
	// Reference line overlapping [start, end] most (Before mode has no server analysis).
	const refAt = (start: number, end: number) => {
		let best = 0, text = '';
		for (const r of view?.draft.reference ?? []) {
			const ov = Math.min(r.end, end) - Math.max(r.start, start);
			if (ov > best) [best, text] = [ov, r.text];
		}
		return text;
	};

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

<svelte:head><title>Subtitle studio{item ? ` · ${item.show ? `${item.show.title} ${episodeCode(item)}` : item.title}` : ''}</title></svelte:head>

<nav class="flex flex-wrap items-center gap-x-3 text-sm text-muted" aria-label="Breadcrumb">
	{#if page.url.searchParams.get('from') === 'subtitles'}
		<a href="/subtitles" class="btn-sticker bg-card text-ink px-2.5 py-0.5 text-ink">← Subtitle studio</a>
	{:else}
		<a href="/items/{key}" class="btn-sticker bg-card text-ink px-2.5 py-0.5 text-ink">← {item?.show ? episodeCode(item) : (item?.title ?? 'Item')}</a>
	{/if}
	<span>
		{#if item?.show && item.parent}
			<a href="/items/{item.show.rating_key}" class="hover:text-ink">{item.show.title}</a>
			<span class="mx-1">/</span>
			<a href="/items/{item.parent.rating_key}" class="hover:text-ink">{item.parent.title}</a>
			<span class="mx-1">/</span>
			<a href="/items/{key}" class="hover:text-ink">{episodeCode(item)}</a>
			<span class="mx-1">/</span>
		{:else if page.url.searchParams.get('from') === 'subtitles'}
			<a href="/items/{key}" class="hover:text-ink">{item?.title ?? ''}</a>
			<span class="mx-1">/</span>
		{/if}
		Subtitle studio
	</span>
</nav>

{#if error}<p class="mt-3 text-danger" role="alert">{error}</p>{/if}

{#if item && info}
	<!-- Header -->
	<header class="mt-4 flex flex-wrap items-start gap-4 card-sticker p-4">
		<img src="/api/items/{key}/image/poster?w=160&v={encodeURIComponent(item.scanned_at)}" alt="" class="hidden w-20 rounded border-2 border-line sm:block" />
		<div class="min-w-0 flex-1">
			<h1 class="text-xl font-bold">
				{#if item.show}{item.show.title} <span class="font-normal text-muted">{episodeCode(item)}</span> {item.title}
				{:else}{item.title} <span class="font-normal text-muted">{item.year || ''}</span>{/if}
			</h1>
			<p class="mt-1 text-sm">
				New subtitle in <b>{lang}</b>{info.has_lang ? ' (the item already has one)' : ''}, timed against:
			</p>
			<div class="mt-1 flex flex-wrap items-center gap-2 text-sm">
				<label class="sr-only" for="ref">Reference track</label>
				<select id="ref" bind:value={refChoice} class="rounded border-2 border-line bg-card px-2 py-1" disabled={!readable.length}>
					{#each readable as s (s.id)}
						<option value={s.id}>{s.language || '??'} · {s.title || s.codec}{s.forced ? ' · forced' : ''}{s.hearing_impaired ? ' · SDH' : ''}{s.kind === 'embedded' ? ' · embedded' : ''}{s.reading !== undefined ? ` · reading the file ${s.reading} %` : ''}</option>
					{:else}<option value={0}>No readable reference track</option>{/each}
				</select>
				{#if view && refChoice !== view.draft.reference_id}
					<button type="button" class="btn-sticker px-2 py-0.5" onclick={realign} disabled={busy}>Re-align against this track (replaces edits)</button>
				{/if}
			</div>
			{#if info.streams.some((s) => !s.readable)}
				<p class="mt-1 text-xs text-muted">
					Not usable as a reference:
					{info.streams.filter((s) => !s.readable).map((s) => `${s.language || '??'} ${s.codec} (${s.kind === 'image' ? 'image subtitle, no OCR' : 'embedded in a file other than MKV or MP4'})`).join(', ')}
				</p>
			{/if}
		</div>
		{#if view && report}
			<div class="text-right" aria-live="polite">
				<p class="rounded-lg px-3 py-1 text-lg font-bold badge-sticker {view.poor ? 'bg-cherry' : 'bg-grass'}">
					{view.poor ? '⚠' : '✓'} Sync quality {report.score} %, {quality}
				</p>
				<p class="mt-1 text-xs text-muted">
					{Math.round(report.coverage * 100)} % of reference speech covered · {Math.round(report.matched * 100)} % of lines matched
				</p>
				<p class="mt-1 text-sm">
					{#if view.draft.saved_at}✓ Saved to Plex {new Date(view.draft.saved_at).toLocaleString()}{dirty || undo.length ? ' · edited since' : ''}
					{:else}Not saved yet{/if}
				</p>
			</div>
		{/if}
	</header>

	{#if !readable.length}
		<p class="mt-4 card-sticker p-4 text-sm">
			This item has no text subtitle to time against: image subtitles (PGS, VobSub) need OCR, and only MKV and MP4 files can have their embedded tracks read.
			Add a sidecar subtitle (e.g. English) in Plex first{existing.some((s) => s.can_auto_sync) ? ', or use “Plex sync” on a subtitle already in Plex: it times it to the audio' : ''}.
		</p>
	{/if}

	<!-- Sources and drafts -->
	<section class="mt-4 grid gap-4 md:grid-cols-[1fr_1fr]">
		<label
			class="flex cursor-pointer flex-col items-center justify-center gap-1 rounded-xl border-3 border-dashed border-line p-5 text-center text-sm {dragOver ? 'bg-sun/30' : 'bg-card'}"
			ondragover={(e) => (e.preventDefault(), (dragOver = true))}
			ondragleave={() => (dragOver = false)}
			ondrop={(e) => (e.preventDefault(), (dragOver = false), upload(e.dataTransfer?.files[0]))}
		>
			<span class="font-semibold">{busy ? 'Aligning…' : 'Upload your own file'}</span>
			<span class="text-muted">Drop or pick a .srt, .ass, .ssa or .vtt (2 MB max). Any encoding; it is aligned to the reference automatically.</span>
			<input type="file" accept=".srt,.ass,.ssa,.vtt,text/plain" class="sr-only" disabled={busy || !readable.length}
				onchange={(e) => upload((e.currentTarget as HTMLInputElement).files?.[0])} />
		</label>
		<div class="card-sticker p-3 text-sm">
			{#if existing.length}
				<h2 class="font-semibold">Re-time a subtitle already in Plex</h2>
				<ul class="mt-1 mb-3 space-y-1">
					{#each existing as s (s.id)}
						<li class="flex flex-wrap items-center gap-2">
							<span>{s.title || s.codec}{s.forced ? ' · forced' : ''}{s.hearing_impaired ? ' · SDH' : ''}{s.selected ? ' · selected' : ''}</span>
							<button type="button" class="btn-sticker ml-auto px-2 py-0.5 text-xs" disabled={busy || !readable.length} onclick={() => upload(s.id)}>
								Align this track
							</button>
							{#if s.can_auto_sync}
								<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5 text-xs" disabled={busy} onclick={() => upload(s.id, true)}
									title="Plex re-times the track from its voice-activity analysis of the audio">Plex sync</button>
							{/if}
						</li>
					{/each}
				</ul>
			{/if}
			<h2 class="font-semibold">Drafts</h2>
			{#if !info.drafts.length}<p class="mt-1 text-muted">None yet: upload a file or search for one below.</p>{/if}
			<ul class="mt-1 space-y-1">
				{#each info.drafts as d (d.id)}
					<li class="flex flex-wrap items-center gap-2">
						<button type="button" class="text-link hover:underline {view?.draft.id === d.id ? 'font-bold' : ''}" onclick={() => open(d.id)}>{d.source}</button>
						<span class="text-xs text-muted">{new Date(d.updated_at).toLocaleString()}{d.saved_at ? ' · saved to Plex' : ''}</span>
						<button type="button" class="ml-auto text-xs text-danger hover:underline" onclick={() => discard(d.id)}>Discard</button>
					</li>
				{/each}
			</ul>
		</div>
		<div class="card-sticker p-3 text-sm md:col-span-2">
			<div class="flex flex-wrap items-center gap-2">
				<h2 class="font-semibold">Find a subtitle</h2>
				<button type="button" class="btn-sticker px-2 py-0.5 text-xs" onclick={search} disabled={searching || busy}>
					{searching ? 'Searching…' : found ? 'Search again' : 'Search for subtitles'}
				</button>
				{#if found?.quota}
					<span class="ml-auto text-xs text-muted">OpenSubtitles.com: {found.quota.remaining} of {found.quota.allowed} downloads left today</span>
				{/if}
			</div>
			{#if found}
				{#each Object.entries(found.errors) as [src, msg] (src)}<p class="mt-1 text-danger">{src === 'plex' ? 'Plex' : 'OpenSubtitles.com'}: {msg}</p>{/each}
				{#if !found.opensubtitles}<p class="mt-1 text-xs text-muted">Add an OpenSubtitles.com API key in Settings to search it too, by file hash.</p>{/if}
				{#if next}
					<p class="mt-2 flex flex-wrap items-center gap-2 rounded-lg bg-sun/30 p-2" role="status">
						Poor sync with this one.
						<button type="button" class="btn-sticker px-2 py-0.5 text-xs" disabled={busy} onclick={() => tryCandidate(tried + 1)}>Try the next one: {next.release || next.id}</button>
					</p>
				{/if}
				{#if found.candidates.length}
					<p class="mt-1 text-xs text-muted">Ranked by file hash match, then how close the release name is to <span class="font-mono">{found.release || 'the file'}</span>{found.fps ? `, frame rate (${found.fps} fps)` : ''}, then downloads. Trying one downloads it.</p>
					<table class="mt-2 w-full text-left text-xs">
						<thead class="text-muted"><tr><th class="py-1">Release</th><th>Source</th><th>Hash</th><th>fps</th><th>Downloads / score</th><th></th></tr></thead>
						<tbody>
							{#each found.candidates as c, i (c.source + c.id)}
								<tr class="border-t border-line/20 {tried === i ? 'bg-sun/15 font-semibold' : ''}">
									<td class="max-w-[20rem] truncate py-1 font-mono" title={c.release}>{c.release || '—'}{c.hearing_impaired ? ' · SDH' : ''}{c.machine_made ? ' · machine translated' : ''}</td>
									<td>{c.source === 'plex' ? `Plex${c.provider ? ` (${c.provider})` : ''}` : 'OpenSubtitles.com'}</td>
									<td>{c.hash_match ? '✓' : ''}</td>
									<td class={c.fps_match < 0 ? 'text-danger' : ''}>{c.fps ? c.fps : '—'}</td>
									<td>{c.source === 'plex' ? `score ${c.downloads}` : c.downloads}</td>
									<td class="text-right">
										<button type="button" class="btn-sticker px-2 py-0.5" disabled={busy || !readable.length} onclick={() => tryCandidate(i)}>
											{busy && tried === i ? 'Downloading…' : 'Try this one'}
										</button>
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
					<p class="mt-1 text-xs text-muted">A Plex result is downloaded by Plex onto the item and stays there as its own track: delete it in Plex once you have saved yours (automatic removal is planned, #113).</p>
				{:else}<p class="mt-1 text-muted">No subtitle found in {lang}.</p>{/if}
			{/if}
		</div>
		{#if aiOn}
			<div class="card-sticker p-3 text-sm md:col-span-2">
				<div class="flex flex-wrap items-center gap-2">
					<h2 class="font-semibold">✨ Translate with AI</h2>
					<span class="text-xs text-muted">The reference track ({readable.find((s) => s.id === refChoice)?.language ?? '—'}) translated into {lang}, line by line, keeping its timing.</span>
				</div>
				{#if !estimateFor}
					<button type="button" class="btn-sticker mt-2 px-2 py-0.5 text-xs" onclick={estimateAI} disabled={!!aiBusy || busy || !readable.length}>
						{aiBusy === 'estimate' ? 'Reading the reference…' : 'Estimate the cost'}
					</button>
				{:else}
					{#if estimate?.merged_from}
						<p class="mt-2 rounded-lg bg-sun/30 p-2 text-xs" role="status">
							⚠ The reference is live roll-up captions (a new cue for every word): its {estimate.merged_from.toLocaleString()} cues
							are merged into {(estimateFor.cues + estimate.lyrics).toLocaleString()} whole lines before translating, so each line is sent once.
						</p>
					{/if}
					{#if estimate?.lyrics}
						<p class="mt-2 text-xs">
							♪ {estimate.lyrics.toLocaleString()} lines of song lyrics are kept as they are: only the
							{estimateFor.cues.toLocaleString()} lines of speech are translated.
						</p>
					{/if}
					<p class="mt-2">
						{#if !estimateFor.cues}
							Only lyrics: <b>nothing to translate, no cost</b>.
						{:else if estimateFor.cached}
							{estimateFor.cues.toLocaleString()} lines: <b>already translated, no cost</b>.
						{:else}
							{#if estimateFor.done}{estimateFor.done.toLocaleString()} of {estimateFor.cues.toLocaleString()} lines are already translated from an earlier try; the rest:{:else}{estimateFor.cues.toLocaleString()} lines:{/if}
							{estimateFor.batches} request{estimateFor.batches > 1 ? 's' : ''} to <span class="font-mono">{estimateFor.model}</span>
							(about {estimateFor.input_tokens.toLocaleString()} tokens in, {estimateFor.output_tokens.toLocaleString()} out),
							<b>about {usd(estimateFor.cost)}</b>{estimateFor.cost < 0 ? ' (the model list has no price for it)' : ''}.
						{/if}
					</p>
					<button type="button" class="btn-sticker mt-2 px-2 py-0.5 text-xs font-semibold" onclick={translateAI} disabled={!!aiBusy || busy}>
						{#if aiBusy === 'translate'}Translating… {estimateFor.batches} request{estimateFor.batches > 1 ? 's' : ''}, 4 at a time{estimateFor.batches > 8 ? ': a few minutes' : ''}
						{:else if estimateFor.cached || !estimateFor.cues}Open the translation
						{:else}{estimateFor.done ? 'Translate the rest' : 'Translate'} (about {usd(estimateFor.cost)}){/if}
					</button>
					{#if aiBusy === 'translate'}
						<div class="mt-2 h-3 overflow-hidden rounded-full border-2 border-line bg-card" role="progressbar" aria-label="Translation progress"
							aria-valuemin={0} aria-valuemax={100} aria-valuenow={progressPct}>
							<div class="h-full bg-sun transition-[width] duration-500" style="width: {progressPct}%"></div>
						</div>
						<p class="mt-1 text-xs text-muted" aria-live="polite">
							{progress ? `${progress.done.toLocaleString()} of ${progress.total.toLocaleString()} lines (${progressPct} %)` : 'Starting…'}
							· finished requests are kept even if this stops or you leave the page.
						</p>
					{/if}
				{/if}
				<p class="mt-1 text-xs text-muted">The model sees the title, synopsis and character names, and only the lines' text: their timing never changes. The draft is labelled AI, and so is the file saved to Plex.</p>
			</div>
		{/if}
	</section>

	{#if view}
		<!-- Fit and toolbar -->
		<section class="mt-4 flex flex-wrap items-center gap-2 text-sm">
			<span class="badge-sticker bg-paper px-2 py-0.5 text-ink">Auto-alignment: {view.fit_label || 'none, kept as Plex timed it'}</span>
			<div class="flex overflow-hidden rounded-lg border-2 border-line" role="group" aria-label="Timing shown">
				<button type="button" class="px-2 py-0.5 {before ? 'bg-card' : 'bg-sun text-on-fill'}" aria-pressed={!before} onclick={() => (before = false)}>After</button>
				<button type="button" class="px-2 py-0.5 {before ? 'bg-sun text-on-fill' : 'bg-card'}" aria-pressed={before} onclick={() => (before = true)}>Before</button>
			</div>
			<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5" onclick={doUndo} disabled={!undo.length}>↶ Undo</button>
			<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5" onclick={doRedo} disabled={!redo.length}>↷ Redo</button>
			<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5" onclick={realign} disabled={busy}>Reset to auto-alignment</button>
			<span class="text-xs text-muted">{dirty || saving ? 'Saving draft…' : 'Draft saved'}</span>
			<span class="ml-auto flex gap-2">
				{#if aiOn && !isAIDraft}
					<button type="button" class="btn-sticker bg-card text-ink px-3 py-1" onclick={matchAI} disabled={busy || !!aiBusy}
						title="Sends 40 sampled line pairs (this subtitle and the reference) to the AI model, which says which ones don't mean the same thing. Costs a fraction of a cent.">
						✨ {aiBusy === 'match' ? 'Checking…' : view.draft.ai_checked_at ? 'Check the film again' : 'Check it matches the film'}
					</button>
				{/if}
				<a class="btn-sticker bg-card text-ink px-3 py-1" href="{base}/drafts/{view.draft.id}/file" download onclick={download}>Download .srt</a>
				<button type="button" class="btn-sticker px-3 py-1 font-semibold" onclick={openSave} disabled={busy}>Save to Plex…</button>
			</span>
		</section>
		<details class="mt-2 text-xs text-muted">
			<summary class="cursor-pointer">How does auto-alignment work?</summary>
			<p class="mt-1 max-w-3xl">
				It compares only <em>when</em> lines are on screen, not the words, with the reference track. It first tries the usual
				frame-rate differences (25, 24, 23.976 fps): a subtitle made for another frame rate drifts further off as the film goes on,
				so all its times are stretched (“×1.043 (25 → 23.976 fps)”). Then it finds the shift that makes the most speech overlap
				(“+2.4 s”). When the releases differ (an extra or missing scene), it can cut the subtitle into parts with their own
				shift (“cut at 41:12”). It can't fix one line placed wrong inside a part, and needs a reference with most of the dialogue.
				“Before” shows the subtitle as downloaded; the score compares the aligned lines with the reference.
			</p>
		</details>
		{#if aiNote}<p class="mt-2 text-sm" role="status">{aiNote}</p>{/if}
		{#if plexSync}
			<p class="mt-2 text-sm" role="status">
				{#if !plexSync.changed}Plex left the timing unchanged: its voice-activity sync found nothing to correct.
				{:else}Plex sync (voice activity): <b>{plexSync.plex} %</b>{plexSync.ours !== undefined ? ` · our alignment: ${plexSync.ours} %` : ' (no reference track to score it against)'}.{/if}
				{#if plexSync.ours !== undefined}“Reset to auto-alignment” switches to ours.{/if}
			</p>
		{/if}
		{#if saved}<p class="mt-2 text-sm text-ok" role="status">Uploaded to Plex. The item was re-read and its checks updated.</p>{/if}
		{#if view.draft.raw_stream_id}
			<p class="mt-2 text-xs text-muted">Plex's raw download of this subtitle (track #{view.draft.raw_stream_id}) stays in Plex next to what you save. Remove it in Plex Web (needs "Allow media deletion"); Metadatarr will do it later (#113).</p>
		{/if}

		<div class="mt-3">
			<SubtitleTimeline reference={view.draft.reference} {cues} raw={view.draft.raw} {before} fit={view.draft.fit}
				refMatched={view.analysis.ref_matched} {cueMatched} {cueIssues} {selected} onselect={selectCue}
				onretime={(i, start, end) => at(i, { start, end })} />
		</div>

		{#if !before && selected !== null && cues[selected]}
			<div class="sticky top-0 z-10 mt-3 flex flex-wrap items-center gap-2 card-sticker p-2 text-sm">
				<span class="font-semibold">Line {selected + 1}</span>
				<label class="flex items-center gap-1">Shift this and every later line by
					<input class="w-20 rounded border-2 border-line bg-card px-1" inputmode="decimal" placeholder="+1.5" bind:value={shiftBy}
						onkeydown={(e) => e.key === 'Enter' && shiftAfter()} /> s</label>
				<button type="button" class="btn-sticker px-2 py-0.5" onclick={shiftAfter} disabled={!shiftBy}>Shift</button>
				<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5" onclick={() => snap(selected!)} disabled={!fresh || report!.cues[selected].match < 0}>Snap to reference</button>
			</div>
		{/if}

		{#if before}
			<!-- The subtitle as downloaded, read-only -->
			<section class="mt-3" aria-label="Lines, original timing">
				<p class="mb-1 text-xs text-muted">Original timing, before auto-alignment (read-only): switch to After to edit.</p>
				<div class="hidden grid-cols-[3rem_9rem_1fr_1fr] gap-2 px-2 text-xs font-semibold text-muted md:grid">
					<span>#</span><span>Time</span><span>Reference at that time</span><span>Proposed</span>
				</div>
				<ol class="space-y-1">
					{#each view.draft.raw as c, i (i)}
						<li id="cue-{i}" style="content-visibility:auto;contain-intrinsic-size:auto 4rem"
							class="grid grid-cols-1 gap-2 rounded-lg border-2 p-2 text-sm md:grid-cols-[3rem_9rem_1fr_1fr] {selected === i ? 'border-ink bg-sun/15' : 'border-line/20 bg-card'}">
							<span class="font-mono text-muted">{i + 1}</span>
							<span class="font-mono text-xs">{stamp(c.start)}<br />{stamp(c.end)}</span>
							<p class="whitespace-pre-line text-muted"><span class="text-xs md:hidden">Reference: </span>{refAt(c.start, c.end).replace(/<[^>]+>/g, '') || '—'}</p>
							<p class="whitespace-pre-line">{c.text.replace(/<[^>]+>/g, '')}</p>
						</li>
					{/each}
				</ol>
			</section>
		{:else}
		<!-- Side-by-side line list -->
		<section class="mt-3" aria-label="Lines">
			<div class="hidden grid-cols-[3rem_9rem_1fr_1fr_8rem] gap-2 px-2 text-xs font-semibold text-muted md:grid">
				<span>#</span><span>Time</span><span>Reference</span><span>Proposed</span><span></span>
			</div>
			<ol class="space-y-1">
				{#each cues as c, i (i)}
					{@const issues = fresh ? report!.cues[i].issues : []}
					<li id="cue-{i}" style="content-visibility:auto;contain-intrinsic-size:auto 5rem"
						class="grid grid-cols-1 gap-2 rounded-lg border-2 p-2 text-sm md:grid-cols-[3rem_9rem_1fr_1fr_8rem] {selected === i ? 'border-ink bg-sun/15' : 'border-line/20 bg-card'}">
						<button type="button" class="text-left font-mono text-muted" onclick={() => (selected = i)} aria-label="Select line {i + 1}">{i + 1}</button>
						<div class="flex gap-1 md:flex-col">
							<input aria-label="Line {i + 1} start" class="w-full rounded border border-line/40 bg-paper px-1 font-mono text-xs" value={stamp(c.start)}
								onchange={(e) => setTime(i, 'start', e.currentTarget.value, e.currentTarget)} onfocus={() => (selected = i)} />
							<input aria-label="Line {i + 1} end" class="w-full rounded border border-line/40 bg-paper px-1 font-mono text-xs" value={stamp(c.end)}
								onchange={(e) => setTime(i, 'end', e.currentTarget.value, e.currentTarget)} onfocus={() => (selected = i)} />
						</div>
						<p class="whitespace-pre-line text-muted"><span class="text-xs md:hidden">Reference: </span>{refText(i).replace(/<[^>]+>/g, '') || '—'}</p>
						<div>
							<textarea aria-label="Line {i + 1} text" rows={Math.max(2, c.text.split('\n').length)} class="w-full rounded border border-line/40 bg-paper px-1"
								value={c.text} onchange={(e) => at(i, { text: e.currentTarget.value })} onfocus={() => (selected = i)}></textarea>
							{#if issues.length}
								<ul class="mt-1 flex flex-wrap gap-1">
									{#each issues as is (is)}
										<li class="badge-sticker rounded-full px-1.5 text-xs {is === 'unmatched' || is === 'meaning' ? 'bg-sun' : 'bg-cherry'}">⚠ {issueText[is] ?? is}</li>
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
				{/each}
			</ol>
		</section>
		{/if}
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
			<dt class="text-muted">File name</dt><dd class="break-all font-mono text-xs">{fileName}</dd>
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
					<input type="checkbox" bind:checked={opts.override} /> Sync is below {view.threshold} %: save anyway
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
