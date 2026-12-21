<script lang="ts">
	import { tick } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';
	import { api, editorHref, episodeCode, isAISource, subtitlesHref, usd, type Cue, type SubtitleBatchItem, type SubtitleDraftView, type SubtitleFixEstimate, type SubtitleInfo, type SubtitleOverviewRow } from '#lib/api.ts';
	import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';
	import ClipDialog, { type Moment } from '#lib/components/ClipDialog.svelte';
	import Dialog from '#lib/components/Dialog.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Menu from '#lib/components/Menu.svelte';
	import Thumb from '#lib/components/Thumb.svelte';
	import { langName } from '#lib/flags.ts';
	import { frame } from '#lib/frame.svelte.ts';
	import { clock, linesOf, momentsOf, notesOf, type AIReview } from '#lib/review.ts';

	// One subtitle waiting in the Review inbox: what is wrong first, the lines to
	// check, then "Write to Plex". Nothing is written before that click.
	let { row, found, ondone }: {
		row: SubtitleOverviewRow;
		found?: SubtitleBatchItem; // what Find subtitles knows of the file
		ondone: (what: 'written' | 'rejected') => void;
	} = $props();

	loadChecksMin();
	const phone = new MediaQuery('max-width: 767px');
	$effect(() => {
		frame.busy = phone.current;
		return () => (frame.busy = false);
	});

	let view = $state<SubtitleDraftView | null>(null);
	let ai = $state.raw<AIReview | null>(null);
	let offer = $state.raw<SubtitleFixEstimate | null>(null); // AI can check the doubtful lines
	let info = $state.raw<SubtitleInfo | null>(null);
	let error = $state('');
	let busy = $state('');
	// svelte-ignore state_referenced_locally
	const draftId = row.work!.draft_id!; // the page makes a new one of these for each result
	// svelte-ignore state_referenced_locally
	const base = `/api/items/${row.rating_key}/subtitles`;
	const url = `${base}/drafts/${draftId}`;

	async function load() {
		try {
			const v = await api<SubtitleDraftView>('GET', url);
			if (isAISource(v.draft.source)) ai = await api<AIReview>('GET', `${url}/ai`).catch(() => null);
			view = v;
			if (!toCheck) tab = 'all';
			if (!isAISource(v.draft.source)) loadOffer();
		} catch (e) {
			error = (e as Error).message;
		}
		info = await api<SubtitleInfo>('GET', `${base}?lang=${row.lang}`).catch(() => null);
	}
	load();
	const loadOffer = async () => (offer = await api<SubtitleFixEstimate>('GET', `${url}/fix`).catch(() => null));

	const made = $derived(!!view && isAISource(view.draft.source));
	const lang = $derived(langName(row.lang));
	const reference = $derived(info?.streams.find((s) => s.id === view?.draft.reference_id));
	const from = $derived(ai?.audio ? langName(ai.audio.lang) : reference?.language ? langName(reference.language) : 'Compared with');
	const score = $derived(found && found.ai_score >= 0 ? found.ai_score : (view?.draft.ai_score ?? -1));
	const model = (m: string) => m.split('/').at(-1);

	// ---- Lines
	const lines = $derived(view ? linesOf(view, ai) : []);
	const count = (kind: string) => lines.filter((l) => l.kind === kind).length;
	const toCheck = $derived(count('check'));
	const fixed = $derived(count('fixed'));
	const right = $derived(count('ok'));
	const notes = $derived(notesOf(ai));
	type Tab = 'check' | 'fixed' | 'ok' | 'all' | 'heard' | 'notes';
	let tab = $state<Tab>('check');
	const tabs = $derived<{ id: Tab; label: string; n?: number }[]>([
		{ id: 'check', label: 'To check', n: toCheck },
		...(fixed ? [{ id: 'fixed' as const, label: 'Fixed by AI', n: fixed }] : []),
		...(right ? [{ id: 'ok' as const, label: 'Right as it is', n: right }] : []),
		{ id: 'all', label: 'All lines', n: lines.length },
		...(ai?.audio ? [{ id: 'heard' as const, label: 'What was heard', n: ai.audio.heard.length + ai.audio.dropped.length }] : []),
		...(notes.length ? [{ id: 'notes' as const, label: 'Names and tone' }] : [])
	]);
	let find = $state('');
	const shown = $derived.by(() => {
		const list = tab === 'all' ? lines : lines.filter((l) => l.kind === tab);
		const q = find.trim().toLowerCase();
		return q ? list.filter((l) => `${l.from} ${l.text}`.toLowerCase().includes(q)) : list;
	});
	let at = $state(0); // the line J and K are on
	let table = $state<HTMLElement>();
	function open(t: Tab) {
		tab = t;
		at = 0;
	}
	async function onkeydown(e: KeyboardEvent) {
		if (e.ctrlKey || e.metaKey || e.altKey || document.querySelector('dialog[open]')) return;
		const typing = (e.target as Element).closest('input, textarea, select');
		if (typing) {
			if (e.key === 'Escape') (typing as HTMLElement).blur();
			return;
		}
		if ((e.target as Element).closest('button, a') && e.key === 'Enter') return;
		if (e.key === 'j' || e.key === 'k') at = Math.max(0, Math.min(shown.length - 1, at + (e.key === 'j' ? 1 : -1)));
		else if (e.key !== 'Enter') return;
		e.preventDefault();
		await tick();
		const line = table?.querySelector<HTMLElement>(`[data-line="${at}"]`);
		line?.scrollIntoView({ block: 'nearest' });
		if (e.key === 'Enter') line?.querySelector('textarea')?.focus();
	}

	// ---- Edits: kept in the draft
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
			const v = await api<SubtitleDraftView>('PATCH', url, { cues });
			view = { ...v, draft: { ...v.draft, cues } };
			if (!made) loadOffer(); // fewer lines may be doubtful
		} catch (e) {
			error = `Could not save the change: ${(e as Error).message}`;
		}
	}
	$effect(() => () => void flush()); // leaving saves what was just typed

	async function shift(first: number, last: number, ms: number) {
		if (!view) return;
		edited = view.draft.cues.map((c, i) => (i >= first && i <= last ? { ...c, start: Math.max(0, c.start + ms), end: Math.max(0, c.end + ms) } : c));
		view.draft.cues = edited;
		await flush();
	}

	// ---- Actions
	async function run(doing: string, what: () => Promise<unknown>) {
		busy = doing;
		error = '';
		try {
			await flush();
			await what();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	const write = (override = false) => run('Writing to Plex…', async () => {
		await api('POST', `${url}/save`, { select: true, override });
		ondone('written');
	});
	let rejecting = $state(false);
	const reject = () => run('Rejecting…', async () => {
		rejecting = false;
		await api('DELETE', url);
		ondone('rejected');
	});
	const checkMeaning = () => run('AI is reading some lines…', async () => (view = await api<SubtitleDraftView>('POST', `${url}/match`)));
	const checkLines = () => run('AI is checking the lines…', async () => {
		const v = (view = await api<SubtitleDraftView>('POST', `${url}/fix`));
		open(fixed ? 'fixed' : 'check');
		if (v.fix?.failed) error = `AI gave no usable answer for ${v.fix.failed} lines: they stay as they were.`;
		loadOffer();
	});
	const undo = (id: number) => run('Undoing…', async () => {
		view = await api<SubtitleDraftView>('POST', `${url}/fix/undo`, { id });
		loadOffer();
	});

	// ---- On the video
	let clip = $state.raw<{ at?: number; moments?: Moment[] } | null>(null);
	const version = $derived(Math.max(0, (info?.versions ?? []).findIndex((v) => reference && v.part_ids.includes(reference.part_id))));
	const pictures = $derived(reference?.codec.toLowerCase() === 'pgs' && reference.readable ? reference.id : undefined);

	const poor = $derived(!!view && !made && view.poor);
	const wrongFile = $derived(found?.ai_verdict === 'wrong_file');
	const editor = $derived(editorHref(row.rating_key, row.lang, draftId));
	const say = $derived.by<{ tone: string; what: string; more: string }>(() => {
		const under = score >= 0 && score < checksMin.value ? `It scored ${score}. From ${checksMin.value} it would have been written for you.` : '';
		if (wrongFile) return { tone: 'bg-danger-soft text-danger', what: 'This file may be for another film or episode.', more: found!.ai_reason };
		if (poor) return { tone: 'bg-warn-soft text-warn', what: 'Its timing does not fit the video.', more: `It fits ${view!.analysis.score} %, and ${view!.threshold} % is needed. Fix the timing, or reject it and get another.` };
		if (toCheck) return { tone: 'bg-warn-soft text-warn', what: `${toCheck} line${toCheck === 1 ? ' looks' : 's look'} doubtful. Check ${toCheck === 1 ? 'it' : 'them'}, then write the subtitle to Plex.`, more: under };
		return { tone: 'bg-ok-soft text-ok', what: 'No line looks doubtful. You can write it to Plex.', more: under };
	});
	const stats = $derived(view ? [
		{ label: 'Score', value: score >= 0 ? String(score) : 'None', note: score >= 0 ? 'timing and meaning' : 'AI did not check it', warn: score >= 0 && score < checksMin.value },
		{ label: 'Sync', value: `${ai?.audio ? ai.audio.timing : view.analysis.score} %`, note: ai?.audio ? 'timed on the voices' : made ? `timing of the ${reference ? from : 'original'} subtitle` : view.fit_label },
		{ label: 'Lines', value: String(lines.length), note: `${toCheck} to check` },
		{ label: 'Fixed by AI', value: String(fixed), note: made ? 'before you got it' : 'can be undone' },
		...(ai || view.draft.ai_fix_model ? [{ label: 'Cost', value: usd((ai?.cost ?? 0) + (view.draft.ai_fix_cost ?? 0)), note: [...new Set(Object.values(ai?.models ?? { fix: view.draft.ai_fix_model ?? '' }))].map(model).join(', ') }] : [])
	] : []);
	const title = $derived(row.show_title || row.title);
	const place = $derived(row.show_title ? `${episodeCode(row)} · ${row.title}` : row.year ? String(row.year) : '');
	const origin = $derived(!view ? '' : ai?.audio ? `${lang} subtitle made from the ${from} audio` : made ? `Translated by AI${reference ? ` from ${from}` : ''} to ${lang}` : `${lang} subtitle found: ${found?.release || view.draft.source}`);
</script>

<svelte:window {onkeydown} />

{#snippet mainButton(cls = '')}
	{#if poor}<a href={editor} class="btn btn-main {cls}">Fix the timing</a>
	{:else}<button type="button" class="btn btn-main {cls}" disabled={!!busy || !view} onclick={() => write()}>{busy || 'Write to Plex'}</button>{/if}
{/snippet}
{#snippet menu()}
	{@const item = 'flex min-h-9 w-full flex-col justify-center rounded-md px-2.5 py-1 text-left hover:bg-subtle max-md:min-h-11'}
	<button type="button" class={item} disabled={!lines.length} onclick={() => (clip = { moments: momentsOf(view!, lines) })}>Check it on the video…</button>
	{#if view && !made && !view.match && !found?.ai_verdict}<button type="button" class={item} disabled={!!busy} onclick={checkMeaning}>Check the meaning with AI<span class="text-xs text-muted">Compares some lines, a fraction of a cent</span></button>{/if}
	{#if view?.draft.ai_fixes?.length}<button type="button" class={item} disabled={!!busy} onclick={() => undo(0)}>Undo everything AI fixed</button>{/if}
	{#if poor}<button type="button" class={item} disabled={!!busy} onclick={() => write(true)}>Write it to Plex anyway</button>{/if}
	<a href="{url}/file" class={item}>Download the .srt file</a>
	<a href={subtitlesHref(row.rating_key, row.lang)} class={item}>Get another one…</a>
	{#if ai}<a href="/jobs/{ai.job_id}" class={item}>Steps and cost of the job</a>{/if}
{/snippet}

<div class="flex flex-col md:min-h-[calc(100dvh-95px)] max-md:min-h-[calc(100dvh-65px)]">
	<div class="flex flex-wrap items-center gap-3 border-b border-line px-4 py-3 max-md:hidden">
		<Thumb src="/api/items/{row.show_key || row.rating_key}/image/poster?w=100" class="h-[50px] w-[34px] rounded" />
		<div class="min-w-0 flex-1 basis-64">
			<h2 class="text-xl"><a href="/items/{row.rating_key}" class="hover:underline">{title}</a> <span class="font-medium text-muted">{place}</span></h2>
			<p class="truncate text-sm text-muted" title={origin}>{origin}{origin && '. '}Not in Plex yet.</p>
		</div>
		<div class="flex flex-wrap items-center gap-2">
			{#if !poor}<a href={editor} class="btn">Open editor</a>{/if}
			<button type="button" class="btn" disabled={!!busy || !view} onclick={() => (rejecting = true)}>Reject…</button>
			<Menu>{#snippet button()}<Icon name="more" size={16} />More{/snippet}{@render menu()}</Menu>
			{@render mainButton()}
		</div>
	</div>

	{#if error}<p class="bg-danger-soft px-4 py-2.5 text-danger" role="alert">{error}</p>{/if}
	{#if !view}
		{#if !error}<p class="p-4 text-muted">Loading…</p>{/if}
	{:else}
		<div class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-2.5 {say.tone}">
			<p class="min-w-0 flex-1 basis-72"><b>{say.what}</b> <span class="text-sm">{say.more}</span></p>
			{#if offer?.offered && offer.rows}
				<button type="button" class="btn" disabled={!!busy} onclick={checkLines}><Icon name="ai" size={16} />Let AI check {offer.rows === 1 ? 'it' : `the ${offer.rows}`}{offer.cost >= 0 ? `, about ${usd(offer.cost)}` : ', price not known'}</button>
			{/if}
		</div>
		<dl class="grid grid-cols-3 gap-2 px-4 py-3 md:flex md:flex-wrap md:gap-0 md:border-b md:border-line md:p-0">
			{#each stats as s, i (s.label)}
				<div class="min-w-0 max-md:rounded-lg max-md:border max-md:border-line max-md:bg-card max-md:px-3 max-md:py-2 md:border-r md:border-line md:px-4 md:py-2.5 {i > 2 ? 'max-md:hidden' : ''}">
					<dt class="text-sm text-muted">{s.label}</dt>
					<dd class="text-lg font-semibold {s.warn ? 'text-warn' : ''}">{s.value}</dd>
					<dd class="max-w-56 truncate text-xs text-muted" title={s.note}>{s.note}</dd>
				</div>
			{/each}
		</dl>
		{#if found?.ai_reason && !wrongFile}<p class="border-b border-line px-4 py-2 text-sm text-muted">AI compared it with the video's own subtitle: {found.ai_reason}</p>
		{:else if view.match}<p class="border-b border-line px-4 py-2 text-sm text-muted">AI compared {view.match.checked} lines: {view.match.mismatches || 'none'} may not say the same thing. It cost {usd(view.match.cost)}.</p>{/if}

		<div class="flex flex-wrap items-center gap-x-4 border-b border-line px-4">
			<div class="-mb-px flex min-w-0 gap-6 overflow-x-auto" role="tablist" aria-label="Lines">
				{#each tabs as t (t.id)}
					<button type="button" role="tab" aria-selected={tab === t.id} class="min-h-10 border-b-2 whitespace-nowrap max-md:min-h-11 {tab === t.id ? 'border-accent font-semibold' : 'border-transparent text-muted hover:text-ink'}" onclick={() => open(t.id)}>{t.label}{t.n === undefined ? '' : ` ${t.n}`}</button>
				{/each}
			</div>
			{#if tab !== 'notes' && tab !== 'heard' && lines.length > 10}<input bind:value={find} type="search" placeholder="Find a line" aria-label="Find a line" class="field my-1 ml-auto w-44 max-md:w-full" />{/if}
		</div>

		{#if tab === 'notes'}
			<dl class="grid gap-4 p-4 md:grid-cols-2">
				{#each notes as n (n.label)}<div><dt class="font-semibold">{n.label}</dt>{#each n.values as v, i (i)}<dd class="text-muted">{v}</dd>{/each}</div>{/each}
			</dl>
		{:else if tab === 'heard' && ai?.audio}
			<p class="px-4 py-3 text-sm text-muted">What {model(ai.audio.listen_model)} heard, and how AI corrected it before translating.</p>
			<ul class="divide-y divide-line border-y border-line">
				{#each ai.audio.heard as h (h.cue)}
					<li class="grid gap-x-4 px-4 py-2.5 md:grid-cols-3"><span class="whitespace-pre-line text-muted">{h.heard}</span><span class="whitespace-pre-line">{h.corrected}</span><span class="text-sm text-muted">{h.why}</span></li>
				{/each}
				{#each ai.audio.dropped as d (d.start)}
					<li class="grid gap-x-4 px-4 py-2.5 md:grid-cols-3"><span class="text-muted">{d.text}</span><span>Left out</span><span class="font-mono text-sm text-muted">{clock(d.start)}</span></li>
				{/each}
			</ul>
		{:else}
			<table bind:this={table} class="w-full max-md:block">
				<thead class="sticky top-0 z-10 bg-paper text-left text-sm text-muted max-md:hidden">
					<tr class="*:border-b *:border-line *:px-3 *:py-2 *:font-medium"><th class="w-24">Time</th><th class="w-[32%]">{from}</th><th>{lang}{made ? ' (AI)' : ''} · click to edit</th><th class="w-60">Why check it</th></tr>
				</thead>
				<tbody class="max-md:block">
					{#each shown as l, i (`${l.cue}-${l.t}-${i}`)}
						<tr data-line={i} onpointerdown={() => (at = i)} class="group border-b border-line align-top max-md:grid max-md:grid-cols-[1fr_auto] max-md:gap-x-3 max-md:px-4 max-md:py-3 md:*:px-3 md:*:py-2.5 {i === at && !phone.current ? 'bg-select' : ''}">
							<td class="font-mono text-sm text-muted">{clock(l.t)}
								<button type="button" class="block font-sans text-link underline underline-offset-2 max-md:ml-3 max-md:inline {i === at ? '' : 'md:invisible md:group-hover:visible'} focus-visible:visible" aria-label="Watch {clock(l.t)}" onclick={() => (clip = { at: l.t })}>Watch</button></td>
							<td class="whitespace-pre-line max-md:order-3 max-md:col-span-2 max-md:mt-1 max-md:text-muted">{l.from}</td>
							<td class="max-md:order-4 max-md:col-span-2 max-md:mt-1">
								{#if l.cue >= 0 && !l.several}
									<textarea class="-mx-2 -my-1 block w-[calc(100%+16px)] resize-none rounded-md border border-transparent bg-transparent px-2 py-1 [field-sizing:content] hover:border-line focus:border-accent focus:bg-field max-md:border-line" rows={l.text.split('\n').length}
										aria-label="{lang} line at {clock(l.t)}" value={l.text} oninput={(e) => edit(l.cue, e.currentTarget.value)}></textarea>
								{:else}<span class="whitespace-pre-line">{l.text || '(no line)'}</span>{/if}
							</td>
							<td class="text-sm {l.kind === 'check' ? 'text-warn max-md:text-right' : 'text-muted max-md:order-5 max-md:col-span-2 max-md:mt-1'}">{l.why}
								{#if l.fix && l.fix.kind !== 'wrong'}<button type="button" class="ml-1 text-link underline underline-offset-2" disabled={!!busy} onclick={() => undo(l.fix!.id)}>Undo</button>{/if}</td>
						</tr>
					{:else}<tr class="max-md:block"><td colspan="4" class="p-4 text-muted max-md:block">{find ? 'No line says that.' : tab === 'check' ? 'Nothing left to check.' : 'No lines.'}</td></tr>{/each}
				</tbody>
			</table>
		{/if}
		<p class="mt-auto border-t border-line bg-paper px-4 py-2.5 text-sm text-muted max-md:hidden md:sticky md:bottom-0">J and K move between lines, Enter edits. “Write to Plex” uploads the file and opens the next one.</p>
	{/if}
	<div class="sticky bottom-0 z-10 mt-auto flex gap-2 border-t border-line bg-menu px-4 pt-3 pb-[calc(12px+env(safe-area-inset-bottom))] md:hidden">
		<button type="button" class="btn" disabled={!!busy || !view} onclick={() => (rejecting = true)}>Reject…</button>
		{#if !poor}<a href={editor} class="btn">Editor</a>{/if}
		<Menu up label="More">{#snippet button()}<Icon name="more" />{/snippet}{@render menu()}</Menu>
		{@render mainButton('flex-1')}
	</div>
</div>

{#if clip && view}
	<ClipDialog itemKey={row.rating_key} {version} at={clip.at} moments={clip.moments} reference={view.draft.reference} cues={view.draft.cues}
		refLabel={from} pgs={pictures} label={lang} onnudge={made ? undefined : shift} onclose={() => (clip = null)} />
{/if}
{#if rejecting}
	<Dialog title="Reject this subtitle?" width="md:w-[28rem]" onclose={() => (rejecting = false)}>
		<p>It is deleted here. Plex has not changed. You can get another one from the Library.</p>
		{#snippet foot()}
			<button type="button" class="btn" onclick={() => (rejecting = false)}>Cancel</button>
			<button type="button" class="btn btn-main" disabled={!!busy} onclick={reject}>Reject it</button>
		{/snippet}
	</Dialog>
{/if}
