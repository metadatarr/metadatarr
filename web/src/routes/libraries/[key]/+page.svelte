<script lang="ts">
	import BackLink from '#lib/components/BackLink.svelte';
	import { page } from '$app/state';
	import { goto, replaceState, snapshot } from '$app/navigation';
	import { tick, untrack } from 'svelte';
	import {
		api,
		episodeCode,
		minText,
		scoreClass,
		sizeText,
		type CheckView,
		type HealthItem,
		type Library,
		type LibrarySummary,
		type LinkStatus,
		type BulkAction,
		type ScoreBucket
	} from '#lib/api.ts';
	import PlexLink from '#lib/components/PlexLink.svelte';
	import TmdbLink from '#lib/components/TmdbLink.svelte';

	type Kind = 'movie' | 'show' | 'season' | 'episode' | 'collection';
	type Sort = 'title' | '-title' | 'score' | '-score' | 'added' | '-added';

	const PAGE = 100;
	const key = $derived(page.params.key ?? '');

	let library = $state<Library | null>(null);
	let summary = $state<LibrarySummary | null>(null);
	let checks = $state<CheckView[]>([]);
	let items = $state<HealthItem[]>([]);
	let total = $state(0);

	// Filters, sort, tab and page live in the URL (deep links, reload, Back
	// from an item page lands on the same list). The browser also remembers
	// them per library, with the scroll position, so opening the library again
	// without URL params lands on the same list.
	type Saved = { qs: string; y: number };
	const storeKey = () => `metadatarr.library.${key}`;
	function readSaved(): Saved | null {
		try {
			const v = JSON.parse(localStorage.getItem(storeKey()) ?? 'null');
			return typeof v?.qs === 'string' ? { qs: v.qs, y: Number(v.y) || 0 } : null;
		} catch {
			return null; // storage unavailable or corrupt: start fresh
		}
	}
	function writeSaved(v: Saved) {
		try {
			localStorage.setItem(storeKey(), JSON.stringify(v));
		} catch {
			// storage unavailable: the list state lasts for this page only
		}
	}
	const saved = readSaved();
	const urlQs = page.url.searchParams.toString();
	// A URL with params (deep link, reload) wins over the saved state.
	const restored = !urlQs && !!saved?.qs;
	const qp = restored ? new URLSearchParams(saved!.qs) : page.url.searchParams;
	let listQs = restored ? saved!.qs : urlQs;
	let savedY = saved && (restored || saved.qs === urlQs) ? saved.y : 0;
	let kind = $state<Kind | ''>((qp.get('tab') as Kind) ?? '');
	let status = $state<'' | LinkStatus>((qp.get('link') as LinkStatus) ?? '');
	let bucket = $state<'' | ScoreBucket>((qp.get('score') as ScoreBucket) ?? '');
	let failing = $state(qp.get('failing') ?? '');
	let sort = $state<Sort>((qp.get('sort') as Sort) ?? 'added');
	let query = $state(qp.get('q') ?? '');
	let offset = $state(Math.max(0, Number(qp.get('offset')) || 0));

	// Back from an item page: SvelteKit restores the scroll position before the
	// list has loaded, so remember it and scroll once the first load is done.
	// The saved position is the fallback when there is no snapshot.
	let restoreY: number | null = savedY || null;
	snapshot<number>({
		id: 'library-scroll',
		capture: () => window.scrollY,
		restore: (y) => (restoreY = y)
	});

	let error = $state<string | null>(null);
	let loading = $state(true);
	let langInput = $state('');
	let langError = $state<string | null>(null);

	const kindTabs = $derived<{ value: Kind; label: string }[]>(
		library?.type === 'show'
			? [
					{ value: 'show', label: 'Shows' },
					{ value: 'season', label: 'Seasons' },
					{ value: 'episode', label: 'Episodes' },
					{ value: 'collection', label: 'Collections' }
				]
			: [
					{ value: 'movie', label: 'Films' },
					{ value: 'collection', label: 'Collections' }
				]
	);
	const linkTabs: { value: '' | LinkStatus; label: string }[] = [
		{ value: '', label: 'All' },
		{ value: 'linked', label: 'Linked' },
		{ value: 'suggested', label: 'To confirm' },
		{ value: 'unmatched', label: 'Unmatched' },
		{ value: 'pending', label: 'Not linked yet' }
	];
	const bucketTabs: { value: '' | ScoreBucket; label: string }[] = [
		{ value: '', label: 'Any score' },
		{ value: 'full', label: '100 %' },
		{ value: 'high', label: '80–99 %' },
		{ value: 'mid', label: '50–79 %' },
		{ value: 'low', label: '< 50 %' },
		{ value: 'none', label: 'No score' }
	];
	const counts = $derived(summary?.types[kind] ?? { count: 0, links: {}, scores: {} });
	// Columns: enabled checks that apply to the tab's item type, in catalog order.
	const columns = $derived(checks.filter((c) => c.enabled && c.applies_to.includes(kind)));
	const failingOptions = $derived(columns.filter((c) => (summary?.failing[c.id] ?? 0) > 0));

	const short: Record<string, string> = {
		tmdb_linked: 'TMDB',
		has_poster: 'Poster',
		has_background: 'Backdrop',
		has_logo: 'Logo',
		has_square_art: 'Square',
		poster_resolution: 'Poster res',
		background_resolution: 'Backdrop res',
		logo_resolution: 'Logo res',
		has_summary: 'Summary',
		has_thumb: 'Thumb',
		generic_title: 'Ep. title',
		has_tagline: 'Tagline',
		title_in_target_lang: 'Title lang',
		summary_in_target_lang: 'Summary lang',
		audio_target_lang: 'Audio',
		audio_original_lang: 'Orig. audio',
		subtitle_target_lang: 'Subtitles'
	};
	const cell = {
		pass: { icon: '✓', cls: 'bg-grass/35 text-ok', word: 'yes' },
		fail: { icon: '✗', cls: 'bg-cherry/35 text-danger', word: 'missing' },
		na: { icon: '–', cls: 'text-muted', word: 'does not apply' }
	};
	// A failing warning check (low-resolution image) is shown as a warning.
	const warn = { icon: '⚠', cls: 'bg-sun/45 text-warn', word: 'may look pixelated' };
	const result = (it: HealthItem, c: CheckView) => {
		const r = it.results[c.id] ?? 'na';
		return r === 'fail' && c.severity === 'warning' ? warn : cell[r];
	};
	const lowRes = (it: HealthItem, c: CheckView) => (c.image_kind ? it.resolution?.[c.image_kind] : undefined);
	// Cell tooltip and label: for a low-resolution image, its size and what to do.
	function hint(it: HealthItem, c: CheckView): string {
		const r = result(it, c);
		const res = lowRes(it, c);
		if (!res) return `${c.name}: ${r.word}`;
		const fix = res.sharper
			? `${res.sharper} sharper image${res.sharper > 1 ? 's' : ''} on TMDB or fanart.tv: open the item to use one.`
			: 'No sharper image found on TMDB or fanart.tv.';
		return `${c.name}: ${sizeText(res)}, below ${minText(res)}, may look pixelated. ${fix}`;
	}

	const badge: Record<LinkStatus, string> = {
		linked: 'badge-sticker bg-grass',
		suggested: 'badge-sticker bg-sun',
		unmatched: 'badge-sticker bg-cherry',
		pending: 'badge-sticker bg-card text-ink'
	};
	const statusLabel: Record<LinkStatus, string> = {
		linked: 'linked',
		suggested: 'to confirm',
		unmatched: 'unmatched',
		pending: 'not linked yet'
	};

	function syncUrl() {
		const params = new URLSearchParams();
		const set = (k: string, v: string | null) => v && params.set(k, v);
		set('tab', kind);
		set('link', status);
		set('score', bucket);
		set('failing', failing);
		set('sort', sort === 'added' ? '' : sort);
		set('q', query.trim());
		set('offset', offset ? String(offset) : '');
		const qs = params.toString();
		replaceState(qs ? `?${qs}` : page.url.pathname, {});
		listQs = qs;
		writeSaved({ qs, y: savedY });
	}

	// Remember the scroll position, but not while a load resizes the page.
	let scrollTimer: ReturnType<typeof setTimeout> | undefined;
	function onScroll() {
		if (loading || restoreY !== null) return;
		clearTimeout(scrollTimer);
		scrollTimer = setTimeout(() => {
			savedY = window.scrollY;
			writeSaved({ qs: listQs, y: savedY });
		}, 150);
	}

	// Batch actions (#59): select rows of this page, pick an action; the review page
	// shows each change before anything is written to Plex.
	let selected = $state(new Set<string>());
	const pageKeys = $derived(items.map((it) => it.rating_key));
	const allSelected = $derived(pageKeys.length > 0 && pageKeys.every((k) => selected.has(k)));
	function select(keys: string[], on: boolean) {
		const next = new Set(selected);
		for (const k of keys) if (on) next.add(k); else next.delete(k);
		selected = next;
	}
	// AI text costs one request per item: the bar asks first (in the page, #75).
	let aiField = $state('');
	async function startBulk(action: BulkAction, field = '') {
		aiField = '';
		error = null;
		try {
			await api('POST', '/api/bulk', { action, field, keys: [...selected] });
			goto('/bulk');
		} catch (e) {
			error = (e as Error).message;
		}
	}
	const hasLogoCheck = $derived(columns.some((c) => c.id === 'has_logo'));

	async function load() {
		loading = true;
		error = null;
		selected = new Set();
		try {
			const qs = new URLSearchParams({
				library: key,
				type: kind,
				link: status,
				score: bucket,
				failing,
				sort,
				q: query,
				limit: String(PAGE),
				offset: String(offset)
			});
			const res = await api<{ items: HealthItem[]; total: number }>('GET', `/api/items?${qs}`);
			items = res.items;
			total = res.total;
		} catch (e) {
			error = (e as Error).message;
		} finally {
			loading = false;
		}
		if (restoreY !== null) {
			const y = restoreY;
			restoreY = null;
			await tick();
			window.scrollTo(0, y);
		}
	}

	async function loadSummary() {
		summary = (await api<{ summary: LibrarySummary }>('GET', `/api/libraries/${key}/summary`)).summary;
		langInput = summary.target_language;
	}

	async function loadStatic() {
		const [libs, cs] = await Promise.all([
			api<{ libraries: Library[] }>('GET', '/api/libraries'),
			api<{ checks: CheckView[] }>('GET', '/api/checks')
		]);
		library = libs.libraries.find((l) => l.key === key) ?? null;
		checks = cs.checks;
		if (!kindTabs.some((t) => t.value === kind)) kind = kindTabs[0].value;
	}

	function refilter() {
		offset = 0;
		syncUrl();
		load();
	}

	function setKind(k: Kind) {
		kind = k;
		// The failing filter may not apply to the new tab's columns.
		if (!checks.some((c) => c.id === failing && c.applies_to.includes(k))) failing = '';
		refilter();
	}

	function toggleSort(field: 'title' | 'score') {
		sort = sort === field ? (`-${field}` as Sort) : field;
		refilter();
	}

	const ariaSort = (field: 'title' | 'score') =>
		sort === field ? 'ascending' : sort === `-${field}` ? 'descending' : 'none';
	const arrow = (field: 'title' | 'score') => (sort === field ? '▲' : sort === `-${field}` ? '▼' : '');

	let searchTimer: ReturnType<typeof setTimeout> | undefined;
	function onSearch() {
		clearTimeout(searchTimer);
		searchTimer = setTimeout(refilter, 250);
	}

	// Items open on their own page; Back returns here. Ctrl/⌘ or middle click
	// opens a new tab, like a link.
	function openItem(k: string, e?: MouseEvent) {
		if ((e?.target as Element | null)?.closest('a, input, label')) return; // Plex/TMDB links, row selection
		const href = `/items/${k}`;
		if (e && (e.ctrlKey || e.metaKey || e.shiftKey || e.button === 1)) window.open(href, '_blank', 'noopener');
		else goto(href);
	}

	function onRowKey(e: KeyboardEvent, k: string) {
		if (e.key === 'Enter' || e.key === ' ') {
			e.preventDefault();
			openItem(k);
		}
	}

	function go(delta: number) {
		offset = Math.max(0, offset + delta);
		syncUrl();
		load();
	}

	async function saveLanguage(lang: string) {
		langError = null;
		try {
			summary = (
				await api<{ summary: LibrarySummary }>('PUT', `/api/libraries/${key}/target-language`, {
					language: lang
				})
			).summary;
			langInput = summary.target_language;
			await load();
		} catch (e) {
			langError = (e as Error).message;
		}
	}

	function itemTitle(it: HealthItem): string {
		if (it.type === 'season') return `${it.parent_title} · ${it.title || `Season ${it.season_index}`}`;
		if (it.type === 'episode') return `${it.parent_title} · ${episodeCode(it)} · ${it.title}`;
		return it.title;
	}

	const scoreText = (s: number | null) => (s === null ? '—' : `${Math.round(s)}%`);
	const hideBroken = (e: Event) => ((e.currentTarget as HTMLImageElement).style.visibility = 'hidden');

	// Reload only when the library changes; filters call load() themselves.
	$effect(() => {
		if (key) {
			untrack(async () => {
				// Old drawer deep links (?item=) now open the item page.
				const legacy = page.url.searchParams.get('item');
				if (legacy) {
					goto(`/items/${legacy}`, { replace: true });
					return;
				}
				loadSummary().catch((e) => (error = e.message));
				try {
					await loadStatic();
				} catch (e) {
					error = (e as Error).message;
				}
				// Show the restored list state in the URL.
				if (restored) syncUrl();
				load();
			});
		}
	});
