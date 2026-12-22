<script lang="ts">
	import { onDestroy } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';
	import { goto } from '$app/navigation';
	import { api, usd, type BulkItem, type BulkJob } from '#lib/api.ts';
	import Screen from '#lib/components/Screen.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import Thumb from '#lib/components/Thumb.svelte';
	import { frame } from '#lib/frame.svelte.ts';
	import { langName } from '#lib/flags.ts';
	import { langText } from '#lib/item.ts';
	import type { Tone } from '#lib/library.ts';
	import { batchName, countOf, doubtText, keepTick, keptTicks, rowId } from '#lib/review.ts';

	// Many items at once (#59, storyboard 23f): the server prepares a change for
	// each; the ticked ones are written with the button, which is the
	// confirmation. It then runs without this page.
	let job = $state.raw<BulkJob | null>(null);
	let loaded = $state(false);
	let error = $state('');
	let busy = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;
	async function load() {
		clearTimeout(timer);
		try {
			take((await api<{ job: BulkJob | null }>('GET', '/api/bulk')).job);
			error = '';
		} catch (e) {
			error = (e as Error).message;
		}
		loaded = true;
		if (job?.state === 'preparing' || job?.state === 'applying') timer = setTimeout(load, 1000);
	}
	load();
	onDestroy(() => clearTimeout(timer));

	// ---- Ticks: a doubtful change starts unticked. Kept while another image is chosen.
	let ticks = $state.raw<Record<string, boolean>>({});
	function take(j: BulkJob | null) {
		if (j && j.id !== job?.id) ticks = keptTicks(j.id);
		job = j;
	}
	const tick = (it: BulkItem, on: boolean) => (ticks = { ...ticks, ...keepTick(job!.id, rowId(it), on) });
	const ticked = (it: BulkItem) => it.status === 'ready' && (ticks[rowId(it)] ?? !it.doubt);

	const items = $derived(job?.items ?? []);
	const name = $derived(job ? batchName(job) : null);
	const isText = $derived(job?.action === 'ai_text');
	const isMatch = $derived(job?.action === 'match');
	const isFix = $derived(job?.action === 'fix_texts');
	const langOf = $derived(langName(items.find((it) => it.lang)?.lang ?? ''));
	const of = (status: BulkItem['status']) => items.filter((it) => it.status === status);
	const ready = $derived(of('ready'));
	const chosen = $derived(ready.filter(ticked));
	const doubtful = $derived(ready.filter((it) => it.doubt));
	const kept = $derived(of('kept'));
	// "Fix texts": a kept row stays in its place, with its Undo.
	const texts = $derived(items.filter((it) => it.status === 'ready' || it.status === 'kept'));
	const without = $derived(of('skipped'));
	const prepared = $derived(items.length - of('pending').length);
	const queue = $derived(of('applied').length + of('failed').length);
	let only = $state<'all' | 'doubt'>('all');
	const shown = $derived(only === 'doubt' && doubtful.length ? doubtful : ready);
	const summary = $derived(
		`${chosen.length} of ${ready.length + kept.length} ticked${kept.length ? ` · ${kept.length} ${kept.length === 1 ? 'is kept as it was' : 'are kept as they were'}` : ''}${job?.cost ? ` · AI cost ${usd(job.cost)}` : ''}`
	);
	const leftOut = $derived.by(() => {
		const out = ready.filter((it) => it.doubt && !ticked(it));
		const langs = out.filter((it) => it.doubt === 'language').length;
		return !out.length ? '' : langs === out.length ? `${out.length === 1 ? 'One is' : `${out.length} are`} left out: not in your language.` : `${out.length} doubtful ${out.length === 1 ? 'one is' : 'ones are'} left out.`;
	});
	const writeLabel = $derived(isMatch ? `Confirm ${countOf(chosen.length, name!)}` : name ? `Write ${countOf(chosen.length, name)} to Plex` : '');

	async function act(method: 'POST' | 'PUT' | 'DELETE', path: string, body?: unknown) {
		busy = true;
		error = '';
		try {
			await api(method, path, body);
			return true;
		} catch (e) {
			error = (e as Error).message;
			return false;
		} finally {
			busy = false;
		}
	}
	const write = async () => (await act('POST', '/api/bulk/apply', { id: job!.id, keys: chosen.map(rowId) })) && load();
	const rowPath = (it: BulkItem) => `/api/bulk/items/${it.rating_key}${it.field ? `?field=${it.field}` : ''}`;
	const keep = async (it: BulkItem, on: boolean) => (await act('PUT', rowPath(it), { id: job!.id, keep: on })) && load();
	const drop = async (to: string) => (await act('DELETE', '/api/bulk')) && goto(to);
	const editText = async (it: BulkItem, text: string) => text.trim() !== it.after && (await act('PUT', rowPath(it), { id: job!.id, text })) && load();
	const change = (it: BulkItem) => (isMatch ? `/items/${it.rating_key}/match?batch=${job!.id}` : `/items/${it.rating_key}/images/${job!.action}?batch=${job!.id}`);

	const phone = new MediaQuery('max-width: 767px');
	$effect(() => {
		frame.busy = phone.current && job?.state === 'ready';
		return () => (frame.busy = false);
	});
	const results: Partial<Record<BulkItem['status'], { tone: Tone; label: string }>> = {
		kept: { tone: 'neutral', label: 'Kept by you' },
		applied: { tone: 'ok', label: 'Done' }, failed: { tone: 'danger', label: 'Failed' }, ready: { tone: 'neutral', label: 'Left out' }, skipped: { tone: 'neutral', label: 'Nothing found' }
	};
	const large = (src: string) => src.replace('/w185/', '/w500/');
	const hide = (e: Event) => ((e.currentTarget as HTMLElement).style.visibility = 'hidden');
	const cols = $derived(job?.action === 'poster' ? 'grid-cols-2 sm:grid-cols-3 @3xl:grid-cols-4 @5xl:grid-cols-6' : 'grid-cols-2 @3xl:grid-cols-3 @5xl:grid-cols-4');
