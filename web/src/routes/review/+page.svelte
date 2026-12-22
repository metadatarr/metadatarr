<script lang="ts">
	import { MediaQuery } from 'svelte/reactivity';
	import { page } from '$app/state';
	import { api, episodeCode, type BulkJob, type SubtitleBatch, type SubtitleBatchItem, type SubtitleOverviewRow } from '#lib/api.ts';
	import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';
	import DraftReview from '#lib/components/DraftReview.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Screen from '#lib/components/Screen.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import Thumb from '#lib/components/Thumb.svelte';
	import { close, replace } from '#lib/nav.svelte.ts';
	import { batchName, countOf } from '#lib/review.ts';

	// Everything that waits for the user's yes, in one list (#257): subtitles, and
	// the batch of images, texts or matches. Nothing is in Plex before that.
	loadChecksMin();
	let waiting = $state.raw<SubtitleOverviewRow[]>([]);
	let found = $state.raw(new Map<string, SubtitleBatchItem>());
	let batch = $state.raw<BulkJob | null>(null);
	let loading = $state(true);
	let error = $state('');
	let said = $state('');

	async function load() {
		try {
			const [subs, search, bulk] = await Promise.all([
				api<{ items: SubtitleOverviewRow[] }>('GET', '/api/subtitles'),
				api<SubtitleBatch>('GET', '/api/subtitles/batch'),
				api<{ job: BulkJob | null }>('GET', '/api/bulk')
			]);
			waiting = subs.items.filter((r) => r.state === 'ready' && r.work?.draft_id).toSorted((a, b) => (a.work!.created_at ?? '').localeCompare(b.work!.created_at ?? ''));
			found = new Map(search.batch.items.filter((x) => x.draft_id).map((x) => [x.draft_id, x]));
			batch = bulk.job?.state === 'ready' ? bulk.job : null;
		} catch (e) {
			error = (e as Error).message;
		} finally {
			loading = false;
		}
	}
	load();

	// On a phone the list and a result are two screens; beside each other otherwise.
	const phone = new MediaQuery('max-width: 767px');
	const asked = $derived(page.url.searchParams.get('draft'));
	const row = $derived(waiting.find((r) => r.work!.draft_id === asked) ?? (phone.current ? undefined : waiting[0]));
	const hrefOf = (r: SubtitleOverviewRow) => `/review?draft=${encodeURIComponent(r.work!.draft_id!)}`;
	const total = $derived(waiting.length + (batch ? 1 : 0));
	const changes = $derived(batch?.items.filter((x) => x.status === 'ready').length ?? 0);

	const nameOf = (r: SubtitleOverviewRow) => r.show_title || r.title;
	const placeOf = (r: SubtitleOverviewRow) => (r.show_title ? `${episodeCode(r)} · ${r.title}` : r.year ? String(r.year) : '');
	const kindOf = (r: SubtitleOverviewRow) => (r.work!.kind === 'ai' ? 'AI translation' : 'Found file');
	function chipOf(r: SubtitleOverviewRow) {
		const w = r.work!;
		if (w.ai_score >= 0) return { tone: w.ai_score >= checksMin.value ? ('ok' as const) : ('warn' as const), label: `Score ${w.ai_score}` };
		return w.score >= 0 ? { tone: 'neutral' as const, label: `Sync ${w.score} %` } : { tone: 'neutral' as const, label: 'Not scored' };
	}

	// The next result takes the place of the one that is done.
	function done(r: SubtitleOverviewRow, what: 'written' | 'rejected') {
		const i = waiting.indexOf(r);
		waiting = waiting.filter((x) => x !== r);
		said = `${nameOf(r)}${r.show_title ? ` ${episodeCode(r)}` : ''}: ${what === 'written' ? 'written to Plex' : 'rejected'}.`;
		const next = waiting[Math.min(i, waiting.length - 1)];
		if (next) replace(hrefOf(next));
		else if (phone.current) close('/review', '/review');
		else replace('/review');
	}
</script>

<svelte:head><title>Review · Metadatarr</title></svelte:head>

