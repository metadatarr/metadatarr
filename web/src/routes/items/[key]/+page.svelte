<script lang="ts">
	import { page } from '$app/state';
	import { api, ApiError, scoreClass, tmdbImage, type ItemDetail, type ItemView, type TMDBImage } from '#lib/api.ts';
	import MatchPanel from '#lib/components/MatchPanel.svelte';

	const key = $derived(page.params.key ?? '');

	let item = $state<ItemDetail | null>(null);
	let error = $state<string | null>(null);
	let notFound = $state(false);
	let matching = $state(false);

	async function load(k: string) {
		error = null;
		notFound = false;
		try {
			item = (await api<{ item: ItemDetail }>('GET', `/api/items/${k}`)).item;
		} catch (e) {
			item = null;
			if (e instanceof ApiError && e.status === 404) notFound = true;
			else error = (e as Error).message;
		}
	}

	async function linked(_: ItemView) {
		matching = false;
		await load(key);
	}

	$effect(() => {
		if (key) load(key);
	});

	const norm = (s: string | undefined) => (s ?? '').toLowerCase().replace(/[^\p{L}\p{N}]+/gu, ' ').trim();
	const typeLabel: Record<string, string> = { movie: 'Movie', show: 'TV show', season: 'Season', collection: 'Collection' };
	const resultIcon = { pass: '✓', fail: '✗', na: '–' };
	const resultClass = { pass: 'text-ok', fail: 'text-danger', na: 'text-muted' };

	const target = $derived(item?.tmdb?.target ?? null);
	// TMDB side of each text field: target-language translation, else TMDB's own text.
	const textRows = $derived(
		item
			? [
					{ label: 'Title', plex: item.title, tmdb: target?.title || item.tmdb?.title || '' },
					{ label: 'Original title', plex: item.original_title, tmdb: item.tmdb?.original_title ?? '' },
					{ label: 'Summary', plex: item.summary, tmdb: target?.overview ?? '' },
					{ label: 'Tagline', plex: item.tagline, tmdb: target?.tagline ?? '' },
					{ label: 'Year', plex: item.year ? String(item.year) : '', tmdb: item.tmdb?.year ? String(item.tmdb.year) : '' }
				].filter((r) => item?.type !== 'season' || r.label === 'Title' || r.label === 'Summary')
			: []
	);

	type Art = { label: string; plexKind: 'poster' | 'background' | 'logo'; has: boolean; tmdbType: 'poster' | 'backdrop' | 'logo'; box: string };
	const artRows = $derived<Art[]>(
		item
			? ([
					{ label: 'Poster', plexKind: 'poster', has: item.has_poster, tmdbType: 'poster', box: 'aspect-[2/3] max-w-40' },
					{ label: 'Background', plexKind: 'background', has: item.has_background, tmdbType: 'backdrop', box: 'aspect-video max-w-72' },
					{ label: 'Logo', plexKind: 'logo', has: item.has_logo, tmdbType: 'logo', box: 'aspect-[5/2] max-w-72' }
				] as Art[]).filter((a) => item?.type !== 'season' || a.plexKind === 'poster')
			: []
	);

	const tmdbFirst = (t: 'poster' | 'backdrop' | 'logo'): TMDBImage | undefined => item?.tmdb?.images[t]?.[0];
	const guidLink = (g: string) => {
		const [scheme, id] = g.split('://');
		switch (scheme) {
			case 'tmdb':
				return item?.type === 'show' ? `https://www.themoviedb.org/tv/${id}` : `https://www.themoviedb.org/movie/${id}`;
			case 'imdb':
				return `https://www.imdb.com/title/${id}/`;
			case 'tvdb':
				return `https://thetvdb.com/dereferrer/${item?.type === 'show' ? 'series' : 'movie'}/${id}`;
		}
		return '';
	};
</script>

