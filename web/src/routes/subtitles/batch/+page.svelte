<script lang="ts">
	import BackLink from '#lib/components/BackLink.svelte';
	import { onDestroy } from 'svelte';
	import { goto } from '$app/navigation';
	import { api, episodeCode, type BulkJob, type SubtitleBatch, type SubtitleBatchItem } from '#lib/api.ts';

	// Batch fix of missing subtitles (#38). The job prepares drafts in the
	// background (from OpenSubtitles.com it only reads from Plex; from Plex search,
	// #65, Plex keeps the files in sync); this list uploads the drafts to Plex only
	// after the confirmation below, through the studio's save route.
	let data = $state<SubtitleBatch | null>(null);
	let error = $state<string | null>(null);
	let unchecked = $state(new Set<string>());
	let busy = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;

	async function load() {
		clearTimeout(timer);
		try {
			data = await api<SubtitleBatch>('GET', '/api/subtitles/batch');
			error = null;
		} catch (e) {
			error = (e as Error).message;
		}
		if (data?.batch.state === 'running' || data?.batch.state === 'paused')
			timer = setTimeout(load, data.batch.state === 'running' ? 2000 : 30000);
	}
	load();
	onDestroy(() => clearTimeout(timer));

	const items = $derived(data?.batch.items ?? []);
	const threshold = $derived(data?.threshold ?? 80);
	const fromPlex = $derived(data?.batch.source === 'plex');
	const doneCount = $derived(items.filter((it) => it.status !== 'pending').length);
	const canApply = (it: SubtitleBatchItem) => it.status === 'ready' && !it.saved_at;
	const toApply = $derived(items.filter((it) => canApply(it) && !unchecked.has(it.rating_key)));
	const resetAt = $derived(
		data?.batch.paused_until
			? new Date(data.batch.paused_until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
			: ''
	);

	function toggle(key: string) {
		const s = new Set(unchecked);
		if (!s.delete(key)) s.add(key);
		unchecked = s;
	}
	async function act(method: string, path: string, body?: unknown) {
		busy = true;
		try {
			await api(method, path, body ?? {});
			await load();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
	// Apply, on this page (#59): the drafts go through the batch-action job on
	// the server (it runs on if you leave), each row showing its progress.
	let dialog = $state<HTMLDialogElement>();
	let pending = $state<SubtitleBatchItem[]>([]);
	let applyJob = $state<BulkJob | null>(null);
	const applying = $derived(applyJob !== null && applyJob.state !== 'done');
	const applyState = $derived(new Map((applyJob?.items ?? []).map((it) => [it.rating_key, it])));
	function confirmApply(list: SubtitleBatchItem[]) {
		pending = list;
		dialog?.showModal();
	}
	const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));
	async function poll(until: BulkJob['state']) {
		for (;;) {
			applyJob = (await api<{ job: BulkJob | null }>('GET', '/api/bulk')).job;
			if (!applyJob || applyJob.state === until || applyJob.state === 'done') return applyJob;
			await wait(1000);
		}
	}
	async function apply() {
		dialog?.close();
		error = null;
		try {
			applyJob = (await api<{ job: BulkJob }>('POST', '/api/bulk', { action: 'subtitles', keys: pending.map((it) => it.rating_key) })).job;
			const job = await poll('ready');
			const keys = (job?.items ?? []).filter((it) => it.status === 'ready').map((it) => it.rating_key);
			if (job && keys.length) {
				await api('POST', '/api/bulk/apply', { id: job.id, keys });
				await poll('done');
			}
		} catch (e) {
			error = (e as Error).message;
		}
		await load();
	}
	const retry = () => act('POST', '/api/subtitles/batch/retry', { keys: [] });
	const skipped = $derived(items.filter((it) => it.status === 'skipped').length);
	// A row opens the item's subtitle studio (on its draft, if any), as a link would: its
	// Back returns here. Ctrl/⌘ or Shift opens it in a new tab.
	const studioOf = (it: SubtitleBatchItem) =>
		`/items/${it.rating_key}/subtitles/${it.lang}${it.draft_id ? `?draft=${it.draft_id}` : ''}`;
	function openStudio(e: MouseEvent, it: SubtitleBatchItem) {
		if ((e.target as Element).closest('a, button, input, label')) return;
		if (e.ctrlKey || e.metaKey || e.shiftKey) window.open(studioOf(it), '_blank', 'noopener');
		else goto(studioOf(it));
	}
	const label = (it: SubtitleBatchItem) =>
		it.type === 'episode' ? `${it.show_title} ${episodeCode(it)} ${it.title}` : `${it.title}${it.year ? ` (${it.year})` : ''}`;
	const badge: Record<SubtitleBatchItem['status'], string> = {
		pending: 'bg-paper text-ink',
		ready: 'bg-grass',
		poor: 'bg-cherry',
		skipped: 'bg-sun text-on-fill',
		kept: 'bg-grass',
		written: 'bg-grass'
	};
</script>

<svelte:head><title>Find subtitles · Metadatarr</title></svelte:head>

<BackLink href="/subtitles" label="Subtitle studio" />
<h1 class="mt-2 text-3xl font-bold">Find subtitles</h1>
<p class="mt-2 max-w-2xl text-muted">
	{#if fromPlex}
		For each movie or episode without a subtitle, or whose subtitle is out of sync, Plex downloads its best search results
		(up to 3). One in sync as it is stays in Plex ("Kept in Plex"); any other is deleted again and its aligned version kept as a
		studio draft, written to Plex only when you apply it below.
	{:else}
		For each movie or episode without a subtitle, or whose subtitle is out of sync, the best OpenSubtitles.com candidates
		(up to 3) are downloaded, aligned with the reference track and their sync measured; the best is kept as a studio draft.
		{#if data?.batch.mode !== 'ai_checks'}Nothing is written to Plex until you apply them below.{/if}
	{/if}
	{#if data?.batch.mode === 'ai_checks'}
		<b class="text-ink">Download with AI checks:</b> each best file is checked by AI; one scoring 85 or more is written to Plex with no review
		("Written by AI checks"), one for another film or episode is dropped and the next result tried, the rest waits for you below.
	{/if}
</p>

{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}

{#if !data}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !data.batch.state}
	<p class="mt-6 card-sticker p-6 text-center">
		No batch yet: start one from the <a href="/subtitles" class="underline">No subtitle</a> tab.
	</p>
{:else}
	<div class="mt-6 flex flex-wrap items-center gap-2 text-sm">
		<span aria-live="polite">
			{#if data.batch.state === 'running'}Preparing {doneCount} / {items.length}…
			{:else if data.batch.state === 'paused'}<strong>Paused: quota resets at {resetAt}</strong> ({doneCount} / {items.length} prepared)
			{:else if applying}Applying {(applyJob?.items ?? []).filter((x) => x.status === 'applied' || x.status === 'failed').length} / {pending.length}…
			{:else}Prepared {items.length} / {items.length}.{/if}
		</span>
		{#if data.batch.state === 'paused'}
			<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={busy} onclick={() => act('POST', '/api/subtitles/batch/resume')}>
				Resume now
			</button>
		{/if}
		<span class="ml-auto flex gap-2">
			<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={busy}
				title="Stops the job and clears this list; the drafts stay in the studio" onclick={() => act('DELETE', '/api/subtitles/batch')}>
				{data.batch.state === 'done' ? 'Clear the list' : 'Stop and clear'}
			</button>
			{#if data.batch.state === 'done' && skipped}
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={busy || applying} onclick={retry}
					title={fromPlex ? "Searches Plex again for the skipped rows" : "Searches OpenSubtitles.com again for the skipped rows (searching uses no download)"}>Retry skipped ({skipped})</button>
			{/if}
			<button type="button" class="btn-sticker px-3 py-1 font-semibold" disabled={busy || applying || !toApply.length} onclick={() => confirmApply(toApply)}>
				Apply ({toApply.length})
			</button>
		</span>
	</div>

	<ul class="mt-4 space-y-2">
		{#each items as it (it.rating_key)}
			{@const a = applyState.get(it.rating_key)}
			<!-- The title link is the keyboard way in; the row click only widens it for the mouse. -->
			<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
			<li class="flex cursor-pointer items-center gap-3 card-sticker p-2 text-sm hover:bg-sun/20" onclick={(e) => openStudio(e, it)}>
				<input type="checkbox" aria-label="Apply {label(it)}" disabled={!canApply(it)}
					checked={canApply(it) && !unchecked.has(it.rating_key)} onchange={() => toggle(it.rating_key)} />
				<img src="/api/items/{it.rating_key}/image/poster?w=80" alt="" loading="lazy" width="40" height="60"
					class="h-15 w-10 rounded border-2 border-line object-cover" onerror={(e) => ((e.currentTarget as HTMLElement).style.visibility = 'hidden')} />
				<div class="min-w-0 flex-1">
					<a href={studioOf(it)} class="font-semibold hover:underline">{label(it)}</a>
					{#if it.release}<span class="block truncate text-xs text-muted" title={it.release}>{it.release}{fromPlex ? '' : ' · OpenSubtitles.com'}</span>{/if}
					{#if it.reason}<span class="block text-xs text-muted">{it.reason}</span>{/if}
					{#if it.ai_score >= 0 && it.status !== 'written'}<span class="block text-xs text-muted">AI checks {it.ai_score} (below 85, waits for you){it.ai_reason ? `: ${it.ai_reason}` : ''}</span>
					{:else if it.ai_reason && it.status !== 'written'}<span class="block text-xs text-muted">{it.ai_reason}</span>{/if}
				</div>
				{#if a?.status === 'failed'}<span class="max-w-60 text-xs text-danger">{a.reason}</span>{/if}
				<span class="badge-sticker whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-semibold {a?.status === 'failed' ? 'bg-cherry' : badge[it.status]}">
					{#if it.status === 'written'}✓ Written by AI checks · {it.ai_score}
					{:else if it.saved_at || a?.status === 'applied'}✓ Applied
					{:else if a?.status === 'failed'}Failed
					{:else if applying && a && a.status !== 'skipped'}◐ Applying…
					{:else if it.status === 'kept'}✓ Kept in Plex · {it.score} %
					{:else}{it.status === 'pending' ? 'Waiting' : it.status === 'skipped' ? 'Skipped' : `${it.score} %`}{/if}
				</span>
				{#if canApply(it)}
					<button type="button" class="rounded border border-line px-2 py-0.5 text-xs" disabled={busy || applying} onclick={() => confirmApply([it])}>Apply…</button>
				{/if}
			</li>
		{/each}
	</ul>
{/if}

<dialog bind:this={dialog} class="m-auto w-[min(32rem,92vw)] card-sticker p-5 text-ink backdrop:bg-night/60" aria-labelledby="apply-title">
	<h2 id="apply-title" class="text-lg font-semibold">Upload {pending.length === 1 ? 'this subtitle' : `${pending.length} subtitles`} to Plex?</h2>
	<p class="mt-2 text-sm">
		Each draft is uploaded as a new subtitle track. One replacing an out-of-sync subtitle becomes the one Plex plays; otherwise
		the subtitle Plex plays stays the one selected now. Check a draft in the studio first if the release looks wrong: a good
		sync score can't tell a different cut or language. It runs in the background: you can leave this page.
	</p>
	<div class="mt-4 flex justify-end gap-2">
		<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => dialog?.close()}>Cancel</button>
		<button type="button" class="btn-sticker px-3 py-1 font-semibold" onclick={apply}>Upload to Plex</button>
	</div>
</dialog>