{#snippet list()}
	<nav aria-label="Waiting for you" class="md:w-[300px] md:shrink-0 md:overflow-y-auto md:border-r md:border-line">
		<p class="border-b border-line px-3 py-2.5 text-sm text-muted max-md:hidden" role="status">{said || `${total} waiting · oldest first`}</p>
		<ul class="divide-y divide-line border-b border-line">
			{#each waiting as r (r.work!.draft_id)}
				{@const chip = chipOf(r)}
				<li><a href={hrefOf(r)} aria-current={r === row ? 'true' : undefined} onclick={(e) => {
					said = '';
					if (phone.current || e.ctrlKey || e.metaKey || e.shiftKey) return;
					e.preventDefault();
					replace(hrefOf(r));
				}} class="flex items-center gap-3 px-3 py-3 max-md:px-4 {r === row ? 'bg-select' : 'hover:bg-subtle'}">
					<Thumb src="/api/items/{r.show_key || r.rating_key}/image/poster?w=100" class="h-[50px] w-[34px] self-start rounded" />
					<span class="min-w-0 flex-1"><b class="block truncate font-semibold">{nameOf(r)}</b>
						<span class="block truncate text-sm text-muted">{[placeOf(r), kindOf(r)].filter(Boolean).join(' · ')}</span>
						<StatusChip {...chip} /></span>
					<Icon name="right" size={16} class="text-muted md:hidden" />
				</a></li>
			{/each}
			{#if batch}
				<li><a href="/review/batch" class="flex items-center gap-3 px-3 py-3 hover:bg-subtle max-md:px-4">
					<span class="grid h-[50px] w-[34px] shrink-0 place-items-center self-start rounded bg-subtle text-muted"><Icon name={batch.action === 'ai_text' || batch.action === 'fix_texts' ? 'settings' : batch.action === 'match' ? 'search' : 'image'} size={16} /></span>
					<span class="min-w-0 flex-1"><b class="block truncate font-semibold">{batchName(batch).title}</b>
						<span class="block truncate text-sm text-muted">Many items at once</span>
						<StatusChip tone="neutral" label={countOf(changes, batchName(batch))} /></span>
					<Icon name="right" size={16} class="text-muted" />
				</a></li>
			{/if}
		</ul>
	</nav>
{/snippet}

{#if phone.current && row}
	<Screen title={nameOf(row)} sub={[row.show_title ? episodeCode(row) : row.year || '', kindOf(row), `${waiting.indexOf(row) + 1} of ${waiting.length}`].filter(Boolean).join(' · ')} flush back={{ href: '/review', label: 'Review' }}>
		{#if said}<p class="border-b border-line px-4 py-2.5 text-sm text-muted" role="status">{said}</p>{/if}
		{#key row.work!.draft_id}<DraftReview {row} found={found.get(row.work!.draft_id!)} ondone={(what) => done(row, what)} />{/key}
	</Screen>
{:else}
	<Screen title="Review" sub={total ? `${phone.current ? `${total} waiting. ` : ''}Nothing here is in Plex until you say so` : ''} flush listed="{total} waiting" side={total && !phone.current ? list : undefined}>
		{#if error}<p class="px-4 py-3 text-danger" role="alert">{error}</p>{/if}
		{#if loading}<p class="p-4 text-muted">Loading…</p>
		{:else if !total && !error}
			<div class="mx-auto max-w-md px-4 py-16 text-center">
				<Icon name="review" size={32} class="mx-auto text-muted" />
				<h2 class="mt-3 text-xl">Nothing to check</h2>
				<p class="mt-1 text-muted">{said} Subtitles and changes that need your eye before they go to Plex wait here.</p>
				<a href="/library?view=subtitles" class="btn btn-main mt-4">See the subtitles to fix</a>
			</div>
		{:else if phone.current}
			{#if said}<p class="border-b border-line px-4 py-2.5 text-sm text-muted" role="status">{said}</p>{/if}
			{@render list()}
		{:else if row}
			{#key row.work!.draft_id}<DraftReview {row} found={found.get(row.work!.draft_id!)} ondone={(what) => done(row, what)} />{/key}
		{:else}
			<p class="p-4 text-muted">No subtitle is waiting. <a href="/review/batch" class="text-link underline underline-offset-2">Open “{batchName(batch!).title}”</a></p>
		{/if}
	</Screen>
{/if}
