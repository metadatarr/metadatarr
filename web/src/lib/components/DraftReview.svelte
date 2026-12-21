<script lang="ts">
	import { tick } from 'svelte';
	import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';
	import SyncView from '#lib/components/SyncView.svelte';
	import ClipDialog, { type Moment } from '#lib/components/ClipDialog.svelte';
	import { langName } from '#lib/flags.ts';
	import { api, isAISource, usd, type Cue, type SubtitleBatchItem, type SubtitleDraftView, type SubtitleFix, type SubtitleFixEstimate, type SubtitleInfo, subtitlesHref } from '#lib/api.ts';

	// One draft under review (#98, storyboard 01c and 01d), shared by the review
	// queue and an AI job's page while it waits in review (#138, storyboard 05b).
	// A download shows its sync, its AI check and the lines side by side; an AI
	// translation its flags, the review's fixes and the bible. Nothing is
	// written to Plex before Validate.
	loadChecksMin();

	let {
		ratingKey,
		lang: code,
		draftId,
		seasonIndex = 0,
		batchItem,
		jobLink = true,
		heading,
		onvalidated,
		onrejected,
		onskip
	}: {
		ratingKey: string;
		lang: string;
		draftId: string;
		seasonIndex?: number;
		batchItem?: SubtitleBatchItem;
		jobLink?: boolean; // the "Job log" link (not on the job's own page)
		heading?: import('svelte').Snippet<[{ isAI: boolean; actions: import('svelte').Snippet | null }]>;
		onvalidated: () => void;
		onrejected: () => void;
		onskip?: () => void;
	} = $props();

	type AIReview = {
		job_id: number;
		cost: number;
		models: Record<string, string>;
		bible: string;
		bible_key: string;
		flags: { cue: number; issues: string[] }[];
		corrections: { cue: number; step: string; before: string; after: string; why: string }[];
		lyrics: number;
		// A subtitle made from the audio (#239): what was heard, what ✦ Correct made of it.
		audio?: {
			heard: { cue: number; heard: string; corrected: string; why: string }[];
			dropped: { start: number; end: number; text: string }[];
			listen_model: string;
			timing: number;
			lang: string;
			flags: { cue: number; issues: string[] }[];
		};
	};

	let view = $state<SubtitleDraftView | null>(null);
	let ai = $state<AIReview | null>(null);
	let error = $state<string | null>(null);
	let busy = $state('');

	const isAI = $derived(!!view && isAISource(view.draft.source));
	const lang = $derived(langName(code));
	const base = $derived(`/api/items/${ratingKey}/subtitles`);

	$effect(() => {
		open(ratingKey, draftId);
	});
	async function open(key: string, id: string) {
		view = null;
		ai = null;
		fixOffer = null;
		error = null;
		tab = 'doubt';
		selected = null;
		try {
			const v = await api<SubtitleDraftView>('GET', `/api/items/${key}/subtitles/drafts/${id}`);
			if (key !== ratingKey || id !== draftId) return;
			view = v;
			await tick();
			if (!doubtful) tab = 'all';
			if (isAISource(v.draft.source)) {
				ai = await api<AIReview>('GET', `/api/items/${key}/subtitles/drafts/${id}/ai`).catch(() => null);
			} else {
				loadFixOffer();
			}
		} catch (e) {
			error = (e as Error).message;
		}
	}

	const poor = $derived(!!view && !isAI && view.poor);
	async function validate(override = false) {
		busy = 'Writing to Plex…';
		error = null;
		try {
			await flush();
			await api('POST', `${base}/drafts/${view!.draft.id}/save`, { select: true, override });
			onvalidated();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	let confirmReject = $state(false);
	async function reject() {
		busy = 'Rejecting…';
		try {
			await api('DELETE', `${base}/drafts/${view!.draft.id}`);
			confirmReject = false;
			onrejected();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	async function checkAI() {
		busy = 'Asking the AI…';
		error = null;
		try {
			view = await api<SubtitleDraftView>('POST', `${base}/drafts/${view!.draft.id}/match`);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}

	// Lines: the reference and the draft side by side, paired by the alignment.
	type Line = { t: number; ref: string; sub: string; cue: number; issues: string[]; note: string; kind: '' | 'doubt' | 'flagged' | 'fixed' | 'ok'; fix?: SubtitleFix; pairing?: string };
	const issueText: Record<string, string> = {
		overlap: 'overlaps the previous line', short: 'too short on screen', long: 'too long on screen', lines: 'more than 2 lines',
		chars: 'a line over 42 characters', speed: 'too fast to read', unmatched: 'no reference line at this time',
		meaning: "AI: doesn't say what the reference says", empty: 'empty'
	};
	// A download's lines come in rows (#155): split and merged lines share one.
	let refLang = $state('');
	const refName = $derived(langName(refLang) || 'reference');
	const secs = (ms: number) => `${clock(ms)}.${Math.floor((ms % 1000) / 100)}`;
	function fixNote(f: SubtitleFix): string {
		switch (f.kind) {
			case 'retime': {
				const a = f.after[0], z = f.after.at(-1)!, b = f.before[0], y = f.before.at(-1)!;
				return `Re-timed to the ${f.refs.length === 1 ? 'reference line' : `${f.refs.length} reference lines`}: ${secs(a.start)} → ${secs(z.end)} (was ${secs(b.start)} → ${secs(y.end)})${f.why ? ` · ${f.why}` : ''}`;
			}
			case 'add': return `Written by AI: the file had no line here${f.why ? ` · ${f.why}` : ''}`;
			case 'rewrite': return `Reworded, was: ${f.before[0]?.text.replace(/\n/g, ' / ')}${f.why ? ` · ${f.why}` : ''}`;
			case 'ok': return `OK: ${f.why || 'fine as it is'}`;
			default: return `AI: ${f.why || "can't fix it this way"}`;
		}
	}
	const rowLines = $derived.by(() => {
		if (!view?.rows) return null;
		const { reference, cues } = view.draft;
		const fixes = new Map((view.draft.ai_fixes ?? []).map((f) => [f.id, f]));
		return view.rows.map((r): Line => {
			const fix = r.fix ? fixes.get(r.fix) : undefined;
			const pairing = r.refs.length > 1 && r.cues.length === 1 ? `${r.refs.length} ${refName} lines in 1 ${lang} line`
				: r.refs.length === 1 && r.cues.length > 1 ? `1 ${refName} line in ${r.cues.length} ${lang} lines`
				: r.refs.length > 1 && r.cues.length > 1 ? `${r.refs.length} ${refName} lines in ${r.cues.length} ${lang} lines` : '';
			const issues = r.issues.map((x) => (x === 'missing' ? 'no line here' : issueText[x] ?? x));
			const fixed = fix && (fix.kind === 'retime' || fix.kind === 'add' || fix.kind === 'rewrite');
			return {
				t: r.start, ref: r.refs.map((j) => reference[j].text).join('\n'), sub: r.cues.map((i) => cues[i].text).join('\n'),
				cue: r.cues[0] ?? -1, issues: r.issues, fix, pairing,
				note: [fix ? fixNote(fix) : '', fix?.kind === 'ok' ? '' : issues.join(', ')].filter(Boolean).join(' · '),
				kind: fixed ? 'fixed' : fix?.kind === 'ok' ? 'ok' : r.doubt ? 'doubt' : ''
			};
		});
	});
	const lines = $derived.by(() => {
		if (!view) return [] as Line[];
		if (!isAI && rowLines) return rowLines;
		const { reference, cues } = view.draft;
		const rep = view.analysis;
		const fresh = rep.cues.length === cues.length;
		const flags = new Map(ai?.flags.map((f) => [f.cue, f.issues]) ?? []);
		const fixes = new Map(ai?.corrections.map((c) => [c.cue, c]) ?? []);
		const out: Line[] = [];
		const used = new Set<number>();
		cues.forEach((c, i) => {
			const m = fresh ? rep.cues[i].match : isAI ? i : -1;
			const r = reference[m];
			if (r && !used.has(m)) used.add(m);
			const issues = isAI ? (flags.get(i) ?? []) : fresh ? rep.cues[i].issues.filter((x) => x !== 'empty') : [];
			const fix = fixes.get(i);
			const doubt = !isAI && (issues.length > 0 || view!.draft.ai_mismatches.includes(c.text));
			out.push({
				t: c.start, ref: r?.text ?? '', sub: c.text, cue: i, issues,
				note: isAI ? [issues.join(', '), fix && `was: ${fix.before}${fix.why ? ` · ${fix.why}` : ''}`].filter(Boolean).join(' · ')
					: issues.map((x) => issueText[x] ?? x).join(', '),
				kind: isAI ? (issues.length ? 'flagged' : fix ? 'fixed' : '') : doubt ? 'doubt' : ''
			});
		});
		// Reference lines nothing lines up with.
		reference.forEach((r, i) => {
			if (!used.has(i) && !isAI && /\p{L}/u.test(r.text))
				out.push({ t: r.start, ref: r.text, sub: '', cue: -1, issues: ['missing'], note: 'no line here', kind: 'doubt' });
		});
		return out.toSorted((a, b) => a.t - b.t);
	});
	let tab = $state<'doubt' | 'fixed' | 'ok' | 'all'>('doubt');
	const shownLines = $derived(
		tab === 'all' ? lines : tab === 'fixed' ? lines.filter((l) => l.kind === 'fixed') : tab === 'ok' ? lines.filter((l) => l.kind === 'ok')
			: isAI ? lines.filter((l) => l.kind !== '') : lines.filter((l) => l.kind === 'doubt')
	);
	const doubtful = $derived(isAI ? lines.filter((l) => l.kind !== '').length : lines.filter((l) => l.kind === 'doubt').length);
	const aiFixed = $derived(lines.filter((l) => l.kind === 'fixed').length);
	const aiOK = $derived(lines.filter((l) => l.kind === 'ok').length);
	const fixRan = $derived(!isAI && !!view?.draft.ai_fix_model);

	// ✦ Check and fix the doubtful lines with AI (#155, storyboard 08a–08b).
	let fixOffer = $state<SubtitleFixEstimate | null>(null);
	async function loadFixOffer() {
		const key = ratingKey, id = draftId;
		const [o, info] = await Promise.all([
			api<SubtitleFixEstimate>('GET', `${base}/drafts/${id}/fix`).catch(() => null),
			api<SubtitleInfo>('GET', `${base}?lang=${code}`).catch(() => null)
		]);
		if (key !== ratingKey || id !== draftId) return;
		fixOffer = o;
		refLang = info?.streams.find((x) => x.id === view?.draft.reference_id)?.language ?? '';
	}
	async function runFix() {
		busy = 'The AI checks the doubtful lines…';
		error = null;
		try {
			await flush();
			const v = await api<SubtitleDraftView>('POST', `${base}/drafts/${view!.draft.id}/fix`);
			view = v;
			if (v.fix?.failed) error = `${v.fix.failed} of the AI's answers could not be read: those lines are left as they are.`;
			tab = aiFixed ? 'fixed' : 'doubt';
			loadFixOffer();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	async function undoFix(id: number) {
		busy = 'Undoing…';
		error = null;
		try {
			await flush();
			view = await api<SubtitleDraftView>('POST', `${base}/drafts/${view!.draft.id}/fix/undo`, { id });
			loadFixOffer();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	let find = $state('');
	const found = $derived(find ? shownLines.filter((l) => (l.ref + ' ' + l.sub).toLowerCase().includes(find.toLowerCase())) : shownLines);
	let selected = $state<number | null>(null);
	// ▶ Watch this moment (#147, storyboard 06a–06d): the editor's clip dialog, at
	// that time (ms), on the version (media index) that holds the reference track.
	let watchAt = $state<number | null>(null);
	let clip = $state<{ version: number; refLabel: string; pgs?: number }>({ version: 0, refLabel: 'Reference' });
	async function openClip(): Promise<void> {
		if (!view) return;
		const refID = view.draft.reference_id;
		const info = await api<SubtitleInfo>('GET', `${base}?lang=${code}`).catch(() => null);
		const ref = info?.streams.find((s) => s.id === refID);
		const versions = info?.versions ?? [];
		clip = {
			version: ref && versions.length > 1 ? Math.max(0, versions.findIndex((v) => v.part_ids.includes(ref.part_id))) : 0,
			refLabel: langName(ref?.language ?? '') || 'Reference',
			pgs: ref && ref.codec.toLowerCase() === 'pgs' && ref.readable ? ref.id : undefined // its caption pictures on top (#170)
		};
	}
	async function watch(t: number) {
		await openClip();
		watchAt = t;
	}
	// ▶ Check on video… (#168, storyboard 11a–11c) on the review and job pages: the start, up to 3
	// doubtful lines spread over the film, the middle and the end, in film order.
	let checkVideo = $state(false);
	const moments = $derived.by((): Moment[] => {
		const cues = view?.draft.cues ?? [];
		if (!cues.length) return [];
		const note = (i: number) => {
			const l = lines.find((x) => x.cue === i);
			return l?.note ? `Line ${i + 1}: ${l.note}` : `Line ${i + 1}`;
		};
		const bad = lines.filter((l) => l.cue >= 0 && l.kind !== '' && l.kind !== 'ok' && l.kind !== 'fixed').map((l) => l.cue);
		const doubtful: number[] = [];
		const step = bad.length / 3;
		for (let k = 0; k < Math.min(3, bad.length); k++) doubtful.push(bad[Math.floor(k * step + step / 2)]);
		const mid = Math.floor(cues.length / 2);
		const all: Moment[] = [
			{ at: cues[0].start, label: 'Start', note: note(0) },
			...doubtful.map((i) => ({ at: cues[i].start, label: `Doubtful · line ${i + 1}`, note: note(i) })),
			{ at: cues[mid].start, label: 'Middle', note: note(mid) },
			{ at: cues.at(-1)!.start, label: 'End', note: note(cues.length - 1) }
		].sort((a, b) => a.at - b.at);
		const kept: Moment[] = [];
		for (const m of all) if (!kept.some((x) => Math.abs(x.at - m.at) < 30_000)) kept.push(m);
		return kept;
	});
	async function startCheck() {
		await openClip();
		checkVideo = true;
	}
	async function select(i: number) {
		selected = i;
		if (tab !== 'all' && !shownLines.some((l) => l.cue === i)) tab = 'all';
		await tick();
		document.getElementById(`line-${i}`)?.scrollIntoView({ block: 'center', behavior: 'smooth' });
	}

	// Edits (AI translations): saved to the draft, undone by editing again.
	let edited: Cue[] | null = null;
	let timer: ReturnType<typeof setTimeout> | undefined;
	function edit(i: number, text: string) {
		if (!view || view.draft.cues[i].text === text) return;
		view.draft.cues[i] = { ...view.draft.cues[i], text };
		edited = view.draft.cues;
		clearTimeout(timer);
		timer = setTimeout(flush, 800);
	}
	async function flush() {
		clearTimeout(timer);
		if (!edited || !view) return;
		const cues = edited.map(({ start, end, text }) => ({ start, end, text }));
		edited = null;
		try {
			const v = await api<SubtitleDraftView>('PATCH', `${base}/drafts/${view.draft.id}`, { cues });
			if (view) view = { ...v, draft: { ...v.draft, cues } };
		} catch (e) {
			error = `Could not save the edit: ${(e as Error).message}`;
		}
	}
	async function shiftRange(from: number, to: number, d: number) {
		if (!view) return;
		edited = view.draft.cues.map((c, j) => (j >= from && j <= to ? { ...c, start: Math.max(0, c.start + d), end: Math.max(0, c.end + d) } : c));
		view.draft.cues = edited;
		await flush();
	}

	// A block dragged in the sync view (#123): its new timing.
	async function retime(i: number, start: number, end: number) {
		if (!view) return;
		edited = view.draft.cues.map((c, j) => (j === i ? { ...c, start, end } : c));
		view.draft.cues = edited;
		await flush();
	}

	const clock = (ms: number) => {
		const s = Math.floor(ms / 1000);
		return `${String(Math.floor(s / 3600)).padStart(2, '0')}:${String(Math.floor(s / 60) % 60).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`;
	};
	const bible = $derived.by(() => {
		try {
			return ai?.bible ? (JSON.parse(ai.bible) as Record<string, unknown>) : null;
		} catch {
			return null;
		}
	});
	const plain = (v: unknown): string =>
		Array.isArray(v) ? v.map(plain).join(' · ') : v && typeof v === 'object' ? Object.values(v).map(plain).filter(Boolean).join(' → ') : String(v ?? '');
	const issueSummary = $derived.by(() => {
		const n = new Map<string, number>();
		for (const f of ai?.flags ?? []) for (const is of f.issues) n.set(is.replace(/[:\d].*$/, '').trim(), (n.get(is.replace(/[:\d].*$/, '').trim()) ?? 0) + 1);
		return [...n].map(([k, v]) => `${k} ${v}`).join(' · ');
	});
</script>

{#snippet aiActions()}
	<div class="flex items-center gap-2">
		<button type="button" class="btn-sticker bg-card px-4 py-2 text-ink" disabled={!!busy} onclick={() => (confirmReject = true)}>Reject…</button>
		<button type="button" class="btn-sticker px-5 py-2 font-semibold" disabled={!!busy} onclick={() => validate()}>Validate · write to Plex</button>
	</div>
{/snippet}

{@render heading?.({ isAI, actions: view && isAI ? aiActions : null })}

{#if error}<p class="mt-4 text-danger" role="alert">{error}</p>{/if}

{#if !view}
	<p class="mt-6 text-muted">Loading the file…</p>
{:else}
	{#if isAI}
		<div class="mt-4 grid grid-cols-2 gap-3 md:grid-cols-5">
			<div class="card-sticker p-3"><span class="text-xs text-muted">Lines</span><b class="block text-2xl">{view.draft.cues.length}</b>
				<span class="text-xs text-muted">{ai?.lyrics ? `${ai.lyrics} song lines kept as they are` : ' '}</span></div>
			<div class="card-sticker p-3"><span class="text-xs text-muted">Still flagged</span><b class="block text-2xl">{ai?.flags.length ?? '–'}</b>
				<span class="text-xs text-muted">{issueSummary}</span></div>
			<div class="card-sticker p-3"><span class="text-xs text-muted">Fixed by the review</span><b class="block text-2xl">{ai?.corrections.length ?? '–'}</b></div>
			<div class="card-sticker p-3"><span class="text-xs text-muted">Timing</span><b class="block text-lg">Reference track's</b>
				<span class="text-xs text-muted">no sync to check</span></div>
			<div class="card-sticker p-3"><span class="text-xs text-muted">Cost</span><b class="block text-2xl">{ai ? usd(ai.cost) : '–'}</b>
				<span class="text-xs text-muted">{ai ? [...new Set(Object.values(ai.models))].map((m) => m.split('/').at(-1)).join(' + ') : ''}</span></div>
		</div>
	{:else}
		<section class="mt-4 card-sticker p-3">
			<b class="block truncate" title={view.draft.source}>{batchItem?.release || view.draft.source}</b>
			<span class="text-sm text-muted">{view.draft.source}{batchItem ? ` · ${batchItem.tried === 1 ? '1st' : `${batchItem.tried} tried`}` : ''}</span>
		</section>
		<div class="mt-3 grid grid-cols-1 gap-3 md:grid-cols-3">
			<div class="card-sticker p-3"><span class="text-xs text-muted">Sync</span><b class="block text-3xl">{view.analysis.score} %</b>
				<span class="text-xs text-muted">after auto-alignment ({view.fit_label})</span></div>
			<div class="card-sticker p-3"><span class="text-xs text-muted">✦ AI check</span>
				{#if batchItem && batchItem.ai_verdict}
					<b class="block text-xl">{batchItem.ai_verdict === 'match' ? 'Same lines' : batchItem.ai_verdict === 'partial' ? 'Partly the same' : 'Another film'}</b>
					<span class="text-xs text-muted">{batchItem.ai_reason}</span>
				{:else if view.match}
					<b class="block text-xl">{view.match.mismatches} of {view.match.checked} lines differ</b>
					<span class="text-xs text-muted">{view.match.model} · {usd(view.match.cost)}</span>
				{:else}
					<b class="block text-xl">Not checked</b>
					<button type="button" class="text-xs underline" disabled={!!busy} onclick={checkAI}>Check with AI</button>
				{/if}
			</div>
			<div class="card-sticker p-3"><span class="text-xs text-muted">AI checks score</span>
				<b class="block text-3xl">{batchItem && batchItem.ai_score >= 0 ? batchItem.ai_score : '–'}</b>
				<span class="text-xs text-muted">{batchItem && batchItem.ai_score >= 0 ? (batchItem.ai_score >= checksMin.value ? `${checksMin.value} or more` : `under ${checksMin.value}: waits for you`) : 'only when Find subtitles writes good matches'}</span></div>
		</div>
		{#if moments.length}
			<div class="mt-3 flex justify-end">
				<button type="button" class="btn-sticker px-2 py-0.5 text-xs font-semibold" onclick={startCheck}
					title="A final check on the real video: the start, the doubtful lines, the middle and the end. Nothing goes to Plex.">▶ Check on video…</button>
			</div>
		{/if}
		{#if view.draft.reference.length && view.analysis.cues.length === view.draft.cues.length}
			<div class="mt-3">
				<SyncView reference={view.draft.reference} cues={view.draft.cues} raw={view.draft.raw} fit={view.draft.fit}
					matches={view.analysis.cues.map((c) => c.match)} refMatched={view.analysis.ref_matched}
					cueMatched={view.analysis.cues.map((c) => c.match >= 0)} cueIssues={view.analysis.cues.map((c) => c.issues.filter((x) => x !== 'unmatched').length)}
					{selected} label={langName(view.draft.lang)} onselect={select} onshift={shiftRange}
					onretime={retime} onwatch={watch} />
			</div>
		{/if}
	{/if}

	{#if ai?.audio}
		<!-- Made from the audio (#239, storyboard 19e): what was heard, what ✦ Correct made of it -->
		<details class="mt-4 card-sticker p-3 text-sm" open>
			<summary class="cursor-pointer font-semibold">✦ From the audio · {ai.audio.heard.length} lines changed by ✦ Correct{ai.audio.dropped.length ? `, ${ai.audio.dropped.length} dropped` : ''} · timing {ai.audio.timing} %</summary>
			<p class="mt-1 text-xs text-muted">Heard by {ai.audio.listen_model.split('/').at(-1)} in {langName(ai.audio.lang)}, then corrected from the work's names and context. {ai.audio.flags.length} lines were doubted by the speech checks.</p>
			{#if ai.audio.heard.length}
				<ul class="mt-2 divide-y divide-line/20">
					{#each ai.audio.heard as h (h.cue)}
						<li class="grid gap-1 py-1.5 sm:grid-cols-[3rem_1fr_1fr_1fr]">
							<span class="text-xs text-muted">#{h.cue + 1}</span>
							<span><span class="block text-xs text-muted">Heard</span><span class="whitespace-pre-line">{h.heard}</span></span>
							<span><span class="block text-xs text-muted">After ✦ Correct</span><span class="whitespace-pre-line font-semibold">{h.corrected}</span>{#if h.why}<span class="block text-xs text-muted">{h.why}</span>{/if}</span>
							<span><span class="block text-xs text-muted">{lang}</span><span class="whitespace-pre-line">{view.draft.cues[h.cue]?.text ?? ''}</span></span>
						</li>
					{/each}
				</ul>
			{/if}
			{#if ai.audio.dropped.length}
				<p class="mt-2 text-xs font-semibold">Dropped by ✦ Correct (not in the subtitle)</p>
				<ul class="mt-1 text-xs">
					{#each ai.audio.dropped as d (d.start)}<li><span class="text-muted">{clock(d.start)}</span> {d.text}</li>{/each}
				</ul>
			{/if}
		</details>
	{/if}

	<div class="mt-4 grid gap-4 lg:grid-cols-[1fr_18rem]">
		<section class="card-sticker min-w-0 p-0">
			<div class="flex flex-wrap items-center gap-2 border-b-2 border-line p-3" role="tablist" aria-label="Lines">
				<button role="tab" aria-selected={tab === 'doubt'} class="tab-sticker px-3 py-1 text-sm" onclick={() => (tab = 'doubt')}>
					{isAI ? 'Flagged and fixed' : fixRan ? 'Still doubtful' : 'Doubtful'} {doubtful}</button>
				{#if fixRan}
					<button role="tab" aria-selected={tab === 'fixed'} class="tab-sticker px-3 py-1 text-sm" onclick={() => (tab = 'fixed')}>Fixed by AI {aiFixed}</button>
					<button role="tab" aria-selected={tab === 'ok'} class="tab-sticker px-3 py-1 text-sm" onclick={() => (tab = 'ok')}>OK as is {aiOK}</button>
				{/if}
				{#if isAI}
					<button role="tab" aria-selected={tab === 'fixed'} class="tab-sticker px-3 py-1 text-sm" onclick={() => (tab = 'fixed')}>
						Fixed by the review {ai?.corrections.length ?? 0}</button>
				{/if}
				<button role="tab" aria-selected={tab === 'all'} class="tab-sticker px-3 py-1 text-sm" onclick={() => (tab = 'all')}>
					Whole file · reference vs {lang} {view.draft.cues.length}</button>
				<span class="flex-1"></span>
				<input bind:value={find} type="search" placeholder="Find a line" aria-label="Find a line" class="w-48 rounded-lg border-2 border-line bg-card px-2 py-0.5 text-sm" />
			</div>
			<div class="max-h-[calc(100vh-9rem)] min-h-[60vh] overflow-y-auto">
				<table class="w-full text-sm">
					<thead class="sticky top-0 bg-paper text-left text-xs text-muted max-sm:hidden">
						<tr><th class="w-20 p-2">Time</th><th class="p-2">Reference</th><th class="p-2">{lang}{isAI ? ' (AI) · click to edit' : ' (downloaded)'}</th><th class="w-48 p-2">Note</th></tr>
					</thead>
					<tbody>
						{#each found as l, k (`${l.cue}-${l.t}-${k}`)}
							<tr id={l.cue >= 0 ? `line-${l.cue}` : undefined} onclick={() => l.cue >= 0 && (selected = l.cue)}
								class="border-t border-line/15 align-top max-sm:grid max-sm:grid-cols-[4.5rem_minmax(0,1fr)] {selected === l.cue && l.cue >= 0 ? 'outline-2 outline-ink' : ''}
								{l.kind === 'fixed' ? 'bg-sky/20' : l.kind === 'flagged' ? 'bg-cherry/15' : l.kind === 'doubt' ? 'bg-cherry/10' : ''}">
								<td class="p-2 font-mono text-xs text-muted">{clock(l.t)}</td>
								<td class="p-2 whitespace-pre-line"><span class="block text-xs text-muted sm:hidden">Reference</span>{l.ref}</td>
								<td class="p-2 whitespace-pre-line max-sm:col-span-2 max-sm:pt-0"><span class="block text-xs text-muted sm:hidden">{lang}{isAI ? ' (AI)' : ''}</span>
									{#if isAI && l.cue >= 0}
										<textarea class="w-full resize-y rounded border border-line/30 bg-transparent p-1" rows={Math.max(1, l.sub.split('\n').length)}
											value={l.sub} aria-label="Line at {clock(l.t)}" onchange={(e) => edit(l.cue, (e.currentTarget as HTMLTextAreaElement).value)}></textarea>
									{:else}{l.sub || '—'}{/if}
								</td>
								<td class="p-2 text-xs text-muted max-sm:col-span-2 max-sm:pt-0 {l.pairing || l.note || l.fix ? '' : 'max-sm:hidden'}">
									{#if l.pairing}<span class="block">{l.pairing}</span>{/if}
									{l.note}
									{#if l.fix && l.fix.kind !== 'wrong'}
										<button type="button" class="ml-1 underline" disabled={!!busy} onclick={(e) => { e.stopPropagation(); undoFix(l.fix!.id); }}>Undo</button>
									{/if}
								</td>
							</tr>
						{:else}
							<tr><td colspan="4" class="p-4 text-muted">{tab === 'all' ? 'No lines.' : tab === 'doubt' && fixRan ? 'Nothing left to check.' : 'Nothing here: see the whole file.'}</td></tr>
						{/each}
					</tbody>
				</table>
			</div>
		</section>

		<aside class="flex flex-col gap-3">
			{#if !isAI}
				{#if poor}
					<a href={subtitlesHref(ratingKey, code)} class="btn-sticker px-4 py-2 text-center font-semibold">Fix the timing in the studio</a>
					<span class="text-xs text-muted">Under {view.threshold} %: the timing drifts. Use the drift graph's “Shift these lines”, or the studio.</span>
				{:else}
					<button type="button" class="btn-sticker px-4 py-2 font-semibold" disabled={!!busy} onclick={() => validate()}>Validate · write to Plex</button>
				{/if}
				{#if !view.match && !batchItem?.ai_verdict}
					<button type="button" class="btn-sticker bg-card px-4 py-2 text-ink" disabled={!!busy} onclick={checkAI}>✦ Check with AI</button>
				{/if}
				{#if fixRan}
					<section class="card-sticker flex flex-col gap-1 p-3 text-sm">
						<b class="text-base">✦ AI fix done</b>
						<span><b>{aiFixed} fixed</b>, {aiOK} OK as is, {doubtful} still doubtful.</span>
						<span>Cost <b>{usd(view.draft.ai_fix_cost ?? 0)}</b> · {view.draft.ai_fix_model?.split('/').at(-1)}</span>
						<span class="text-xs text-muted">Sync {view.analysis.score} %. The changes are in this draft only.</span>
						{#if fixOffer?.offered}
							<button type="button" class="btn-sticker bg-card mt-1 px-3 py-1 text-ink" disabled={!!busy} onclick={runFix}>✦ Check the {fixOffer.rows} new doubtful lines · about {fixOffer.cost >= 0 ? usd(fixOffer.cost) : '?'}</button>
						{/if}
						{#if view.draft.ai_fixes?.length}
							<button type="button" class="btn-sticker bg-card mt-1 px-3 py-1 text-ink" disabled={!!busy} onclick={() => undoFix(0)}>Undo all AI fixes</button>
						{/if}
					</section>
				{:else if fixOffer?.offered}
					<section class="card-sticker flex flex-col gap-1 p-3 text-sm">
						<b class="text-base">✦ Check and fix the {fixOffer.rows} doubtful lines</b>
						<span>The AI looks at each one with the 2 lines around it: it re-times split or merged lines, writes a missing line, rewords a wrong one, or says it's fine.</span>
						<span><b>about {fixOffer.cost >= 0 ? usd(fixOffer.cost) : '? (price unknown)'}</b> · {fixOffer.model.split('/').at(-1)} · {fixOffer.requests} request{fixOffer.requests === 1 ? '' : 's'}</span>
						<span class="text-xs text-muted">Only these lines are sent, not the whole file. Every change can be undone.</span>
						<button type="button" class="btn-sticker bg-card mt-1 px-3 py-1 font-semibold text-ink" disabled={!!busy} onclick={runFix}>✦ Check and fix</button>
					</section>
				{/if}
				<button type="button" class="btn-sticker bg-card px-4 py-2 text-ink" disabled={!!busy} onclick={() => (confirmReject = true)}>Reject…</button>
				{#if poor}
					<button type="button" class="rounded-xl border-2 border-dashed border-line px-4 py-2 text-sm" disabled={!!busy} onclick={() => validate(true)}>Validate anyway · write to Plex</button>
				{/if}
			{:else}
				{#if selected !== null && view.draft.cues[selected]}
					<section class="card-sticker p-3 text-sm">
						<b class="block whitespace-pre-line">{view.draft.cues[selected].text}</b>
						<span class="text-xs text-muted">{clock(view.draft.cues[selected].start)} · the selected line</span>
						<button type="button" class="btn-sticker mt-2 block px-2 py-0.5 text-xs font-semibold" onclick={() => watch(view!.draft.cues[selected!].start)}>▶ Watch this moment</button>
					</section>
				{/if}
				{#if bible}
					<section class="card-sticker p-3 text-sm">
						<b>Bible · {ai?.bible_key.startsWith('show:') ? seasonIndex ? `season ${seasonIndex}` : 'this season' : 'this film'}</b>
						{#each Object.entries(bible) as [k, v] (k)}
							{#if plain(v)}<span class="mt-1 block"><span class="text-muted">{k}:</span> {plain(v)}</span>{/if}
						{/each}
					</section>
				{/if}
				<section class="card-sticker flex flex-col gap-1 p-3 text-sm">
					<b>Not happy with it?</b>
					<a href={subtitlesHref(ratingKey, code)} class="underline">Translate again or find a file in the studio</a>
					{#if ai && jobLink}<a href="/jobs/{ai.job_id}" class="underline">Job log and cost per step</a>{/if}
				</section>
			{/if}
			<details class="text-sm">
				<summary class="cursor-pointer">••• More</summary>
				<div class="mt-2 flex flex-col gap-1 pl-3">
					{#if onskip}<button type="button" class="text-left underline" onclick={onskip}>Skip for now</button>{/if}
					<a href="{base}/drafts/{view.draft.id}/file" class="underline">Download .srt</a>
					<a href={subtitlesHref(ratingKey, code)} class="underline">Open in the studio</a>
				</div>
			</details>
			{#if busy}<span class="text-sm text-muted" role="status">{busy}</span>{/if}
			<span class="text-xs text-muted">{isAI ? 'An AI translation is never written to Plex without your Validate.' : `Validate writes it to Plex${onskip ? ' and moves to the next file' : ''}. Reject deletes this draft.`}</span>
		</aside>
	</div>
{/if}

{#if watchAt !== null && view}
	<ClipDialog itemKey={ratingKey} version={clip.version} at={watchAt} reference={view.draft.reference} cues={view.draft.cues}
		refLabel={clip.refLabel} pgs={clip.pgs} label={langName(view.draft.lang)} onnudge={isAI ? undefined : shiftRange} onclose={() => (watchAt = null)} />
{/if}

{#if checkVideo && view && moments.length}
	<ClipDialog itemKey={ratingKey} version={clip.version} {moments} reference={view.draft.reference} cues={view.draft.cues}
		refLabel={clip.refLabel} pgs={clip.pgs} label={langName(view.draft.lang)} onnudge={isAI ? undefined : shiftRange} onclose={() => (checkVideo = false)} />
{/if}

{#if confirmReject && view}
	<dialog open class="fixed inset-0 m-auto w-[min(28rem,92vw)] card-sticker p-5 text-ink" aria-labelledby="reject-title">
		<h2 id="reject-title" class="text-lg font-semibold">Reject this {isAI ? 'translation' : 'file'}?</h2>
		<p class="mt-2 text-sm">The draft is deleted; nothing was written to Plex. You can get another file or translate again from the list.</p>
		<div class="mt-4 flex justify-end gap-2">
			<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => (confirmReject = false)}>Cancel</button>
			<button type="button" class="btn-sticker bg-cherry px-3 py-1 font-semibold" onclick={reject}>Reject</button>
		</div>
	</dialog>
{/if}
