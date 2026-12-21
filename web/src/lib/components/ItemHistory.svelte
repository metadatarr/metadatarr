<script lang="ts">
	import { api, usd, type HistoryEvent, type ItemDetail } from '#lib/api.ts';
	import { langName } from '#lib/flags.ts';

	// What Metadatarr did for the item, newest first.
	let { item }: { item: ItemDetail } = $props();

	let events = $state.raw<HistoryEvent[] | null>(null);
	let error = $state('');
	$effect(() => {
		api<{ events: HistoryEvent[] }>('GET', `/api/items/${item.rating_key}/history`).then((r) => (events = r.events)).catch((e) => (error = (e as Error).message));
	});
	const when = (iso: string) => new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
</script>

<div class="max-w-[62rem]">
	{#if error}<p class="text-danger" role="alert">{error}</p>
	{:else if !events}<p class="text-muted">Loading…</p>
	{:else if !events.length}
		<p class="font-semibold">Nothing yet</p>
		<p class="text-muted">Subtitles, texts and logos made here are listed once there are some.</p>
	{:else}
		<ol class="panel divide-y divide-line">
			{#each events as e, i (i)}
				<li class="flex flex-wrap items-baseline gap-x-4 gap-y-0.5 px-4 py-2.5">
					<time datetime={e.at} class="w-44 text-sm text-muted">{when(e.at)}</time>
					<span class="min-w-0 flex-1 basis-60 [overflow-wrap:anywhere]">{e.text}{#if e.lang}<span class="text-muted">{` · ${langName(e.lang)}`}</span>{/if}</span>
					{#if e.cost}<span class="font-mono text-sm text-muted">{usd(e.cost)}</span>{/if}
					{#if e.href}<a href={e.href} class="text-link underline underline-offset-2">Open the job</a>{/if}
				</li>
			{/each}
		</ol>
	{/if}
	<p class="mt-3 text-sm text-muted">Changes made in Plex itself are not listed, nor drafts that were deleted.</p>
</div>