</script>

<svelte:window onscroll={onScroll} />

{#snippet poster(it: HealthItem, cls: string)}
	<div class="{cls} shrink-0 overflow-hidden rounded border-2 border-line bg-paper">
		<img src="/api/items/{it.rating_key}/image/poster?w=80&v={encodeURIComponent(it.scanned_at)}" alt="" loading="lazy" onerror={hideBroken}
			class="h-full w-full object-cover" />
	</div>
{/snippet}

{#snippet links(it: HealthItem)}
	<div class="flex items-center justify-end gap-1.5">
		<PlexLink ratingKey={it.rating_key} type={it.type} />
		{#if it.link.url}
			<TmdbLink href={it.link.url} />
		{:else}
			<span class="rounded-full px-2 py-0.5 text-xs whitespace-nowrap {badge[it.link.status]}">{statusLabel[it.link.status]}</span>
		{/if}
	</div>
{/snippet}

<svelte:head><title>{library?.title ?? 'Library'} · Metadatarr</title></svelte:head>

<BackLink href="/" label="Libraries" />
<div class="mt-2 flex flex-wrap items-end justify-between gap-4">
	<div>
		<h1 class="text-3xl font-bold">{library?.title ?? 'Library'}</h1>
		{#if library}
			<p class="mt-1 text-sm text-muted">{library.type === 'movie' ? 'Movies' : 'TV shows'}</p>
		{/if}
	</div>
	{#if summary}
		<div class="flex items-center gap-3">
			<span class="text-sm text-muted">Average health</span>
			<span class="rounded-xl px-3 py-1 text-lg font-semibold {scoreClass(summary.average_score)}">
				{scoreText(summary.average_score)}
			</span>
		</div>
	{/if}
</div>

{#if summary}
	<div class="mt-4 flex flex-wrap items-center gap-2 text-sm">
		<span class="text-muted">Language checks use</span>
		<span class="font-semibold">{summary.effective_language || 'no language'}</span>
		<span class="text-muted">
			{summary.target_language ? '(override)' : `(Plex library language: ${summary.library_language || 'none'})`}
		</span>
		<input bind:value={langInput} aria-label="Target language override" placeholder="e.g. fr"
			class="w-20 input-sticker px-2 py-1" />
		<button class="btn-sticker bg-card text-ink px-2.5 py-1"
			onclick={() => saveLanguage(langInput)}>Set</button>
		{#if summary.target_language}
			<button class="rounded-xl px-2.5 py-1 text-muted hover:bg-paper"
				onclick={() => saveLanguage('')}>Use library language</button>
		{/if}
		{#if langError}<span class="text-danger">{langError}</span>{/if}
	</div>
{/if}

<!-- Item type tabs -->
<div class="mt-6 flex flex-wrap gap-1 border-b-3 border-line" role="tablist" aria-label="Item type">
	{#each kindTabs as t (t.value)}
		<button role="tab" aria-selected={kind === t.value}
			class="-mb-[3px] rounded-t-xl border-3 px-4 py-1.5 font-semibold {kind === t.value
				? 'border-line border-b-paper bg-paper'
				: 'border-transparent text-muted hover:text-ink'}"
			onclick={() => setKind(t.value)}>
			{t.label}
			<span class="ml-1 text-sm font-normal opacity-70">{summary?.types[t.value]?.count ?? 0}</span>
		</button>
	{/each}
</div>

<div class="mt-4 flex flex-wrap items-center gap-2">
	{#each linkTabs as t (t.value)}
		<button aria-pressed={status === t.value} class="tab-sticker px-3 py-1 text-sm"
			onclick={() => ((status = t.value), refilter())}>
			{t.label}
			<span class="opacity-70">{t.value === '' ? counts.count : (counts.links[t.value] ?? 0)}</span>
		</button>
	{/each}
</div>

<div class="mt-2 flex flex-wrap items-center gap-2" role="group" aria-label="Completion">
	{#each bucketTabs as t (t.value)}
		<button aria-pressed={bucket === t.value} class="tab-sticker px-3 py-1 text-sm"
			onclick={() => ((bucket = t.value), refilter())}>
			{t.label}
			<span class="opacity-70">{t.value === '' ? counts.count : (counts.scores[t.value] ?? 0)}</span>
		</button>
	{/each}
</div>

<div class="mt-3 flex flex-wrap items-center gap-2 text-sm">
	{#if hasLogoCheck}
		<button aria-pressed={failing === 'has_logo'} class="tab-sticker px-3 py-1" title="Items without a logo: select them and apply the best one"
			onclick={() => ((failing = failing === 'has_logo' ? '' : 'has_logo'), refilter())}>
			Missing logo <span class="opacity-70">{summary?.failing['has_logo'] ?? 0}</span>
		</button>
	{/if}
	<label class="text-muted" for="failing">Failing check</label>
	<select id="failing" bind:value={failing} onchange={refilter} class="input-sticker px-2 py-1.5">
		<option value="">Any</option>
		{#each failingOptions as c (c.id)}
			<option value={c.id}>{c.name} ({summary?.failing[c.id]})</option>
		{/each}
	</select>
	<select bind:value={sort} onchange={refilter} aria-label="Sort" class="input-sticker px-2 py-1.5">
		<option value="added">Newest added first</option>
		<option value="-added">Oldest added first</option>
		<option value="title">Title A–Z</option>
		<option value="-title">Title Z–A</option>
		<option value="score">Worst score first</option>
		<option value="-score">Best score first</option>
	</select>
	<input bind:value={query} oninput={onSearch} placeholder="Filter by title" aria-label="Filter by title"
		class="w-full input-sticker px-3 py-1.5 sm:ml-auto sm:w-56" />
</div>

{#if error}
	<p class="mt-4 text-sm text-danger">{error}</p>
{/if}

{#if columns.some((c) => c.severity === 'warning')}
	<p class="mt-3 text-xs text-muted">
		⚠ = the Plex image is smaller than the minimum size set in Settings and may look pixelated;
		↑ = TMDB or fanart.tv has a sharper one (open the item to use it).
	</p>
{/if}

{#if !loading && items.length === 0}
	<p class="mt-6 text-muted">No items match.</p>
{:else}
	<!-- Table (md and up) -->
	<!-- Only the page scrolls vertically; below xl the table may scroll sideways. -->
	<div class="mt-4 hidden overflow-x-auto card-sticker md:block xl:overflow-visible">
		<table class="w-full border-separate border-spacing-0 text-sm">
			<thead class="sticky top-0 z-20 bg-card text-xs">
				<tr>
					<th scope="col" aria-sort={ariaSort('title')}
						class="sticky left-0 z-30 border-b-2 border-line bg-card px-3 py-2 text-left">
						<input type="checkbox" class="mr-2 align-middle" aria-label="Select every row of this page" checked={allSelected}
							onchange={(e) => select(pageKeys, e.currentTarget.checked)} />
						<button class="font-semibold hover:text-link" onclick={() => toggleSort('title')}>Title {arrow('title')}</button>
					</th>
					<th scope="col" aria-sort={ariaSort('score')} class="border-b-2 border-line px-2 py-2">
						<button class="font-semibold whitespace-nowrap hover:text-link" onclick={() => toggleSort('score')}>Score {arrow('score')}</button>
					</th>
					{#each columns as c (c.id)}
						<th scope="col" title={c.description} class="w-16 border-b-2 border-line px-1 py-2 font-medium leading-tight">
							{short[c.id] ?? c.name}
						</th>
					{/each}
					<th scope="col" class="border-b-2 border-line px-3 py-2"><span class="sr-only">Links</span></th>
				</tr>
			</thead>
			<tbody>
				{#each items as it (it.rating_key)}
					<tr tabindex="0" aria-label="{itemTitle(it)}: open details"
						class="group cursor-pointer hover:bg-sun/20 focus-visible:bg-sun/20"
						onclick={(e) => openItem(it.rating_key, e)} onauxclick={(e) => e.button === 1 && openItem(it.rating_key, e)} onkeydown={(e) => onRowKey(e, it.rating_key)}>
						<td class="sticky left-0 z-10 border-b border-line/20 bg-card px-3 py-1.5 group-hover:bg-[color-mix(in_srgb,var(--color-sun)_20%,var(--color-card))]">
							<div class="flex min-w-56 items-center gap-3">
								<input type="checkbox" aria-label="Select {itemTitle(it)}" checked={selected.has(it.rating_key)}
									onchange={(e) => select([it.rating_key], e.currentTarget.checked)} />
								{@render poster(it, 'h-12 w-8')}
								<div class="min-w-0">
									<div class="truncate font-medium">{itemTitle(it)}</div>
									{#if it.year}<div class="text-xs text-muted">{it.year}</div>{/if}
								</div>
							</div>
						</td>
						<td class="border-b border-line/20 px-2 text-center">
							<span class="inline-block w-12 rounded-full px-1.5 py-0.5 text-xs font-semibold {scoreClass(it.score)}">
								{scoreText(it.score)}
							</span>
						</td>
						{#each columns as c (c.id)}
							{@const r = result(it, c)}
							{@const res = lowRes(it, c)}
							<td class="border-b border-line/20 p-1 text-center">
								<span class="flex min-h-7 w-full flex-col items-center justify-center rounded-md text-base leading-none font-bold {r.cls}"
									title={hint(it, c)} aria-label={hint(it, c)}>
									{r.icon}
									{#if res}
										<span class="mt-0.5 text-[10px] font-medium whitespace-nowrap">{sizeText(res)}{res.sharper ? ' ↑' : ''}</span>
									{/if}
								</span>
							</td>
						{/each}
						<td class="border-b border-line/20 px-3">{@render links(it)}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>

	<!-- Cards (below md) -->
	<ul class="mt-4 space-y-3 md:hidden">
		{#each items as it (it.rating_key)}
			<li>
				<div role="button" tabindex="0" aria-label="{itemTitle(it)}: open details"
					class="flex cursor-pointer gap-3 card-sticker p-3 hover:bg-sun/20"
					onclick={(e) => openItem(it.rating_key, e)} onauxclick={(e) => e.button === 1 && openItem(it.rating_key, e)} onkeydown={(e) => onRowKey(e, it.rating_key)}>
					<input type="checkbox" class="self-start" aria-label="Select {itemTitle(it)}" checked={selected.has(it.rating_key)}
						onchange={(e) => select([it.rating_key], e.currentTarget.checked)} />
					{@render poster(it, 'h-24 w-16')}
					<div class="min-w-0 flex-1">
						<div class="flex items-start justify-between gap-2">
							<div class="min-w-0">
								<div class="font-medium">{itemTitle(it)}</div>
								{#if it.year}<div class="text-xs text-muted">{it.year}</div>{/if}
							</div>
							<span class="w-12 shrink-0 rounded-full px-1.5 py-0.5 text-center text-xs font-semibold {scoreClass(it.score)}">
								{scoreText(it.score)}
							</span>
						</div>
						<div class="mt-2 flex flex-wrap gap-1">
							{#each columns as c (c.id)}
								{#if it.results[c.id]}
									{@const r = result(it, c)}
									{@const res = lowRes(it, c)}
									<span class="rounded-md px-1.5 py-0.5 text-xs font-medium {r.cls}" title={hint(it, c)} aria-label={hint(it, c)}>
										{r.icon} {short[c.id] ?? c.name}{res ? ` ${sizeText(res)}` : ''}
									</span>
								{/if}
							{/each}
						</div>
						<div class="mt-2 flex">{@render links(it)}</div>
					</div>
				</div>
			</li>
		{/each}
	</ul>
{/if}

{#if total > PAGE}
	<div class="mt-4 flex items-center justify-between text-sm text-muted">
		<button class="btn-sticker bg-card text-ink px-3 py-1" disabled={offset === 0}
			onclick={() => go(-PAGE)}>Previous</button>
		<span>{offset + 1}–{Math.min(offset + PAGE, total)} of {total}</span>
		<button class="btn-sticker bg-card text-ink px-3 py-1"
			disabled={offset + PAGE >= total} onclick={() => go(PAGE)}>Next</button>
	</div>
{/if}

{#if selected.size}
	<div class="sticky bottom-3 z-40 mt-4 flex flex-wrap items-center gap-2 card-sticker bg-card p-3 text-sm" role="toolbar" aria-label="Batch actions">
		<span class="font-semibold">{selected.size} selected</span>
		<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => startBulk('match')}
			title="Accepts TMDB's best search result for the rows waiting for a match">Confirm TMDB match</button>
		<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => startBulk('logo')}>Best logo</button>
		<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => startBulk('poster')}>Best poster</button>
		<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => startBulk('background')}>Best backdrop</button>
		<select bind:value={aiField} aria-label="AI text" class="input-sticker px-2 py-1">
			<option value="">AI text…</option>
			<option value="title">AI title</option>
			<option value="summary">AI summary</option>
			<option value="tagline">AI tagline</option>
		</select>
		{#if aiField}
			<span class="flex flex-wrap items-center gap-2 rounded-xl bg-sun/30 px-2 py-1">
				Ask the AI model for a {aiField} for {selected.size} item{selected.size === 1 ? '' : 's'}: one request each, billed by OpenRouter.
				<button type="button" class="btn-sticker px-2 py-0.5 font-semibold" onclick={() => startBulk('ai_text', aiField)}>Ask AI</button>
				<button type="button" class="rounded px-1 text-muted underline" onclick={() => (aiField = '')}>Cancel</button>
			</span>
		{/if}
		<span class="text-xs text-muted">You review every change before it is written.</span>
		<button type="button" class="ml-auto rounded-xl px-2.5 py-1 text-muted hover:bg-paper" onclick={() => (selected = new Set())}>Clear</button>
	</div>
{/if}
