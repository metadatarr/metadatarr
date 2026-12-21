<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { api, isAISource, usd, type AIStatus, type Cue, type ItemDetail, type SubtitleDraft, type SubtitleDraftView, type SubtitleInfo, type SubtitleStream } from '#lib/api.ts';
	import { langName } from '#lib/flags.ts';
	import { draftFrom, trackKind } from '#lib/subtitles.ts';
	import SyncView from '#lib/components/SyncView.svelte';
	import ClipDialog, { type Moment } from '#lib/components/ClipDialog.svelte';
	import PgsCaption from '#lib/components/PgsCaption.svelte';

	// The subtitle editor: one draft against another subtitle already in Plex, checked
	// and edited line by line, then uploaded to Plex on an explicit click (#105).
	let { itemKey, lang, draft }: { itemKey: string; lang: string; draft: string } = $props();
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
			if (view?.draft.id !== draft) await open(draft);
		} catch (e) {
			error = (e as Error).message;
		}
	}
	$effect(() => {
		if (key && lang && draft) load();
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
	// --- AI (#20): translate the reference (cost shown first), check a draft matches the film ---
	let aiOn = $state(false);
	api<AIStatus>('GET', '/api/ai/status').then((s) => (aiOn = s.configured)).catch(() => {});
	let aiBusy = $state(false);
	let aiNote = $state<string | null>(null);
	const matchAI = async () => {
		aiBusy = true;
		error = null;
		try {
			await flush();
			const v = await api<SubtitleDraftView>('POST', `${base}/drafts/${view!.draft.id}/match`);
			show(v);
			const m = v.match!;
			aiNote = m.mismatches
				? `${m.mismatches} of ${m.checked} sampled lines don't say what the reference says (flagged below): wrong film or release? (${usd(m.cost)})`
				: `All ${m.checked} sampled lines say what the reference says (${usd(m.cost)}).`;
		} catch (e) {
			error = (e as Error).message;
		} finally {
			aiBusy = false;
		}
	};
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
	const realIssues = (l: string[]) => (handMade ? l.filter((x) => x !== 'empty') : l);
	const cueIssues = $derived(cues.map((_, i) => (fresh ? realIssues(report!.cues[i].issues).filter((x) => x !== 'unmatched').length : 0)));
	const quality = $derived(
		!report ? null : report.score >= (view?.threshold ?? 80) ? (report.score >= 90 ? 'Good' : 'Fair') : 'Poor sync'
	);
	const readable = $derived(info?.streams.filter((s) => s.readable && s.language !== lang) ?? []);
	const hasRef = $derived(readable.length > 0);
	const refText = (i: number) => {
		const m = fresh ? report!.cues[i].match : -1;
		return m >= 0 ? view!.draft.reference[m].text : '';
	};
	const refCue = (i: number) => {
		const m = fresh ? report!.cues[i].match : -1;
		return m >= 0 ? view!.draft.reference[m] : null;
	};

	// --- Tracks
	const streams = $derived(info?.streams ?? []);
	// A PGS reference (#170): its caption pictures in the Reference column and the clip player.
	const refPgs = $derived(streams.find((s) => s.id === view?.draft.reference_id && s.codec.toLowerCase() === 'pgs' && s.readable)?.id);
	const externals = $derived(streams.filter((s) => s.kind === 'external' && s.language === lang));
	// The track in Plex this draft edits.
	const chosen = $derived.by(() => {
		if (!view) return 0;
		if (view.draft.plex_stream_id && streams.some((s) => s.id === view!.draft.plex_stream_id)) return view.draft.plex_stream_id;
		return Number(view.draft.source.match(/^Plex (?:sync of )?track #(\d+)$/)?.[1] ?? 0);
	});
	let scores = $state<Record<string, number>>({});
	$effect(() => {
		const ref = refChoice;
		if (!hasRef || !externals.length) return void (scores = {});
		api<{ scores: Record<string, number> }>('GET', `${base}/scores?lang=${lang}&reference=${ref}`)
			.then((r) => (scores = r.scores))
			.catch(() => (scores = {}));
	});
	const draftOf = (s: SubtitleStream) => info?.drafts.find((d) => d.saved_at && d.plex_stream_id === s.id);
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
	const versions = $derived(info?.versions ?? []);
	const version = $derived.by(() => {
		if (versions.length < 2) return -1;
		const ref = streams.find((s) => s.id === (info?.reference_id ?? 0));
		return Math.max(0, versions.findIndex((v) => ref && v.part_ids.includes(ref.part_id)));
	});
	const openTrack = $derived(externals.find((s) => s.id === chosen) ?? null);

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
	<header class="flex flex-wrap items-start gap-4 panel p-4">
		<div class="min-w-[min(100%,20rem)] flex-1">
			{#if hasRef}
				<div class="flex flex-wrap items-center gap-2">
					<label for="ref">Timed against</label>
					<select id="ref" bind:value={refChoice} class="field">
						{#each readable as s (s.id)}
							<option value={s.id}>{langName(s.language) || 'Unknown language'}, {trackKind(s)}{s.title ? `, ${s.title}` : ''}</option>
						{/each}
					</select>
					{#if view && refChoice !== view.draft.reference_id}
						<button type="button" class="btn" onclick={realign} disabled={busy}>Line it up again (replaces your edits)</button>
					{/if}
				</div>
			{:else}<p>Plex has no other subtitle to compare the timing with.</p>{/if}
			{#if view}<p class="mt-2 text-sm [overflow-wrap:anywhere] text-muted">{draftFrom(view.draft)}</p>{/if}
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
					<button type="button" class="btn-sticker bg-card text-ink px-3 py-1" onclick={matchAI} disabled={busy || aiBusy}
						title="Sends 40 sampled line pairs (this subtitle and the reference) to the AI model, which says which ones don't mean the same thing: a wrong {item?.show ? 'episode' : 'film'} or release shows up as many. Costs a fraction of a cent.">
						✦ {aiBusy ? 'Checking…' : `Is it the right ${item?.show ? 'episode' : 'film'}?`}
						{#if view.draft.ai_checked_at && !aiBusy}<span class="text-xs font-normal text-muted">Last check: {view.draft.ai_mismatches.length ? `${view.draft.ai_mismatches.length} sampled line${view.draft.ai_mismatches.length === 1 ? '' : 's'} don't match` : 'every sampled line matches'}</span>{/if}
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
			<p class="mt-2 text-xs text-muted">Plex's raw download of this subtitle (track #{view.draft.raw_stream_id}) stays in Plex next to what you save: delete it in the Subtitles tab.</p>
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
					<input class="w-20 rounded border border-line bg-card px-1" inputmode="decimal" placeholder="+1.5" bind:value={shiftBy}
						onkeydown={(e) => e.key === 'Enter' && shiftAfter()} /> s</label>
				<button type="button" class="btn-sticker px-2 py-0.5" onclick={shiftAfter} disabled={!shiftBy}>Shift</button>
				<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5" onclick={() => snap(selected!)} disabled={!fresh || report!.cues[selected].match < 0}>Snap to reference</button>
			</div>
		{/if}

		<!-- Side-by-side line list: the lines in the timeline's window -->
		<section class="mt-3" aria-label="Lines">
			<div class="mb-2 flex flex-wrap items-center gap-2 text-sm">
				<div class="flex overflow-hidden rounded-lg border border-line" role="group" aria-label="Lines shown">
					<button type="button" class="px-2 py-0.5 {filter === 'all' ? 'bg-select text-ink' : 'bg-card'}" aria-pressed={filter === 'all'} onclick={() => (filter = 'all')}>All {inWin.length.toLocaleString()}</button>
					<button type="button" class="border-l border-line px-2 py-0.5 {filter === 'warn' ? 'bg-select text-ink' : 'bg-card'}" aria-pressed={filter === 'warn'} onclick={() => (filter = 'warn')}>⚠ Warnings {warned.length.toLocaleString()}</button>
					<button type="button" class="border-l border-line px-2 py-0.5 {filter === 'error' ? 'bg-select text-ink' : 'bg-card'}" aria-pressed={filter === 'error'} onclick={() => (filter = 'error')}>✕ Errors {errored.length.toLocaleString()}</button>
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
						class="grid grid-cols-1 gap-2 rounded-lg border p-2 text-sm md:grid-cols-[3rem_9rem_1fr_1fr_8rem] {selected === i ? 'border-accent bg-select' : 'border-line bg-card'}">
						<button type="button" class="text-left font-mono text-muted" onclick={() => (selected = i)} aria-label="Select line {i + 1}">{i + 1}</button>
						<div>
							<div class="flex gap-1 md:flex-col">
								<input aria-label="Line {i + 1} start" class="w-full rounded border border-line bg-paper px-1 font-mono text-xs" value={stamp(c.start)}
									onchange={(e) => setTime(i, 'start', e.currentTarget.value, e.currentTarget)} onfocus={() => (selected = i)} />
								<input aria-label="Line {i + 1} end" class="w-full rounded border border-line bg-paper px-1 font-mono text-xs" value={stamp(c.end)}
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
							<textarea aria-label="Line {i + 1} text" rows={Math.max(2, c.text.split('\n').length)} class="w-full rounded border border-line bg-paper px-1"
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
