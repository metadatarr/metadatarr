<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { tick } from 'svelte';
	import SyncView from '#lib/components/SyncView.svelte';
	import { langName } from '#lib/flags.ts';
	import { api, episodeCode, usd, type Cue, type SubtitleBatch, type SubtitleBatchItem, type SubtitleDraftView, type SubtitleOverviewRow } from '#lib/api.ts';

	// Review queue (#98, storyboard 01c and 01d): every draft waiting for review,
	// one at a time. A download shows its sync, its AI check and the lines side by
	// side; an AI translation its flags, the review's fixes and the bible.
	// Nothing is written to Plex before Validate.
	type AIReview = {
		job_id: number;
		cost: number;
		models: Record<string, string>;
		bible: string;
		bible_key: string;
		flags: { cue: number; issues: string[] }[];
		corrections: { cue: number; step: string; before: string; after: string; why: string }[];
		lyrics: number;
	};

	let queue = $state<SubtitleOverviewRow[]>([]);
	let batchItems = $state<Map<string, SubtitleBatchItem>>(new Map());
	let at = $state(0);
	// The count stays put while files leave the queue (#113): "3 of 10", not "1 of 8".
	let total = $state(0);
	let applied = $state(0);
	let rejected = $state(0);
	let view = $state<SubtitleDraftView | null>(null);
	let ai = $state<AIReview | null>(null);
	let error = $state<string | null>(null);
	let busy = $state('');
	let loading = $state(true);

	const row = $derived(queue[at]);
	const isAI = $derived(!!view?.draft.source.startsWith('AI translation'));
	const lang = $derived(langName(row?.lang ?? ''));
	const base = $derived(row ? `/api/items/${row.rating_key}/subtitles` : '');
	const name = (r: SubtitleOverviewRow) =>
		r.type === 'episode' ? `${r.show_title} · ${episodeCode(r)} “${r.title}”` : `${r.title}${r.year ? ` (${r.year})` : ''}`;

	async function loadQueue() {
		try {
			const [r, b] = await Promise.all([
				api<{ items: SubtitleOverviewRow[] }>('GET', '/api/subtitles'),
				api<SubtitleBatch>('GET', '/api/subtitles/batch')
			]);
			// Downloads first, then AI translations.
			queue = r.items.filter((x) => x.state === 'ready' && x.work?.draft_id)
				.toSorted((a, b) => Number(a.work!.kind === 'ai') - Number(b.work!.kind === 'ai'));
			total = queue.length;
			batchItems = new Map(b.batch.items.filter((x) => x.draft_id).map((x) => [x.draft_id, x]));
			const want = page.url.searchParams.get('draft');
			at = Math.max(0, queue.findIndex((x) => x.work?.draft_id === want));
		} catch (e) {
			error = (e as Error).message;
		} finally {
			loading = false;
		}
	}
	loadQueue();

	$effect(() => {
		if (row) open(row);
	});
	async function open(r: SubtitleOverviewRow) {
		view = null;
		ai = null;
		error = null;
		tab = 'doubt';
		selected = null;
		try {
			const v = await api<SubtitleDraftView>('GET', `/api/items/${r.rating_key}/subtitles/drafts/${r.work!.draft_id}`);
			if (r !== row) return;
			view = v;
			await tick();
			if (!doubtful) tab = 'all';
			if (v.draft.source.startsWith('AI translation')) {
				ai = await api<AIReview>('GET', `/api/items/${r.rating_key}/subtitles/drafts/${r.work!.draft_id}/ai`).catch(() => null);
			}
		} catch (e) {
			error = (e as Error).message;
		}
	}
	function next() {
		if (at + 1 < queue.length) at++;
		else goto('/subtitles');
	}
	// Validate and Reject take the file out of the queue.
	function drop(kept = true) {
		if (kept) applied++;
		else rejected++;
		queue = queue.filter((_, i) => i !== at);
		if (at >= queue.length) {
			if (!queue.length) goto('/subtitles');
			else at = queue.length - 1;
		}
	}

	const poor = $derived(!!view && !isAI && view.poor);
	async function validate(override = false) {
		busy = 'Writing to Plex…';
		error = null;
		try {
			await flush();
			await api('POST', `${base}/drafts/${view!.draft.id}/save`, { select: true, override });
			drop();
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
			drop(false);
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
	type Line = { t: number; ref: string; sub: string; cue: number; issues: string[]; note: string; kind: '' | 'doubt' | 'flagged' | 'fixed' };
	const issueText: Record<string, string> = {
		overlap: 'overlaps the previous line', short: 'too short on screen', long: 'too long on screen', lines: 'more than 2 lines',
		chars: 'a line over 42 characters', speed: 'too fast to read', unmatched: 'no reference line at this time',
		meaning: "AI: doesn't say what the reference says", empty: 'empty'
	};
	const lines = $derived.by(() => {
		if (!view) return [] as Line[];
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
	let tab = $state<'doubt' | 'fixed' | 'all'>('doubt');
	const shownLines = $derived(
		tab === 'all' ? lines : tab === 'fixed' ? lines.filter((l) => l.kind === 'fixed') : lines.filter((l) => l.kind !== '')
	);
	const doubtful = $derived(lines.filter((l) => l.kind !== '').length);
	let find = $state('');
	const found = $derived(find ? shownLines.filter((l) => (l.ref + ' ' + l.sub).toLowerCase().includes(find.toLowerCase())) : shownLines);
	let selected = $state<number | null>(null);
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

	const batchItem = $derived(view ? batchItems.get(view.draft.id) : undefined);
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

<svelte:head><title>Review · Subtitles · Metadatarr</title></svelte:head>

<div class="flex flex-wrap items-center gap-4">
	<a href="/subtitles" class="btn-sticker bg-card px-3 py-1 text-ink">← Subtitles</a>
	{#if queue.length}
		<span class="font-semibold">Review · {applied + rejected + at + 1} of {total}</span>
		<div class="flex h-3 w-40 overflow-hidden rounded-full border-2 border-line bg-card">
			<div class="h-full bg-grass" style="width:{(applied / total) * 100}%"></div>
			<div class="h-full bg-sun" style="width:{(rejected / total) * 100}%"></div>
		</div>
		<span class="text-sm text-muted">{applied} applied · {rejected} rejected · {queue.length} left</span>
		<span class="flex-1"></span>
		{#if at > 0}<button type="button" class="underline" onclick={() => at--}>← Previous file</button>{/if}
	{/if}
</div>

{#if error}<p class="mt-4 text-danger" role="alert">{error}</p>{/if}

{#if loading}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !queue.length}
	<p class="mt-6 card-sticker p-4">Nothing waits for your review. <a href="/subtitles" class="underline">Back to the list</a></p>
{:else if row}
	<div class="mt-5 flex flex-wrap items-start justify-between gap-4">
		<div>
			<span class="text-sm text-muted">{name(row)}{isAI ? ' · from the reference track' : ''}</span>
			<h1 class="text-3xl font-semibold">{isAI ? `✦ ${lang} translation by AI` : `${lang} subtitle, downloaded`}</h1>
		</div>
		{#if view && isAI}
			<div class="flex items-center gap-2">
				<button type="button" class="btn-sticker bg-card px-4 py-2 text-ink" disabled={!!busy} onclick={() => (confirmReject = true)}>Reject…</button>
				<button type="button" class="btn-sticker px-5 py-2 font-semibold" disabled={!!busy} onclick={() => validate()}>Validate · write to Plex</button>
			</div>
		{/if}
	</div>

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
					<span class="text-xs text-muted">{batchItem && batchItem.ai_score >= 0 ? (batchItem.ai_score >= 85 ? '85 or more' : 'under 85: waits for you') : 'only when Find subtitles writes good matches'}</span></div>
			</div>
			{#if view.draft.reference.length && view.analysis.cues.length === view.draft.cues.length}
				<div class="mt-3">
					<SyncView reference={view.draft.reference} cues={view.draft.cues} raw={view.draft.raw} fit={view.draft.fit}
						matches={view.analysis.cues.map((c) => c.match)} refMatched={view.analysis.ref_matched}
						cueMatched={view.analysis.cues.map((c) => c.match >= 0)} cueIssues={view.analysis.cues.map((c) => c.issues.filter((x) => x !== 'unmatched').length)}
						{selected} label={langName(view.draft.lang)} onselect={select} onshift={shiftRange}
						onretime={retime} />
				</div>
			{/if}
		{/if}

		<div class="mt-4 grid gap-4 lg:grid-cols-[1fr_18rem]">
			<section class="card-sticker min-w-0 p-0">
				<div class="flex flex-wrap items-center gap-2 border-b-2 border-line p-3" role="tablist" aria-label="Lines">
					<button role="tab" aria-selected={tab === 'doubt'} class="tab-sticker px-3 py-1 text-sm" onclick={() => (tab = 'doubt')}>
						{isAI ? 'Flagged and fixed' : 'Doubtful'} {doubtful}</button>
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
						<thead class="sticky top-0 bg-paper text-left text-xs text-muted">
							<tr><th class="w-20 p-2">Time</th><th class="p-2">Reference</th><th class="p-2">{lang}{isAI ? ' (AI) · click to edit' : ' (downloaded)'}</th><th class="w-48 p-2">Note</th></tr>
						</thead>
						<tbody>
							{#each found as l, k (`${l.cue}-${l.t}-${k}`)}
								<tr id={l.cue >= 0 ? `line-${l.cue}` : undefined} onclick={() => l.cue >= 0 && (selected = l.cue)}
									class="border-t border-line/15 align-top {selected === l.cue && l.cue >= 0 ? 'outline-2 outline-ink' : ''}
									{l.kind === 'fixed' ? 'bg-sky/20' : l.kind === 'flagged' ? 'bg-cherry/15' : l.kind === 'doubt' ? 'bg-cherry/10' : ''}">
									<td class="p-2 font-mono text-xs text-muted">{clock(l.t)}</td>
									<td class="p-2 whitespace-pre-line">{l.ref}</td>
									<td class="p-2 whitespace-pre-line">
										{#if isAI && l.cue >= 0}
											<textarea class="w-full resize-y rounded border border-line/30 bg-transparent p-1" rows={Math.max(1, l.sub.split('\n').length)}
												value={l.sub} aria-label="Line at {clock(l.t)}" onchange={(e) => edit(l.cue, (e.currentTarget as HTMLTextAreaElement).value)}></textarea>
										{:else}{l.sub || '—'}{/if}
									</td>
									<td class="p-2 text-xs text-muted">{l.note}</td>
								</tr>
							{:else}
								<tr><td colspan="4" class="p-4 text-muted">{tab === 'all' ? 'No lines.' : 'Nothing here: see the whole file.'}</td></tr>
							{/each}
						</tbody>
					</table>
				</div>
			</section>

			<aside class="flex flex-col gap-3">
				{#if !isAI}
					{#if poor}
						<a href="/items/{row.rating_key}/subtitles/{row.lang}" class="btn-sticker px-4 py-2 text-center font-semibold">Fix the timing in the studio</a>
						<span class="text-xs text-muted">Under {view.threshold} %: the timing drifts. Use the drift graph's “Shift these lines”, or the studio.</span>
					{:else}
						<button type="button" class="btn-sticker px-4 py-2 font-semibold" disabled={!!busy} onclick={() => validate()}>Validate · write to Plex</button>
					{/if}
					{#if !view.match && !batchItem?.ai_verdict}
						<button type="button" class="btn-sticker bg-card px-4 py-2 text-ink" disabled={!!busy} onclick={checkAI}>✦ Check with AI</button>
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
						</section>
					{/if}
					{#if bible}
						<section class="card-sticker p-3 text-sm">
							<b>Bible · {ai?.bible_key.startsWith('show:') ? `season ${row.season_index}` : 'this film'}</b>
							{#each Object.entries(bible) as [k, v] (k)}
								{#if plain(v)}<span class="mt-1 block"><span class="text-muted">{k}:</span> {plain(v)}</span>{/if}
							{/each}
						</section>
					{/if}
					<section class="card-sticker flex flex-col gap-1 p-3 text-sm">
						<b>Not happy with it?</b>
						<a href="/items/{row.rating_key}/subtitles/{row.lang}" class="underline">Translate again or find a file in the studio</a>
						{#if ai}<a href="/jobs/{ai.job_id}" class="underline">Job log and cost per step</a>{/if}
					</section>
				{/if}
				<details class="text-sm">
					<summary class="cursor-pointer">••• More</summary>
					<div class="mt-2 flex flex-col gap-1 pl-3">
						<button type="button" class="text-left underline" onclick={next}>Skip for now</button>
						<a href="{base}/drafts/{view.draft.id}/file" class="underline">Download .srt</a>
						<a href="/items/{row.rating_key}/subtitles/{row.lang}" class="underline">Open in the studio</a>
					</div>
				</details>
				{#if busy}<span class="text-sm text-muted" role="status">{busy}</span>{/if}
				<span class="text-xs text-muted">{isAI ? 'An AI translation is never written to Plex without your Validate.' : 'Validate writes it to Plex and moves to the next file. Reject deletes this draft.'}</span>
			</aside>
		</div>
	{/if}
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
