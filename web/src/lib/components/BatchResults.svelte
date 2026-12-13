<script lang="ts">
	import { api, subtitlesHref, type SubtitleBatchItem, type SubtitleBatchResult } from '#lib/api.ts';

	// A Find subtitles row's search results, opened under it (#174, storyboard 13b):
	// every result the job got and what happened to it. "Try this one" opens the
	// item's Subtitles tab, which downloads it into a draft (nothing goes to Plex here).
	let { item }: { item: SubtitleBatchItem } = $props();

	let results = $state<SubtitleBatchResult[] | null>(null);
	let error = $state<string | null>(null);
	let filter = $state<'all' | 'tried' | string>('all');
	let all = $state(false);

	$effect(() => {
		const key = item.rating_key;
		void item.result_count; // reload when the row moves on
		void item.status;
		api<{ results: SubtitleBatchResult[] }>('GET', `/api/subtitles/batch/items/${key}/results`)
			.then((r) => ((results = r.results), (error = null)))
			.catch((e) => (error = (e as Error).message));
	});

	// "names another show (The Pitt)" -> "another show"
	const kind = (r: SubtitleBatchResult) => (r.why?.startsWith('names another ') ? r.why.slice(6).replace(/ \(.*$/, '').replace(/ \d+$/, '') : '');
	const kinds = $derived([...new Set((results ?? []).filter((r) => r.outcome === 'not_tried' && kind(r)).map(kind))]);
	const tried = $derived((results ?? []).filter((r) => r.outcome !== 'not_tried'));
	const shown = $derived(
		(results ?? []).filter((r) => filter === 'all' || (filter === 'tried' ? r.outcome !== 'not_tried' : r.outcome === 'not_tried' && kind(r) === filter))
	);
	const visible = $derived(all ? shown : shown.slice(0, 8));

	const label: Record<SubtitleBatchResult['outcome'], string> = {
		not_tried: 'Not tried',
		failed: 'Failed',
		tried: 'Tried',
		rejected: 'Rejected by AI',
		best: 'Best',
		kept: 'Kept in Plex',
		written: 'Written to Plex'
	};
	const tone: Record<SubtitleBatchResult['outcome'], string> = {
		not_tried: 'bg-paper text-ink',
		failed: 'bg-cherry/30 text-ink',
		tried: 'bg-cherry/30 text-ink',
		rejected: 'bg-cherry/30 text-ink',
		best: 'bg-grass',
		kept: 'bg-grass',
		written: 'bg-grass'
	};
	const tryHref = (r: SubtitleBatchResult) => subtitlesHref(item.rating_key, item.lang, undefined, { try: `${r.source}:${r.id}` });
</script>

<div class="mt-2 border-t-2 border-dashed border-line/30 pt-2">
	{#if error}<p class="text-danger" role="alert">{error}</p>
	{:else if !results}<p class="text-muted">Loading the results…</p>
	{:else if !results.length}<p class="text-muted">No search result{item.searched ? ` (${item.searched})` : ''}.</p>
	{:else}
		<div class="flex flex-wrap gap-2 text-xs" role="group" aria-label="Show results">
			<button type="button" class="badge-sticker rounded-full px-2 py-0.5 {filter === 'all' ? 'bg-sun font-semibold text-on-fill' : 'bg-card'}" aria-pressed={filter === 'all'} onclick={() => (filter = 'all')}>All {results.length}</button>
			<button type="button" class="badge-sticker rounded-full px-2 py-0.5 {filter === 'tried' ? 'bg-sun font-semibold text-on-fill' : 'bg-card'}" aria-pressed={filter === 'tried'} onclick={() => (filter = 'tried')}>Tried {tried.length}</button>
			{#each kinds as k (k)}
				<button type="button" class="badge-sticker rounded-full px-2 py-0.5 {filter === k ? 'bg-sun font-semibold text-on-fill' : 'bg-card'}" aria-pressed={filter === k} onclick={() => (filter = k)}>
					Not tried: {k} {results.filter((r) => r.outcome === 'not_tried' && kind(r) === k).length}
				</button>
			{/each}
		</div>
		<div class="mt-2 overflow-x-auto">
			<table class="w-full text-left text-xs">
				<thead class="text-muted"><tr><th class="py-1 pr-2">Release</th><th class="pr-2">Source</th><th class="pr-2">What happened</th><th class="pr-2">Why</th><th></th></tr></thead>
				<tbody>
					{#each visible as r (r.source + r.id)}
						<tr class="border-t border-line/20">
							<td class="max-w-[24rem] truncate py-1 pr-2 font-mono" title={r.release}>{r.release || '—'}</td>
							<td class="pr-2 whitespace-nowrap">{r.source === 'plex' ? 'Plex' : 'OpenSubtitles.com'}</td>
							<td class="pr-2"><span class="badge-sticker whitespace-nowrap rounded-full px-2 py-0.5 font-semibold {tone[r.outcome]}">{label[r.outcome]}{r.score && r.outcome !== 'not_tried' && r.outcome !== 'failed' ? ` · ${r.score} %` : ''}</span></td>
							<td class="pr-2 text-muted">{r.why ?? ''}</td>
							<td class="text-right"><a href={tryHref(r)} class="btn-sticker inline-block whitespace-nowrap px-2 py-0.5" title="Opens the item's Subtitles tab and downloads this result into a draft there">Try this one</a></td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		{#if shown.length > visible.length}
			<p class="mt-1 text-xs text-muted">Showing {visible.length} of {shown.length} · <button type="button" class="underline" onclick={() => (all = true)}>Show all</button></p>
		{/if}
		<p class="mt-1 text-xs text-muted">Trying one downloads it in the item's Subtitles tab (one OpenSubtitles.com download from the daily quota); nothing goes to Plex from this list.</p>
	{/if}
</div>