</script>

<svelte:head><title>{name?.title ?? 'Many items at once'} · Metadatarr</title></svelte:head>

{#snippet box(it: BulkItem, cls = '')}<input type="checkbox" class="size-4 {cls}" aria-label={it.title} checked={ticked(it)} onchange={(e) => tick(it, e.currentTarget.checked)} />{/snippet}

{#snippet foot()}
	{#if job?.state === 'ready' && ready.length}
		<div class="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-2 border-t border-line bg-select px-4 py-3 max-md:bg-menu max-md:pb-[calc(12px+env(safe-area-inset-bottom))]">
			{#if isFix}<span class="flex-1 text-sm text-muted max-md:basis-full">{summary}</span>
			{:else}<b class="max-md:sr-only">{chosen.length} of {ready.length} ticked</b>
				<span class="flex-1 text-sm text-muted max-md:basis-full {leftOut ? '' : 'max-md:hidden'}">{leftOut}</span>{/if}
			<button type="button" class="btn md:border-transparent md:bg-transparent" disabled={busy} onclick={() => drop('/library')}>Throw away</button>
			<button type="button" class="btn btn-main max-md:flex-1" disabled={busy || !chosen.length} onclick={write}>{writeLabel}</button>
		</div>
	{/if}
{/snippet}

<Screen title={name?.title ?? 'Many items at once'} sub={items.length ? `${items.length} selected` : ''} flush back={{ href: '/review', label: 'Review' }} {foot}
	listed={job?.state === 'done' ? 'Finished' : job?.state === 'applying' ? 'Writing to Plex' : 'Nothing is in Plex yet'}>
	{#if error}<p class="px-4 py-3 text-danger" role="alert">{error}</p>{/if}
	{#if !loaded}<p class="p-4 text-muted">Loading…</p>
	{:else if !job || !name}
		<div class="mx-auto max-w-md px-4 py-16 text-center">
			<h2 class="text-xl">Nothing is being prepared</h2>
			<p class="mt-1 text-muted">Tick items in the Library, then choose what to do with all of them.</p>
			<a href="/library" class="btn btn-main mt-4">Open the Library</a>
		</div>
	{:else if job.state === 'preparing' || job.state === 'applying'}
		{@const n = job.state === 'preparing' ? prepared : queue}
		{@const all = job.state === 'preparing' ? items.length : queue + job.items.filter((it) => it.status === 'ready' && it.queued).length}
		<div class="mx-auto max-w-md px-4 py-16" role="status">
			<h2 class="text-xl">{job.state === 'preparing' ? (isFix ? 'Preparing the texts' : `Looking for the best ${name.many}`) : isMatch ? 'Saving the matches' : 'Writing to Plex'}</h2>
			<p class="mt-1 text-muted">{n} of {all}. {job.state === 'preparing' ? 'Nothing is written to Plex.' : ''} You can leave this page.</p>
			<div class="mt-4 h-1.5 overflow-hidden rounded-full bg-subtle"><div class="h-full bg-run transition-[width]" style="width:{all ? (n / all) * 100 : 0}%"></div></div>
			{#if job.state === 'preparing'}<button type="button" class="btn mt-5" disabled={busy} onclick={() => drop('/library')}>Stop</button>{/if}
		</div>
	{:else if job.state === 'done'}
		<div class="mx-auto max-w-3xl px-4 py-5">
			<h2 class="text-xl">{countOf(of('applied').length, name)} {isMatch ? 'confirmed' : 'written to Plex'}</h2>
			<p class="mt-1 text-muted">{of('failed').length ? `${of('failed').length} failed: the reason is on each line.` : isMatch ? 'Images and texts can now be found for them.' : `Plex keeps ${of('applied').length === 1 ? 'it' : 'them'}, even after it refreshes its metadata.`}</p>
			<button type="button" class="btn btn-main mt-4" disabled={busy} onclick={() => drop('/library')}>Back to the Library</button>
			<ul class="panel mt-5 divide-y divide-line">
				{#each [...of('failed'), ...of('applied'), ...kept, ...ready, ...without] as it (rowId(it))}
					<li class="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5"><a href="/items/{it.rating_key}" class="min-w-0 flex-1 hover:underline">{it.title}{it.field === 'summary' ? ' · summary' : ''}</a>
						{#if it.status === 'failed' && it.reason}<span class="text-sm text-danger">{it.reason}</span>{/if}<StatusChip {...results[it.status]!} /></li>
				{/each}
			</ul>
		</div>
	{:else}
		<div class="flex flex-wrap items-center gap-3 border-b border-line px-4 py-3">
			<p class="min-w-0 flex-1 basis-72">
				{#if isFix && texts.length}Read them, change what you like, and untick the ones to decide later. A text you prefer as it was: “Keep the old one”.
				{:else if !ready.length}Nothing was found for these items.
				{:else if isText}AI wrote these. Read them, change what you like, and untick the ones you do not want.{job.cost ? ` It cost ${usd(job.cost)}.` : ''}
				{:else if isMatch}This is what TMDB has for each. Untick the ones that are wrong. Nothing changes in Plex.
				{:else}We picked the best {name.one} for each. Untick the ones you do not want.{/if}</p>
			{#if doubtful.length}
				{#each [{ v: 'all' as const, label: 'All', n: ready.length }, { v: 'doubt' as const, label: 'To look at', n: doubtful.length }] as f (f.v)}
					<button type="button" aria-pressed={only === f.v} class="btn {only === f.v ? 'border-muted bg-select' : 'font-normal'}" onclick={() => (only = f.v)}>{f.label} <span class="font-normal text-muted">{f.n}</span></button>
				{/each}
			{/if}
		</div>
		<div class="@container px-4 py-4">
			{#if isFix}
				<ul class="panel divide-y divide-line {texts.length ? '' : 'hidden'}">
					{#each texts as it (rowId(it))}
						{@const on = ticked(it)}
						{@const what = it.field === 'summary' ? 'summary' : 'title'}
						<li class="flex gap-3 px-4 py-3.5">
							{#if it.status === 'ready'}{@render box(it, 'mt-1')}{:else}<span class="w-4 shrink-0"></span>{/if}
							<div class="grid min-w-0 flex-1 gap-x-6 gap-y-2 @3xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)_auto] @3xl:items-start">
								<div class="min-w-0"><a href="/items/{it.rating_key}" class="font-semibold [overflow-wrap:anywhere] hover:underline">{it.title}</a>
									{#if what === 'summary'}<p class="line-clamp-3 text-sm text-muted">Summary now: {it.before}</p>{/if}</div>
								{#if it.status === 'kept'}
									<p class="text-muted"><StatusChip tone="neutral" label="Kept by you" /><span class="mt-1 block text-sm">It keeps this {what} and is not checked again.</span></p>
									<button type="button" class="btn justify-self-start" disabled={busy} onclick={() => keep(it, false)}>Undo<span class="sr-only">: {it.title}</span></button>
								{:else}
									<div class="min-w-0 {on ? '' : 'opacity-70'}">
										<textarea class="field w-full resize-none py-2 [field-sizing:content]" aria-label="{langOf} {what} of {it.title}" value={it.after} onchange={(e) => editText(it, e.currentTarget.value)}></textarea>
										<p class="text-sm text-muted">{it.source === 'ai' ? 'By AI' : 'TMDB'}</p>
									</div>
									<button type="button" class="btn justify-self-start" disabled={busy} onclick={() => keep(it, true)}>Keep the old one<span class="sr-only">: {it.title}</span></button>
								{/if}
							</div>
						</li>
					{/each}
				</ul>
			{:else if isText || isMatch}
				<ul class="panel divide-y divide-line {ready.length ? '' : 'hidden'}">
					{#each shown as it (it.rating_key)}
						{@const on = ticked(it)}
						<li class="flex gap-3 px-4 py-3.5">
							{@render box(it, 'mt-1')}
							{#if isMatch}
								<Thumb src={it.before || `/api/items/${it.rating_key}/image/poster?w=185`} alt="In your library" class="h-[84px] w-14 rounded {on ? '' : 'opacity-60'}" />
								<Thumb src={it.after ?? ''} alt="On TMDB" class="h-[84px] w-14 rounded {on ? '' : 'opacity-60'}" />
								<div class="min-w-0 flex-1"><a href="/items/{it.rating_key}" class="font-semibold hover:underline">{it.title}</a>
									<p class="text-muted">TMDB: <span class="text-ink">{it.reason}</span></p>
									{#if it.doubt}<p class="text-sm text-warn">{doubtText(it.lang, it.doubt)}</p>{/if}
									<a href={change(it)} class="btn mt-2 @3xl:hidden">Change…</a></div>
								<a href={change(it)} class="btn self-center @max-3xl:hidden">Change…<span class="sr-only"> {it.title}</span></a>
							{:else}
								<div class="grid min-w-0 flex-1 gap-x-6 gap-y-2 @3xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] {on ? '' : 'opacity-70'}">
									<div><a href="/items/{it.rating_key}" class="font-semibold hover:underline">{it.title}</a><p class="text-sm text-muted">Now: {it.before || 'empty'}</p></div>
									<textarea class="field w-full resize-none py-2 [field-sizing:content]" aria-label="New {name.one} of {it.title}" value={it.after} onchange={(e) => editText(it, e.currentTarget.value)}></textarea>
								</div>
							{/if}
						</li>
					{/each}
				</ul>
			{:else}
				<ul class="grid gap-3.5 {cols} max-md:gap-2.5">
					{#each shown as it (it.rating_key)}
						{@const on = ticked(it)}
						<li class="overflow-hidden rounded-[10px] border bg-card {on ? 'border-muted' : 'border-line'}">
							<label class="relative grid cursor-pointer grid-cols-1 grid-rows-1 bg-night {job.action === 'poster' ? 'aspect-[2/3]' : job.action === 'logo' ? 'aspect-[16/7] p-4' : 'aspect-video'}">
								{@render box(it, 'absolute top-2.5 left-2.5 z-10')}
								<img src={large(it.after ?? '')} alt="" loading="lazy" onerror={hide} class="size-full object-contain {on ? '' : 'opacity-50'}" />
							</label>
							<div class="flex flex-wrap items-center gap-2 px-3 py-2.5">
								<div class="min-w-0 flex-1 basis-24"><a href="/items/{it.rating_key}" class="block truncate font-semibold hover:underline {on ? '' : 'text-muted'}">{it.title}</a>
									<p class="truncate text-sm {it.doubt ? 'text-warn' : 'text-muted'}">{it.doubt ? doubtText(it.lang, it.doubt) : it.lang ? langText(it.lang === 'none' ? '' : it.lang) : 'Language not known'}</p></div>
								<a href={change(it)} class="btn">Change…<span class="sr-only"> {it.title}</span></a>
							</div>
						</li>
					{/each}
				</ul>
			{/if}
			{#if without.length}
				<details class="mt-5" open={!ready.length}>
					<summary class="cursor-pointer text-muted">{without.length} without a {isFix ? 'new text' : name.one}</summary>
					<ul class="panel mt-2 divide-y divide-line">
						{#each without as it (rowId(it))}
							<li class="flex flex-wrap items-center gap-x-3 px-4 py-2.5"><a href="/items/{it.rating_key}" class="min-w-0 flex-1 basis-40 hover:underline">{it.title}</a><span class="text-sm text-muted">{it.reason}</span></li>
						{/each}
					</ul>
				</details>
			{/if}
			{#if !ready.length}<button type="button" class="btn btn-main mt-5" disabled={busy} onclick={() => drop('/library')}>Back to the Library</button>{/if}
		</div>
	{/if}
</Screen>
