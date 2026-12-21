<script lang="ts">
	import Dialog from '#lib/components/Dialog.svelte';
	import { seasonName, type Entry } from '#lib/library.ts';

	// "Import files…" first asks which season the files belong to.
	let { entries, show = '', onpick, onclose }: {
		entries: Entry[];
		show?: string; // the show to start on
		onpick: (key: string, title: string) => void;
		onclose: () => void;
	} = $props();

	const shows = $derived(entries.filter((e) => e.item.type === 'show').sort((a, b) => a.item.title.localeCompare(b.item.title)));
	// svelte-ignore state_referenced_locally
	let chosen = $state(show);
	let query = $state('');
	const found = $derived(shows.filter((e) => e.item.title.toLowerCase().includes(query.trim().toLowerCase())));
	const current = $derived(shows.find((e) => e.item.rating_key === chosen));
	const seasons = $derived(entries.filter((e) => e.item.type === 'season' && e.item.parent_key === chosen).sort((a, b) => (a.item.season_index ?? 0) - (b.item.season_index ?? 0)));
	const row = 'flex min-h-9 w-full items-center gap-3 rounded-md px-2 text-left hover:bg-subtle max-md:min-h-11';
</script>

{#snippet another()}<button type="button" class="btn" onclick={() => (chosen = '')}>Another show</button>{/snippet}

<Dialog foot={current ? another : undefined} title={current ? `Import files for ${current.item.title}` : 'Import subtitle files'} {onclose}>
	{#if current}
		<p class="mb-2 text-muted">Which season are the files for?</p>
		{#each seasons as s (s.item.rating_key)}
			{@const lacking = s.subs.filter((x) => x.state === 'no_reference' || x.state === 'missing').length}
			<button type="button" class={row} onclick={() => onpick(s.item.rating_key, `${current.item.title} · ${s.item.title || seasonName(s.item.season_index ?? 0)}`)}>
				<span class="flex-1">{s.item.title || seasonName(s.item.season_index ?? 0)}</span>
				<span class="text-xs text-muted">{s.subs.length} episode{s.subs.length === 1 ? '' : 's'}{lacking ? `, ${lacking} without a subtitle to use` : ''}</span>
			</button>
		{:else}<p class="text-muted">No season scanned yet.</p>{/each}
	{:else}
		<p class="mb-2 text-muted">Which show are the files for? For a film, open it and use its Subtitles tab.</p>
		<input type="search" class="field w-full" placeholder="Search a show" aria-label="Search a show" bind:value={query} />
		<div class="mt-2 max-h-80 overflow-y-auto">
			{#each found as e (e.item.rating_key)}
				<button type="button" class={row} onclick={() => (chosen = e.item.rating_key)}><span class="flex-1 truncate">{e.item.title}</span><span class="text-xs text-muted">{e.library}</span></button>
			{:else}<p class="px-2 text-muted">No show matches.</p>{/each}
		</div>
	{/if}
</Dialog>
