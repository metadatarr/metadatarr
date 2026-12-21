<script lang="ts">
	import { page } from '$app/state';
	import { api, tmdbImage, type Candidate, type ItemDetail } from '#lib/api.ts';
	import { catalog, loadCatalog } from '#lib/catalog.svelte.ts';
	import Icon from '#lib/components/Icon.svelte';
	import Screen from '#lib/components/Screen.svelte';
	import { langName } from '#lib/flags.ts';
	import { fullTitle, isVideo, matchHref, nounOf, plexImage } from '#lib/item.ts';
	import { close, replace, trailAt } from '#lib/nav.svelte.ts';
	import { keepTick } from '#lib/review.ts';

	// Which film, show or collection of TMDB an item is. Only Metadatarr keeps
	// the answer: nothing is written to Plex.
	const key = $derived(page.params.key ?? '');
	let item = $state.raw<ItemDetail | null>(null);
	let file = $state.raw<{ files: string[]; duration_ms: number } | null>(null);
	let query = $state('');
	let year = $state('');
	let results = $state.raw<Candidate[]>([]);
	let picked = $state(0);
	let searching = $state(false);
	let saving = $state(false);
	let error = $state('');

	const fold = (s: string) => s.normalize('NFD').replace(/[^\p{L}\p{N}]+/gu, '').toLowerCase();
	const linked = $derived(item?.link.status === 'linked' ? item.link.id : undefined);
	function fit(c: Candidate): { text: string; good: boolean } {
		if (!item) return { text: '', good: false };
		const title = [c.title, c.original_title].some((t) => t && [item!.title, item!.original_title].some((x) => x && fold(x) === fold(t)));
		const same = !!item.year && c.year === item.year;
		if (title && (same || !item.year)) return { text: same ? 'Same title and year' : 'Same title', good: true };
		if (title) return { text: c.year ? 'Another year' : 'Same title, no year on TMDB', good: false };
		return { text: same ? 'Same year, another title' : 'Another title and year', good: false };
	}
	function show(list: Candidate[]) {
		results = list;
		picked = (list.find((c) => c.id === linked) ?? list.find((c) => fit(c).good) ?? list[0])?.id ?? 0;
	}
	async function load(k: string) {
		item = file = null;
		results = [];
		error = '';
		try {
			const got = (await api<{ item: ItemDetail }>('GET', `/api/items/${k}`)).item;
			if (k !== key) return;
			item = got;
			query = got.title;
			year = got.year ? String(got.year) : '';
			if (isVideo(got)) api<NonNullable<typeof file>>('GET', `/api/items/${k}/file`).then((f) => k === key && (file = f)).catch(() => {}); // only the file name is lost
			if (got.link.candidates?.length) show(got.link.candidates);
			else await search();
		} catch (e) {
			if (k === key) error = (e as Error).message;
		}
	}
	$effect(() => {
		load(key);
	});
	async function search(e?: SubmitEvent) {
		e?.preventDefault();
		const k = key;
		searching = true;
		error = '';
		try {
			const r = await api<{ results: Candidate[] }>('GET', `/api/items/${k}/tmdb/search?${new URLSearchParams({ q: query, year })}`);
			if (k === key) show(r.results);
		} catch (err) {
			error = (err as Error).message;
		} finally {
			searching = false;
		}
	}

	const batch = $derived(Number(page.url.searchParams.get('batch'))); // opened from "Many items at once"
	const trail = $derived(batch ? null : trailAt(key));
	const itemHref = $derived(`/items/${key}`);
	const walk = (k: string) => replace(matchHref(k));
	// In a list to match, the next one comes by itself.
	const inList = $derived(!!trail && linked === undefined);
	function done(list: boolean) {
		if (batch) return close('/review/batch', '/review/batch');
		if (list && trail?.next) walk(trail.next);
		else close(itemHref, itemHref, '/library');
	}
	async function save(method: 'PUT' | 'DELETE') {
		const list = inList;
		saving = true;
		error = '';
		try {
			await api(method, `/api/items/${key}/tmdb`, method === 'PUT' ? { tmdb_id: picked } : undefined);
			if (batch) {
				await api('PUT', `/api/bulk/items/${key}`, { id: batch });
				keepTick(batch, key, true);
			}
			if (catalog.loaded) loadCatalog().catch(() => {});
			done(list);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			saving = false;
		}
	}
	const length = $derived(file?.duration_ms ? `${Math.floor(file.duration_ms / 3_600_000) ? `${Math.floor(file.duration_ms / 3_600_000)} h ` : ''}${Math.round(file.duration_ms / 60_000) % 60} min` : '');
</script>

<svelte:head><title>Match to TMDB · {item ? fullTitle(item) : ''} · Metadatarr</title></svelte:head>

