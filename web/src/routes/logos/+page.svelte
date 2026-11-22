<script lang="ts">
	import { untrack } from 'svelte';
	import { api, tmdbImage, type LogoBucket, type LogoItem, type LogoReport } from '#lib/api.ts';

	const PAGE = 50;

	let report = $state<LogoReport | null>(null);
	let error = $state<string | null>(null);
	let loading = $state(true);

	let library = $state('');
	let type = $state('');
	let bucket = $state<'' | 'fixable' | LogoBucket>('fixable');
	let query = $state('');
	let offset = $state(0);

	// Logo previews: many logos are white, others dark. Remember the choice.
	const BG_KEY = 'metadatarr.logoBg';
	let lightBg = $state(false);
	try {
		lightBg = localStorage.getItem(BG_KEY) === 'light';
	} catch {
		// storage unavailable: keep the default
	}
	function toggleBg() {
		lightBg = !lightBg;
		try {
			localStorage.setItem(BG_KEY, lightBg ? 'light' : 'dark');
		} catch {
			// ignore
		}
	}

	const counts = $derived(report?.counts);
	const fixable = $derived((counts?.in_language ?? 0) + (counts?.other_language ?? 0));
	const all = $derived(
		(counts?.in_language ?? 0) + (counts?.other_language ?? 0) + (counts?.none_on_tmdb ?? 0) + (counts?.not_linked ?? 0)
	);
	const tabs = $derived<{ value: '' | 'fixable' | LogoBucket; label: string; n: number; hint: string }[]>([
		{ value: 'fixable', label: 'Fixable from TMDB', n: fixable, hint: 'TMDB has at least one logo' },
		{ value: 'in_language', label: 'In your language', n: counts?.in_language ?? 0, hint: 'TMDB has a logo in the target language, or one without text' },
		{ value: 'other_language', label: 'Other languages only', n: counts?.other_language ?? 0, hint: 'TMDB has logos, none in the target language' },
		{ value: 'none_on_tmdb', label: 'No logo anywhere', n: counts?.none_on_tmdb ?? 0, hint: 'Linked, but TMDB has no logo' },
		{ value: 'not_linked', label: 'Not linked', n: counts?.not_linked ?? 0, hint: 'Match the item to TMDB to know' },
		{ value: '', label: 'All', n: all, hint: 'Every item without a logo' }
	]);

	const bucketBadge: Record<LogoBucket, [string, string]> = {
		in_language: ['bg-emerald-500/15 text-emerald-300', 'logo in your language'],
		other_language: ['bg-amber-500/15 text-amber-300', 'other languages only'],
		none_on_tmdb: ['bg-rose-500/15 text-rose-300', 'no logo on TMDB'],
		not_linked: ['bg-slate-700/50 text-slate-300', 'not linked to TMDB']
	};

	async function load() {
		loading = true;
		error = null;
		try {
			const qs = new URLSearchParams({ library, type, bucket, q: query, limit: String(PAGE), offset: String(offset) });
			report = await api<LogoReport>('GET', `/api/logos?${qs}`);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			loading = false;
		}
	}

	function refilter() {
		offset = 0;
		load();
	}

	function setBucket(b: '' | 'fixable' | LogoBucket) {
		bucket = b;
		refilter();
	}

	let searchTimer: ReturnType<typeof setTimeout> | undefined;
	function onSearch() {
		clearTimeout(searchTimer);
		searchTimer = setTimeout(refilter, 250);
	}

	function go(delta: number) {
		offset = Math.max(0, offset + delta);
		load();
		window.scrollTo({ top: 0 });
	}

	const langLabel = (lang: string) => (lang === '' ? 'no text' : lang);
	const isTarget = (it: LogoItem, lang: string) => lang !== '' && lang === it.target_language;

	$effect(() => {
		untrack(load);
	});
</script>

<h1 class="text-3xl font-bold">Missing logos</h1>
<p class="mt-2 max-w-2xl text-slate-400">
	Movies, shows and collections without a logo in Plex, and the logos TMDB has for them. Logos in
	your library's language (or without text) are shown first.
</p>

