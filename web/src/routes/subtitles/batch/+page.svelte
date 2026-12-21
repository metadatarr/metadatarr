<script lang="ts">
	import Screen from '#lib/components/Screen.svelte';
	import { onDestroy } from 'svelte';
	import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';
	import { goto } from '$app/navigation';
	import JobSteps, { type JobStep } from '#lib/components/JobSteps.svelte';
	import BatchResults from '#lib/components/BatchResults.svelte';
	import { api, editorHref, episodeCode, subtitlesHref, type SubtitleBatch, type SubtitleBatchItem, type SubtitleOverviewRow } from '#lib/api.ts';

	// The Find subtitles run (#38, #136): progress only. The job prepares drafts in the
	// background (from OpenSubtitles.com it only reads from Plex; from Plex search, #65,
	// Plex keeps the files in sync; with AI checks, #94, good matches are written); every
	// other draft is checked and applied in the review queue, never here.
	loadChecksMin();

	let data = $state<SubtitleBatch | null>(null);
	// The drafts the review queue lists (rows Ready to apply, from this batch): the same count as Review.
	let inReview = $state(new Set<string>());
	let error = $state<string | null>(null);
	let busy = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;

	async function load() {
		clearTimeout(timer);
		try {
			const [b, o] = await Promise.all([
				api<SubtitleBatch>('GET', '/api/subtitles/batch'),
				api<{ items: SubtitleOverviewRow[] }>('GET', '/api/subtitles')
			]);
			data = b;
			inReview = new Set(o.items.filter((r) => r.state === 'ready' && r.work?.kind === 'batch' && r.work.draft_id).map((r) => r.work!.draft_id!));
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
	const fromPlex = $derived(data?.batch.source === 'plex');
	const doneCount = $derived(items.filter((it) => it.status !== 'pending').length);
	// A draft not written yet, and still the row's draft (not replaced by a later subtitle or AI translation), waits in Review.
	const waits = (it: SubtitleBatchItem) => !!it.draft_id && !it.saved_at && inReview.has(it.draft_id);
	const waiting = $derived(items.filter(waits).length);
	const written = $derived(items.filter((it) => it.status === 'written' || it.status === 'kept' || it.saved_at).length);
	const resetAt = $derived(
		data?.batch.paused_until
			? new Date(data.batch.paused_until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
			: ''
	);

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
	const retry = () => act('POST', '/api/subtitles/batch/retry', { keys: [] });
	const skipped = $derived(items.filter((it) => it.status === 'skipped').length);
	// The kind's steps (#157, storyboard 10e), counted from the items.
	const checked = $derived(items.filter((it) => it.ai_score >= 0).length);
	const ai = $derived(data?.batch.mode === 'ai_checks' || items.some((it) => it.ai_score >= 0));
	const steps = $derived.by<JobStep[]>(() => {
		const st = data?.batch.state;
		const going = st === 'running' || st === 'paused';
		const found = doneCount - skipped;
		const s: JobStep[] = [
			{ label: 'Search', note: going ? `${doneCount} of ${items.length}${st === 'paused' ? ' · paused' : ''}` : `${found} found${skipped ? ` · ${skipped} not found` : ''}`, state: going ? 'running' : 'done' },
			{ label: 'Download & re-time', note: `${found} re-timed`, state: going ? 'running' : 'done' }
		];
		if (ai) s.push({ label: '✦ Check & fix · score', note: `${checked} scored`, state: going ? 'running' : 'done' });
		s.push({ label: 'Write / Review', note: going ? 'waiting' : `${written} to Plex · ${waiting} in review`, state: going ? 'waiting' : 'done' });
		return s;
	});
	// A row opens the item's subtitle studio (on its draft, if any), as a link would: its
	// Back returns here. Ctrl/⌘ or Shift opens it in a new tab.
	const studioOf = (it: SubtitleBatchItem) => (it.draft_id ? editorHref(it.rating_key, it.lang, it.draft_id) : subtitlesHref(it.rating_key, it.lang));
	function openStudio(e: MouseEvent, it: SubtitleBatchItem) {
		if ((e.target as Element).closest('a, button, input, label')) return;
		if (e.ctrlKey || e.metaKey || e.shiftKey) window.open(studioOf(it), '_blank', 'noopener');
		else goto(studioOf(it));
	}
	// Each row's search results, opened under it (#174, storyboard 13b).
	let opened = $state(new Set<string>());
	function toggle(key: string) {
		const o = new Set(opened);
		if (!o.delete(key)) o.add(key);
		opened = o;
	}
	// Search by hand (storyboard 13c): the item's Subtitles tab with the search box open.
	const byHand = (it: SubtitleBatchItem) => subtitlesHref(it.rating_key, it.lang, { find: 'hand' });
	const label = (it: SubtitleBatchItem) =>
		it.type === 'episode' ? `${it.show_title} ${episodeCode(it)} ${it.title}` : `${it.title}${it.year ? ` (${it.year})` : ''}`;
	const badge: Record<SubtitleBatchItem['status'], string> = {
		pending: 'bg-paper text-ink',
		ready: 'bg-wait',
		poor: 'bg-sun',
		skipped: 'bg-paper text-ink',
		kept: 'bg-grass',
		written: 'bg-grass'
	};
</script>

<svelte:head><title>Find subtitles · Metadatarr</title></svelte:head>

<Screen title="Find subtitles" back={{ href: '/jobs', label: 'Jobs' }} sub={items.length ? `${items.length} item${items.length === 1 ? '' : 's'}` : ''} wide>
<p class="mt-2 max-w-2xl text-muted">
	{#if fromPlex}
		For each movie or episode without a subtitle, or whose subtitle is out of sync, Plex downloads its best search results
		(up to 3). One in sync as it is stays in Plex ("Kept in Plex"); any other is deleted again and its aligned version kept as a
		studio draft that waits for you in Review.
	{:else}
		For each movie or episode without a subtitle, or whose subtitle is out of sync, the best OpenSubtitles.com candidates
		(up to 3) are downloaded, aligned with the reference track and their sync measured; the best is kept as a studio draft.
		{#if data?.batch.mode !== 'ai_checks'}Nothing is written to Plex until you validate it in Review.{/if}
	{/if}
	{#if data?.batch.mode === 'ai_checks'}
		<b class="text-ink">Good matches written to Plex:</b> each best file is checked by AI; one scoring {checksMin.value} or more is written to Plex with no review
		("Written by AI checks"), one for another film or episode is dropped and the next result tried, the rest waits for you in Review.
	{/if}
</p>

{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}

{#if !data}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !data.batch.state}
	<p class="mt-6 card-sticker p-6 text-center">
		No run yet: tick items in the <a href="/library?view=subtitles" class="underline">Library</a>, then <b>Get subtitles</b>.
	</p>
{:else}
	<JobSteps {steps} />
	<div class="mt-6 flex flex-wrap items-center gap-2 text-sm">
		<span aria-live="polite">
			{#if data.batch.state === 'running'}Preparing {doneCount} / {items.length}…
			{:else if data.batch.state === 'paused'}<strong>Paused: quota resets at {resetAt}</strong> ({doneCount} / {items.length} prepared)
			{:else}Done: {items.length} item{items.length === 1 ? '' : 's'}{/if}
			· {written} written to Plex · {waiting} waiting in Review · {skipped} skipped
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
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={busy} onclick={retry}
					title={fromPlex ? "Searches Plex again for the skipped rows" : "Searches OpenSubtitles.com again for the skipped rows (searching uses no download)"}>Retry skipped ({skipped})</button>
			{/if}
			{#if waiting}<a href="/review" class="btn-sticker px-3 py-1 font-semibold">Review the {waiting} waiting</a>{/if}
		</span>
	</div>

	<ul class="mt-4 space-y-2">
		{#each items as it (it.rating_key)}
			<!-- The title link is the keyboard way in; the row click only widens it for the mouse. -->
			<li class="card-sticker p-2 text-sm">
				<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
				<div class="flex cursor-pointer flex-wrap items-center gap-3 hover:bg-subtle sm:flex-nowrap" onclick={(e) => openStudio(e, it)}>
				<img src="/api/items/{it.rating_key}/image/poster?w=80" alt="" loading="lazy" width="40" height="60"
					class="h-15 w-10 rounded border border-line object-cover" onerror={(e) => ((e.currentTarget as HTMLElement).style.visibility = 'hidden')} />
				<div class="min-w-0 flex-1">
					<a href={studioOf(it)} class="font-semibold hover:underline">{label(it)}</a>
					{#if it.step}<span class="block text-xs text-muted" aria-live="polite">Now: {it.step}…</span>{/if}
					{#if it.release}<span class="block truncate text-xs text-muted" title={it.release}>{it.release}{fromPlex ? '' : ' · OpenSubtitles.com'}</span>{/if}
					{#if it.reason}<span class="block text-xs text-muted">{it.reason}</span>{/if}
					{#if it.ai_score >= 0 && it.status !== 'written'}<span class="block text-xs text-muted">AI checks {it.ai_score} (below {checksMin.value}, waits for you){it.ai_reason ? `: ${it.ai_reason}` : ''}</span>
					{:else if it.ai_reason && it.status !== 'written'}<span class="block text-xs text-muted">{it.ai_reason}</span>{/if}
					{#if it.result_count || it.searched}
						<span class="mt-0.5 flex flex-wrap gap-x-3 text-xs">
							{#if it.result_count}
								<button type="button" class="text-link underline" aria-expanded={opened.has(it.rating_key)} onclick={() => toggle(it.rating_key)}>
									Search results ({it.result_count}) · {it.tried} tried {opened.has(it.rating_key) ? '▾' : '▸'}
								</button>
							{/if}
							{#if it.searched}<span class="text-muted">{it.searched}</span>{/if}
						</span>
					{/if}
				</div>
				{#if it.status === 'skipped' || it.status === 'poor'}
					<a href={byHand(it)} class="btn-sticker whitespace-nowrap px-2 py-0.5 text-xs font-semibold" title="Opens the item's Subtitles tab with a search box: type the words to search on OpenSubtitles.com">Search by hand…</a>
				{/if}
				<span class="badge-sticker whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-semibold {it.saved_at ? 'bg-grass' : badge[it.status]}">
					{#if it.status === 'written'}✓ Written by AI checks · {it.ai_score}
					{:else if it.saved_at}✓ Written to Plex
					{:else if it.status === 'kept'}✓ Kept in Plex · {it.score} %
					{:else if waits(it)}Waiting in Review · {it.score} %
					{:else}{it.status === 'pending' ? (it.step ? 'Working…' : 'Waiting') : it.status === 'skipped' ? 'Skipped' : `${it.score} %`}{/if}
				</span>
				</div>
				{#if opened.has(it.rating_key)}<BatchResults item={it} />{/if}
			</li>
		{/each}
	</ul>
{/if}
</Screen>