{#snippet walkers()}
	{#if trail}
		<button type="button" class="btn" disabled={!trail.prev} onclick={() => walk(trail.prev!)}>Previous</button>
		<button type="button" class="btn" disabled={!trail.next} onclick={() => walk(trail.next!)}>Next</button>
	{/if}
{/snippet}

<Screen title="Match to TMDB" sub={trail ? `${trail.at} of ${trail.total.toLocaleString()}` : ''} listed={item ? fullTitle(item) : 'Match to TMDB'} wide back={{ href: itemHref, label: item?.title ?? 'the item' }} actions={trail ? walkers : undefined}>
	<div class="mx-auto max-w-[61rem]">
		{#if error}<p class="mb-3 rounded-lg bg-danger-soft px-3 py-2 text-danger" role="alert">{error}</p>{/if}
		{#if !item}{#if !error}<p class="text-muted">Loading…</p>{/if}
		{:else}
			<section class="panel flex items-center gap-4 p-4" aria-label="In your library">
				<span class="block aspect-[2/3] w-[52px] shrink-0 overflow-hidden rounded bg-subtle">{#if item.has_poster}<img src={plexImage(item, 'poster', 200)} alt="" class="size-full object-cover" />{/if}</span>
				<div class="min-w-0"><p class="text-sm text-muted">In your library</p><p class="text-xl font-semibold">{item.title}</p>
					<p class="text-sm [overflow-wrap:anywhere] text-muted">{[item.year || '', length, file?.files[0] ?? item.library_title].filter(Boolean).join(' · ')}</p></div>
			</section>
			<h2 class="mt-5 text-xl">Which {nounOf(item)} is it?</h2>
			<p class="text-muted">Once we know, we can find its logo, images and {item.target_language ? langName(item.target_language) : 'translated'} text. Nothing changes in Plex.</p>
			<form class="mt-3 flex flex-wrap gap-2" onsubmit={search}>
				<span class="relative min-w-0 flex-1 basis-60 max-md:basis-full"><Icon name="search" size={16} class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" />
					<input class="field w-full pl-9" aria-label="Title" type="search" bind:value={query} /></span>
				<input class="field w-20 max-md:flex-1" aria-label="Year" placeholder="Year" inputmode="numeric" bind:value={year} />
				<button type="submit" class="btn" disabled={searching || !query.trim()}>{searching ? 'Searching…' : 'Search'}</button>
			</form>
			{#if results.length}
				<fieldset class="panel mt-4 divide-y divide-line overflow-hidden">
					<legend class="sr-only">Results</legend>
					{#each results as r (r.id)}
						{@const f = fit(r)}
						<label class="flex cursor-pointer flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3 {picked === r.id ? 'bg-select' : 'hover:bg-subtle'}">
							<input type="radio" name="match" value={r.id} bind:group={picked} />
							<span class="block aspect-[2/3] w-[60px] shrink-0 overflow-hidden rounded bg-subtle">{#if r.poster_path}<img src={tmdbImage(r.poster_path, 'w185')} alt="" loading="lazy" class="size-full object-cover" />{/if}</span>
							<span class="min-w-0 flex-1 basis-40">
								<span class="block text-lg font-semibold">{r.title} {#if r.year}<span class="font-normal text-muted">{r.year}</span>{/if}</span>
								{#if r.original_title && r.original_title !== r.title}<span class="block text-sm text-muted">{r.original_title}</span>{/if}
								{#if r.overview}<span class="line-clamp-2 text-sm text-muted">{r.overview}</span>{/if}
								<a href="https://www.themoviedb.org/{item.type === 'show' ? 'tv' : item.type}/{r.id}" target="_blank" rel="noopener" class="text-sm text-link underline underline-offset-2">See it on TMDB<span class="sr-only">: {r.title}</span></a>
							</span>
							<span class="text-sm {f.good ? 'text-ok' : 'text-muted'} max-md:w-full max-md:pl-[31px] md:w-44">{r.id === linked ? 'Matched now' : f.text}</span>
						</label>
					{/each}
				</fieldset>
			{:else if !searching}<p class="panel mt-4 p-4 text-muted">Nothing found. Try another title, or leave the year out.</p>{/if}
			<div class="mt-4 flex flex-wrap gap-2 max-md:*:flex-1">
				<button type="button" class="btn btn-main" disabled={saving || !picked || picked === linked} onclick={() => save('PUT')}>{saving ? 'Saving…' : 'This is the one'}</button>
				<button type="button" class="btn" onclick={() => done(inList)}>{linked === undefined ? 'None of these, skip it' : 'Keep it as it is'}</button>
				{#if linked !== undefined && item.link.source === 'manual'}<button type="button" class="btn" disabled={saving} onclick={() => save('DELETE')}>Go back to the automatic match</button>{/if}
			</div>
		{/if}
	</div>
</Screen>