<div class="mt-6 flex flex-wrap items-center gap-2 text-sm">
	<select bind:value={library} onchange={refilter} aria-label="Library"
		class="rounded-lg border border-slate-700 bg-slate-900 px-2 py-1.5">
		<option value="">All libraries</option>
		{#each report?.libraries ?? [] as l (l.key)}
			<option value={l.key}>{l.title} ({l.missing} missing, {l.fixable} fixable)</option>
		{/each}
	</select>
	<select bind:value={type} onchange={refilter} aria-label="Type"
		class="rounded-lg border border-slate-700 bg-slate-900 px-2 py-1.5">
		<option value="">All types</option>
		<option value="movie">Movies</option>
		<option value="show">Shows</option>
		<option value="collection">Collections</option>
	</select>
	<input bind:value={query} oninput={onSearch} placeholder="Filter by title" aria-label="Filter by title"
		class="w-52 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5" />
	<button class="ml-auto rounded-lg border border-slate-700 px-3 py-1.5 hover:bg-slate-800" onclick={toggleBg}>
		Logo background: {lightBg ? 'light' : 'dark'}
	</button>
</div>

<div class="mt-4 flex flex-wrap gap-2" role="tablist">
	{#each tabs as t (t.value)}
		<button role="tab" aria-selected={bucket === t.value} title={t.hint}
			class="rounded-full px-3 py-1 text-sm {bucket === t.value
				? 'bg-amber-500 font-semibold text-slate-950'
				: 'border border-slate-700 text-slate-300 hover:bg-slate-800'}"
			onclick={() => setBucket(t.value)}>
			{t.label} <span class="opacity-70">{t.n}</span>
		</button>
	{/each}
</div>

{#if error}
	<p class="mt-4 text-sm text-rose-400">{error}</p>
{/if}

{#if report && !loading && report.items.length === 0}
	<p class="mt-8 text-slate-400">
		{all === 0 ? 'Every item has a logo. 🎉' : 'Nothing in this group.'}
	</p>
{/if}

<ul class="mt-4 space-y-3">
	{#each report?.items ?? [] as it (it.rating_key)}
		<li class="flex gap-4 rounded-lg border border-slate-800 p-3">
			{#if it.has_poster}
				<img src="/api/items/{it.rating_key}/image/poster?w=120" alt="" loading="lazy" width="60" height="90"
					class="h-[90px] w-[60px] shrink-0 rounded bg-slate-800 object-cover" />
			{:else}
				<div class="h-[90px] w-[60px] shrink-0 rounded bg-slate-800"></div>
			{/if}
			<div class="min-w-0 flex-1">
				<div class="flex flex-wrap items-center gap-2">
					<a href="/items/{it.rating_key}" class="font-semibold hover:text-amber-400">{it.title}</a>
					{#if it.year}<span class="text-slate-400">({it.year})</span>{/if}
					{#if it.type !== 'movie'}
						<span class="rounded bg-slate-800 px-1.5 py-0.5 text-xs text-slate-400">{it.type}</span>
					{/if}
					<span class="rounded px-2 py-0.5 text-xs {bucketBadge[it.bucket][0]}">{bucketBadge[it.bucket][1]}</span>
					{#if it.link.url}
						<a href={it.link.url} target="_blank" rel="noopener" class="text-sm text-amber-400 hover:underline">TMDB ↗</a>
					{:else}
						<a href="/libraries/{it.library_key}" class="text-sm text-amber-400 hover:underline">Match in library →</a>
					{/if}
				</div>

				{#if it.logos.length}
					<div class="mt-2 flex gap-2 overflow-x-auto pb-1">
						{#each it.logos as logo (logo.file_path)}
							<a href={tmdbImage(logo.file_path, 'original')} target="_blank" rel="noopener"
								class="group shrink-0 rounded-lg border p-1.5 {isTarget(it, logo.lang)
									? 'border-emerald-600'
									: 'border-slate-700'}" title="Open full size">
								<div class="flex h-14 w-40 items-center justify-center rounded {lightBg ? 'bg-slate-200' : 'bg-slate-700'}">
									<img src={tmdbImage(logo.file_path, 'w185')} alt="Logo ({langLabel(logo.lang)})" loading="lazy"
										class="max-h-12 max-w-36 object-contain" />
								</div>
								<div class="mt-1 flex justify-between gap-2 text-[11px] text-slate-400">
									<span class={isTarget(it, logo.lang) ? 'font-semibold text-emerald-300' : ''}>
										{langLabel(logo.lang)}
									</span>
									<span>{logo.width}×{logo.height}</span>
									<span title="TMDB vote average">★ {logo.vote.toFixed(1)}</span>
								</div>
							</a>
						{/each}
						{#if it.logo_count > it.logos.length}
							<a href={it.link.url} target="_blank" rel="noopener"
								class="flex shrink-0 items-center px-2 text-xs text-slate-400 hover:text-slate-200">
								+{it.logo_count - it.logos.length} more on TMDB
							</a>
						{/if}
					</div>
				{:else if it.bucket === 'none_on_tmdb'}
					<p class="mt-2 text-sm text-slate-500">TMDB has no logo for this item yet.</p>
				{:else if it.bucket === 'not_linked'}
					<p class="mt-2 text-sm text-slate-500">Link this item to TMDB to see its logos.</p>
				{/if}
			</div>
		</li>
	{/each}
</ul>

{#if report && report.total > PAGE}
	<div class="mt-4 flex items-center justify-between text-sm text-slate-400">
		<button class="rounded-lg border border-slate-700 px-3 py-1 disabled:opacity-40" disabled={offset === 0}
			onclick={() => go(-PAGE)}>Previous</button>
		<span>{offset + 1}–{Math.min(offset + PAGE, report.total)} of {report.total}</span>
		<button class="rounded-lg border border-slate-700 px-3 py-1 disabled:opacity-40"
			disabled={offset + PAGE >= report.total} onclick={() => go(PAGE)}>Next</button>
	</div>
{/if}
