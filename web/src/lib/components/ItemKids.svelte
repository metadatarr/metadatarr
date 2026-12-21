<script lang="ts">
	import { episodeCode, type ItemDetail, type ListItem } from '#lib/api.ts';
	import { catalog } from '#lib/catalog.svelte.ts';
	import { checksMin } from '#lib/checksMin.svelte.ts';
	import ImportSubtitleFiles from '#lib/components/ImportSubtitleFiles.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { imageStatus, subStatus, textStatus } from '#lib/library.ts';

	// The seasons of a show or the episodes of a season, each with what it lacks.
	let { item }: { item: ItemDetail } = $props();

	const kids = $derived(item.seasons ?? item.episodes ?? []);
	const subs = $derived(new Map(catalog.entries.map((e) => [e.item.rating_key, e.subs])));
	function lacks(k: ListItem) {
		const sub = subStatus(subs.get(k.rating_key) ?? [], checksMin.value);
		return [...(sub ? [sub] : []), ...imageStatus(k), ...textStatus(k, item.target_language)];
	}
	let importing = $state(false);
	const missing = $derived(item.missing_episodes ?? []);
	const gone = (n: number) => `${n} aired episode${n > 1 ? 's' : ''} missing from Plex`;
</script>

<div class="mb-3 flex flex-wrap items-center gap-2">
	<p class="flex-1">{kids.length} {item.seasons ? 'season' : 'episode'}{kids.length === 1 ? '' : 's'}{#if item.missing_count}, <span class="text-warn">{gone(item.missing_count)}</span>{/if}</p>
	<button type="button" class="btn" title="Match your own subtitle files to the episodes and add them to Plex" onclick={() => (importing = true)}><Icon name="upload" size={16} />Import subtitle files…</button>
</div>
{#if kids.length}
	<ul class="panel divide-y divide-line overflow-hidden">
		{#each kids as k (k.rating_key)}
			<li>
				<a href="/items/{k.rating_key}" class="flex min-h-12 flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2 hover:bg-subtle">
					{#if k.type === 'episode'}<span class="w-16 font-mono text-sm text-muted">{episodeCode(k)}</span>{/if}
					<span class="min-w-0 flex-1 basis-36 font-semibold">{k.title || `Season ${k.season_index}`}</span>
					{#if k.missing_episodes}<span class="text-sm text-warn">{k.missing_episodes} not in Plex</span>{/if}
					<span class="flex flex-wrap gap-1.5">{#each lacks(k) as c (c.label)}<StatusChip tone={c.tone} label={c.label} />{/each}</span>
					<span class="ml-auto w-12 text-right font-mono text-sm text-muted">{k.score === null ? '–' : `${Math.round(k.score)} %`}</span>
				</a>
			</li>
		{/each}
	</ul>
{:else}<p class="text-muted">None was read from Plex yet.</p>{/if}

{#if missing.length}
	<h3 class="mt-6 text-lg">Not in Plex</h3>
	<p class="text-sm text-muted">TMDB says they have aired.</p>
	<ul class="panel mt-2 divide-y divide-line">
		{#each missing as m (m.number)}
			<li class="flex flex-wrap items-center gap-3 px-4 py-2.5">
				<span class="w-16 font-mono text-sm text-muted">{episodeCode({ season_index: m.season, episode_index: m.number })}</span>
				<span class="min-w-0 flex-1">{m.title || 'No title on TMDB'}</span><span class="text-sm text-muted">{m.air_date}</span>
			</li>
		{/each}
	</ul>
{/if}
{#if importing}<ImportSubtitleFiles scopeKey={item.rating_key} scopeTitle={item.title} onclose={() => (importing = false)} />{/if}
