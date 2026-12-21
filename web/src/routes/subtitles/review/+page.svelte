<script lang="ts">
	import Screen from '#lib/components/Screen.svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import DraftReview from '#lib/components/DraftReview.svelte';
	import { langName } from '#lib/flags.ts';
	import { api, episodeCode, type BulkJob, type SubtitleBatch, type SubtitleBatchItem, type SubtitleOverviewRow } from '#lib/api.ts';

	// Review queue (#98, storyboard 01c and 01d): every draft waiting for review,
	// one at a time (DraftReview shows each). Nothing is written to Plex before Validate.
	let queue = $state<SubtitleOverviewRow[]>([]);
	let batchItems = $state<Map<string, SubtitleBatchItem>>(new Map());
	let at = $state(0);
	// The count stays put while files leave the queue (#113): "3 of 10", not "1 of 8".
	let total = $state(0);
	let applied = $state(0);
	let rejected = $state(0);
	let error = $state<string | null>(null);
	let loading = $state(true);

	const row = $derived(queue[at]);
	const lang = $derived(langName(row?.lang ?? ''));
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

	// A metadata batch waits here too: it opens its own list of changes.
	let batchReady = $state(0);
	api<{ job: BulkJob | null }>('GET', '/api/bulk')
		.then(({ job }) => (batchReady = job?.state === 'ready' ? job.items.filter((x) => x.status === 'ready').length : 0))
		.catch(() => (batchReady = 0));

	function next() {
		if (at + 1 < queue.length) at++;
		else goto('/library?view=subtitles');
	}
	// Validate and Reject take the file out of the queue.
	function drop(kept = true) {
		if (kept) applied++;
		else rejected++;
		queue = queue.filter((_, i) => i !== at);
		if (at >= queue.length) {
			if (!queue.length) goto('/library?view=subtitles');
			else at = queue.length - 1;
		}
	}

</script>

<svelte:head><title>Review · Metadatarr</title></svelte:head>

<Screen title="Review" sub={loading ? '' : queue.length ? `${queue.length + (batchReady ? 1 : 0)} to check` : 'Nothing to check'} wide>
{#if batchReady}
	<div class="mb-4 flex flex-wrap items-center gap-3 card-sticker p-4">
		<span class="flex-1">A metadata batch is ready: {batchReady} change{batchReady === 1 ? '' : 's'} to check before anything is written to Plex.</span>
		<a href="/bulk" class="btn-sticker bg-card px-3 py-1.5 text-sm">Check the changes</a>
	</div>
{/if}
<div class="flex flex-wrap items-center gap-4">
	{#if queue.length}
		<span class="font-semibold">{applied + rejected + at + 1} of {total}</span>
		<div class="flex h-3 w-40 overflow-hidden rounded-full border border-line bg-card">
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
	<p class="mt-6 card-sticker p-4">No subtitle waits for your review. <a href="/library?view=subtitles" class="underline">Back to the Library</a></p>
{:else if row}
	{#key row.work!.draft_id}
		<DraftReview ratingKey={row.rating_key} lang={row.lang} draftId={row.work!.draft_id!} seasonIndex={row.season_index}
			batchItem={batchItems.get(row.work!.draft_id!)} onvalidated={() => drop()} onrejected={() => drop(false)} onskip={next}>
			{#snippet heading({ isAI, actions })}
				<div class="mt-5 flex flex-wrap items-start justify-between gap-4">
					<div>
						<span class="text-sm text-muted">{name(row)}{isAI ? ' · from the reference track' : ''}</span>
						<h2 class="text-2xl">{isAI ? `✦ ${lang} translation by AI` : `${lang} subtitle, downloaded`}</h2>
					</div>
					{#if actions}{@render actions()}{/if}
				</div>
			{/snippet}
		</DraftReview>
	{/key}
{/if}
</Screen>