{#if notFound}
	<p class="text-muted">This item doesn't exist (any more). It may have been removed from Plex since the last scan.</p>
	<a href="/" class="mt-2 inline-block text-link hover:underline">← Libraries</a>
{:else if error}
	<p class="text-danger">{error}</p>
{:else if !item}
	<p class="text-muted">Loading…</p>
{:else}
	<nav class="text-sm text-muted" aria-label="Breadcrumb">
		<a href="/libraries/{item.library_key}" class="hover:text-ink">{item.library_title}</a>
		{#if item.parent}
			<span class="mx-1">/</span>
			<a href="/items/{item.parent.rating_key}" class="hover:text-ink">{item.parent.title}</a>
		{/if}
	</nav>

	<div class="mt-2 flex flex-wrap items-start justify-between gap-4">
		<div>
			<h1 class="text-3xl font-bold">
				{item.type === 'season' ? item.title || `Season ${item.season_index}` : item.title}
				{#if item.year}<span class="font-normal text-muted">({item.year})</span>{/if}
			</h1>
			<p class="mt-1 text-sm text-muted">
				{typeLabel[item.type]} · checked in <span class="font-medium text-ink">{item.target_language || 'no language'}</span>
			</p>
		</div>
		<span class="rounded-xl px-3 py-1 text-lg font-semibold {scoreClass(item.score)}" title="Health score">
			{item.score === null ? '—' : `${Math.round(item.score)}%`}
		</span>
	</div>

	<!-- TMDB link -->
	<section class="mt-6 flex flex-wrap items-center gap-3 card-sticker p-4 text-sm">
		<span class="text-muted">TMDB:</span>
		{#if item.link.status === 'linked'}
			<span class="text-ok">linked{item.link.source === 'manual' ? ' (manual)' : ` (${item.link.source})`}</span>
			<a href={item.link.url} target="_blank" rel="noopener" class="text-link hover:underline">
				{item.tmdb?.title ?? `TMDB ${item.link.id}`} ↗
			</a>
		{:else if item.link.status === 'suggested'}
			<span class="text-warn">{item.link.candidates?.length ?? 0} candidates to confirm</span>
		{:else if item.link.status === 'unmatched'}
			<span class="text-danger">no match found</span>
		{:else}
			<span class="text-ink">not linked yet</span>
		{/if}
		{#if item.type !== 'season'}
			<button class="ml-auto btn-sticker bg-card text-ink px-2.5 py-1"
				onclick={() => (matching = !matching)}>
				{matching ? 'Close' : item.link.status === 'linked' ? 'Change match' : 'Match'}
			</button>
		{/if}
		{#if matching}
			<div class="w-full">
				<MatchPanel item={item as unknown as ItemView} onchange={linked} />
			</div>
		{/if}
	</section>

	<!-- Artwork -->
	<section class="mt-6">
		<h2 class="text-lg font-semibold">Artwork</h2>
		<p class="mt-1 text-xs text-muted">Plex on the left, TMDB's best match for {item.target_language || 'any language'} on the right.</p>
		<div class="mt-3 space-y-5">
			{#each artRows as a (a.label)}
				{@const best = tmdbFirst(a.tmdbType)}
				<div>
					<h3 class="text-sm text-muted">{a.label}</h3>
					<div class="mt-1.5 grid grid-cols-2 gap-3 sm:gap-6">
						<div>
							{#if a.has}
								<img src="/api/items/{item.rating_key}/image/{a.plexKind}?w=400" alt="Plex {a.label.toLowerCase()}"
									loading="lazy" class="{a.box} w-full rounded bg-paper object-contain" />
							{:else}
								<div class="{a.box} flex w-full items-center justify-center rounded border border-dashed border-danger text-xs text-danger">
									missing in Plex
								</div>
							{/if}
						</div>
						<div>
							{#if best}
								<a href={tmdbImage(best.file_path, 'original')} target="_blank" rel="noopener" class="block">
									<img src={tmdbImage(best.file_path, a.tmdbType === 'backdrop' ? 'w300' : 'w185')} alt="TMDB {a.label.toLowerCase()}"
										loading="lazy" class="{a.box} w-full rounded border-2 border-line bg-night object-contain" />
								</a>
								<div class="mt-1 text-xs text-muted">
									{best.lang || 'no text'} · {best.width}×{best.height}
									{#if (item.tmdb?.image_counts[a.tmdbType] ?? 0) > 1}
										· {item.tmdb?.image_counts[a.tmdbType]} on TMDB
									{/if}
								</div>
							{:else if item.tmdb}
								<div class="{a.box} flex w-full items-center justify-center rounded border-2 border-dashed border-line text-xs text-muted">
									none on TMDB
								</div>
							{:else}
								<div class="{a.box} flex w-full items-center justify-center rounded border-2 border-dashed border-line p-2 text-center text-xs text-muted">
									link to TMDB to compare
								</div>
							{/if}
						</div>
					</div>
				</div>
			{/each}
		</div>
	</section>

	<!-- Text fields -->
	<section class="mt-6">
		<h2 class="text-lg font-semibold">Text</h2>
		<div class="mt-3 overflow-x-auto">
			<table class="w-full text-sm">
				<thead class="text-left text-xs text-muted">
					<tr>
						<th class="w-28 pb-2 font-normal"></th>
						<th class="pb-2 font-normal">Plex</th>
						<th class="pb-2 font-normal">TMDB{target ? ` (${target.lang})` : ''}</th>
					</tr>
				</thead>
				<tbody class="divide-y-2 divide-line align-top">
					{#each textRows as row (row.label)}
						{@const differs = row.tmdb !== '' && norm(row.plex) !== norm(row.tmdb)}
						<tr>
							<td class="py-2 pr-3 text-muted">{row.label}</td>
							<td class="py-2 pr-4 {row.plex ? '' : 'text-danger'} {differs ? 'border-l-2 border-sun bg-sun/30 pl-2 text-warn' : ''}"
								title={differs ? 'Differs from TMDB' : undefined}>
								{row.plex || 'empty'}
							</td>
							<td class="py-2 {row.tmdb ? 'text-ink' : 'text-muted'}">
								{row.tmdb || (item.tmdb ? '—' : 'not linked')}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		{#if item.tmdb && !target}
			<p class="mt-2 text-xs text-muted">
				TMDB has no translation in {item.target_language || 'the target language'}. Languages available:
				{item.tmdb.languages.join(', ') || 'none'}.
			</p>
		{/if}
	</section>

	<!-- Languages -->
	{#if item.type === 'movie'}
		<section class="mt-6">
			<h2 class="text-lg font-semibold">Audio & subtitles</h2>
			<dl class="mt-3 grid grid-cols-[8rem_1fr] gap-y-2 text-sm">
				<dt class="text-muted">Audio</dt>
				<dd class="flex flex-wrap gap-1">
					{#each item.audio_languages as l (l)}
						<span class="rounded-full px-1.5 py-0.5 text-xs {l === item.target_language ? 'badge-sticker bg-grass' : 'badge-sticker bg-paper text-ink'}">
							{l}{l === item.tmdb?.original_language ? ' (original)' : ''}
						</span>
					{:else}<span class="text-muted">unknown</span>{/each}
				</dd>
				<dt class="text-muted">Subtitles</dt>
				<dd class="flex flex-wrap gap-1">
					{#each item.subtitle_languages as l (l)}
						<span class="rounded-full px-1.5 py-0.5 text-xs {l === item.target_language ? 'badge-sticker bg-grass' : 'badge-sticker bg-paper text-ink'}">{l}</span>
					{:else}<span class="text-muted">none</span>{/each}
				</dd>
				{#if item.tmdb?.original_language}
					<dt class="text-muted">Original language</dt>
					<dd>{item.tmdb.original_language}</dd>
				{/if}
			</dl>
		</section>
	{/if}

	<!-- Checks -->
	<section class="mt-6">
		<h2 class="text-lg font-semibold">Checks</h2>
		<ul class="mt-3 grid gap-x-6 gap-y-1 text-sm sm:grid-cols-2">
			{#each item.checks as c (c.id)}
				<li class="flex items-center gap-2">
					<span class="w-4 text-center font-bold {resultClass[c.result]}" aria-label={c.result}>{resultIcon[c.result]}</span>
					<span class={c.result === 'na' ? 'text-muted' : ''}>{c.name}</span>
					<span class="text-xs text-muted">×{c.weight}</span>
				</li>
			{/each}
		</ul>
		<p class="mt-2 text-xs text-muted">– = does not apply to this item. Configure checks in <a href="/settings" class="underline">Settings</a>.</p>
	</section>

	<!-- Seasons -->
	{#if item.seasons}
		<section class="mt-6">
			<h2 class="text-lg font-semibold">Seasons</h2>
			{#if item.seasons.length === 0}
				<p class="mt-2 text-sm text-muted">No season scanned.</p>
			{:else}
				<ul class="mt-3 card-sticker divide-y-2 divide-line overflow-hidden">
					{#each item.seasons as s (s.rating_key)}
						<li>
							<a href="/items/{s.rating_key}" class="flex items-center gap-3 p-3 hover:bg-paper">
								<span class="w-12 shrink-0 rounded-full px-1.5 py-0.5 text-center text-xs font-semibold {scoreClass(s.score)}">
									{s.score === null ? '—' : `${Math.round(s.score)}%`}
								</span>
								<span class="flex-1 font-medium">{s.title || `Season ${s.season_index}`}</span>
								<span class="text-xs text-muted">{s.failing.length ? `${s.failing.length} failing` : 'all good'}</span>
								<span class="text-xs {s.link.status === 'linked' ? 'text-ok' : 'text-muted'}">{s.link.status}</span>
							</a>
						</li>
					{/each}
				</ul>
			{/if}
		</section>
	{/if}

	<!-- Details -->
	<section class="mt-6">
		<h2 class="text-lg font-semibold">Details</h2>
		<dl class="mt-3 grid grid-cols-[8rem_1fr] gap-y-2 text-sm">
			{#if item.genres.length}<dt class="text-muted">Genres</dt><dd>{item.genres.join(', ')}</dd>{/if}
			{#if item.studio}<dt class="text-muted">Studio</dt><dd>{item.studio}</dd>{/if}
			{#if item.content_rating}<dt class="text-muted">Rating</dt><dd>{item.content_rating}</dd>{/if}
			{#if item.originally_available}<dt class="text-muted">Released</dt><dd>{item.originally_available}</dd>{/if}
			{#if item.sort_title && item.sort_title !== item.title}<dt class="text-muted">Sort title</dt><dd>{item.sort_title}</dd>{/if}
			{#if item.guids.length}
				<dt class="text-muted">IDs in Plex</dt>
				<dd class="flex flex-wrap gap-2">
					{#each item.guids as g (g)}
						{@const href = guidLink(g)}
						{#if href}<a {href} target="_blank" rel="noopener" class="text-link hover:underline">{g}</a>{:else}<span>{g}</span>{/if}
					{/each}
				</dd>
			{/if}
			<dt class="text-muted">Last scanned</dt><dd>{new Date(item.scanned_at).toLocaleString()}</dd>
			{#if item.tmdb}<dt class="text-muted">TMDB data from</dt><dd>{new Date(item.tmdb.fetched_at).toLocaleString()}</dd>{/if}
		</dl>
	</section>
{/if}
