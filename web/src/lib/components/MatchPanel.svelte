<script lang="ts">
	import { api, tmdbImage, type Candidate, type ItemView } from '#lib/api.ts';

	let { item, onchange }: { item: ItemView; onchange: (updated: ItemView) => void } = $props();

	// The search box starts with the item's title and year (snapshot at open).
	// svelte-ignore state_referenced_locally
	let query = $state(item.title);
	// svelte-ignore state_referenced_locally
	let year = $state(item.year ? String(item.year) : '');
	// svelte-ignore state_referenced_locally
	let results = $state<Candidate[]>(item.link.candidates ?? []);
	let searching = $state(false);
	let busy = $state<number | 'clear' | null>(null);
	let error = $state<string | null>(null);

	async function search(e?: Event) {
		e?.preventDefault();
		searching = true;
		error = null;
		try {
			const qs = new URLSearchParams({ q: query, year });
			results = (
				await api<{ results: Candidate[] }>('GET', `/api/items/${item.rating_key}/tmdb/search?${qs}`)
			).results;
		} catch (err) {
			error = (err as Error).message;
		} finally {
			searching = false;
		}
	}

	async function choose(id: number) {
		busy = id;
		error = null;
		try {
			const res = await api<{ item: ItemView }>('PUT', `/api/items/${item.rating_key}/tmdb`, {
				tmdb_id: id
			});
			onchange(res.item);
		} catch (err) {
			error = (err as Error).message;
		} finally {
			busy = null;
		}
	}

	async function clear() {
		busy = 'clear';
		error = null;
		try {
			const res = await api<{ item: ItemView }>('DELETE', `/api/items/${item.rating_key}/tmdb`);
			onchange(res.item);
		} catch (err) {
			error = (err as Error).message;
		} finally {
			busy = null;
		}
	}
</script>

<div class="rounded-lg bg-slate-900 p-4">
	<form class="flex flex-wrap gap-2" onsubmit={search}>
		<input bind:value={query} aria-label="Search TMDB"
			class="min-w-48 flex-1 rounded-lg border border-slate-700 bg-slate-950 px-3 py-1.5 text-sm" />
		<input bind:value={year} aria-label="Year" placeholder="Year" inputmode="numeric"
			class="w-20 rounded-lg border border-slate-700 bg-slate-950 px-3 py-1.5 text-sm" />
		<button class="rounded-lg border border-slate-700 px-3 py-1.5 text-sm hover:bg-slate-800 disabled:opacity-50"
			disabled={searching || !query.trim()}>{searching ? 'Searching…' : 'Search TMDB'}</button>
		{#if item.link.status === 'linked' && item.link.source === 'manual'}
			<button type="button" class="rounded-lg px-3 py-1.5 text-sm text-rose-400 hover:bg-slate-800"
				onclick={clear} disabled={busy !== null}>Reset to automatic</button>
		{/if}
	</form>

	{#if error}
		<p class="mt-3 text-sm text-rose-400">{error}</p>
	{/if}

	{#if results.length === 0}
		<p class="mt-3 text-sm text-slate-400">No candidates. Try another title or remove the year.</p>
	{:else}
		<ul class="mt-3 space-y-2">
			{#each results as r (r.id)}
				<li class="flex items-center gap-3">
					{#if r.poster_path}
						<img src={tmdbImage(r.poster_path)} alt="" loading="lazy" class="h-14 w-10 rounded object-cover" />
					{:else}
						<div class="h-14 w-10 rounded bg-slate-800"></div>
					{/if}
					<div class="min-w-0 flex-1 text-sm">
						<div class="truncate font-medium">{r.title} {r.year ? `(${r.year})` : ''}</div>
						{#if r.original_title && r.original_title !== r.title}
							<div class="truncate text-xs text-slate-400">{r.original_title}</div>
						{/if}
						<div class="text-xs text-slate-500">TMDB {r.id}</div>
					</div>
					<button class="shrink-0 rounded-lg bg-amber-500 px-3 py-1 text-sm font-semibold text-slate-950 hover:bg-amber-400 disabled:opacity-50"
						disabled={busy !== null} onclick={() => choose(r.id)}>
						{busy === r.id ? 'Linking…' : 'Link'}
					</button>
				</li>
			{/each}
		</ul>
	{/if}
</div>
