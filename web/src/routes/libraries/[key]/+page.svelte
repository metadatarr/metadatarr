<script lang="ts">
	import { page } from '$app/state';
	import { untrack } from 'svelte';
	import {
		api,
		scoreClass,
		type CheckView,
		type HealthItem,
		type ItemView,
		type Library,
		type LibrarySummary,
		type LinkStatus
	} from '#lib/api.ts';
	import MatchPanel from '#lib/components/MatchPanel.svelte';

	const PAGE = 100;
	const key = $derived(page.params.key ?? '');

	let library = $state<Library | null>(null);
	let summary = $state<LibrarySummary | null>(null);
	let checks = $state<CheckView[]>([]);
	let items = $state<HealthItem[]>([]);
	let total = $state(0);

	// Filters.
	let status = $state<'' | LinkStatus>('');
	// Deep link: /libraries/1?failing=has_logo
	let failing = $state(page.url.searchParams.get('failing') ?? '');
	let kind = $state<'' | 'season'>('');
	let sort = $state<'title' | 'score'>('title');
	let query = $state('');
	let offset = $state(0);

	let open = $state<string | null>(null);
	let error = $state<string | null>(null);
	let loading = $state(true);
	let langInput = $state('');
	let langError = $state<string | null>(null);

	const tabs: { value: '' | LinkStatus; label: string }[] = [
		{ value: '', label: 'All' },
		{ value: 'linked', label: 'Linked' },
		{ value: 'suggested', label: 'To confirm' },
		{ value: 'unmatched', label: 'Unmatched' },
		{ value: 'pending', label: 'Not linked yet' }
	];
	const links = $derived(summary?.links ?? {});
	const allCount = $derived(Object.values(links).reduce((a, b) => a + b, 0));
	const checkName = $derived(Object.fromEntries(checks.map((c) => [c.id, c.name])));
	const failingOptions = $derived(
		checks.filter((c) => c.enabled && (summary?.failing[c.id] ?? 0) > 0)
	);

	const badge: Record<LinkStatus, string> = {
		linked: 'bg-emerald-500/15 text-emerald-300',
		suggested: 'bg-amber-500/15 text-amber-300',
		unmatched: 'bg-rose-500/15 text-rose-300',
		pending: 'bg-slate-700/50 text-slate-300'
	};
	const statusLabel: Record<LinkStatus, string> = {
		linked: 'linked',
		suggested: 'to confirm',
		unmatched: 'unmatched',
		pending: 'not linked yet'
	};

	async function load() {
		loading = true;
		error = null;
		try {
			const qs = new URLSearchParams({
				library: key,
				link: status,
				failing,
				type: kind,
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
	}

	function refilter() {
		offset = 0;
		open = null;
		load();
	}

	function setStatus(s: '' | LinkStatus) {
		status = s;
		refilter();
	}

	let searchTimer: ReturnType<typeof setTimeout> | undefined;
	function onSearch() {
		clearTimeout(searchTimer);
		searchTimer = setTimeout(refilter, 250);
	}

	async function updated(_: ItemView) {
		open = null;
		await Promise.all([load(), loadSummary()]);
	}

	function go(delta: number) {
		offset = Math.max(0, offset + delta);
		open = null;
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
		return it.type === 'season' ? `${it.parent_title} · ${it.title || `Season ${it.season_index}`}` : it.title;
	}

	// Reload only when the library changes; filters call load() themselves.
	$effect(() => {
		if (key) {
			untrack(() => {
				loadStatic().catch((e) => (error = e.message));
				loadSummary().catch((e) => (error = e.message));
				load();
			});
		}
	});
</script>

<a href="/" class="text-sm text-slate-400 hover:text-slate-200">← Libraries</a>
<div class="mt-2 flex flex-wrap items-end justify-between gap-4">
	<div>
		<h1 class="text-3xl font-bold">{library?.title ?? 'Library'}</h1>
		{#if library}
			<p class="mt-1 text-sm text-slate-400">{library.type === 'movie' ? 'Movies' : 'TV shows'}</p>
		{/if}
	</div>
	{#if summary}
		<div class="flex items-center gap-3">
			<span class="text-sm text-slate-400">Average health</span>
			<span class="rounded-lg px-3 py-1 text-lg font-semibold {scoreClass(summary.average_score)}">
				{summary.average_score === null ? '—' : `${Math.round(summary.average_score)}%`}
			</span>
		</div>
	{/if}
</div>

{#if summary}
	<div class="mt-4 flex flex-wrap items-center gap-2 text-sm">
		<span class="text-slate-400">Language checks use</span>
		<span class="font-semibold">{summary.effective_language || 'no language'}</span>
		<span class="text-slate-500">
			{summary.target_language ? '(override)' : `(Plex library language: ${summary.library_language || 'none'})`}
		</span>
		<input bind:value={langInput} aria-label="Target language override" placeholder="e.g. fr"
			class="w-20 rounded-lg border border-slate-700 bg-slate-900 px-2 py-1" />
		<button class="rounded-lg border border-slate-700 px-2.5 py-1 hover:bg-slate-800"
			onclick={() => saveLanguage(langInput)}>Set</button>
		{#if summary.target_language}
			<button class="rounded-lg px-2.5 py-1 text-slate-400 hover:bg-slate-800"
				onclick={() => saveLanguage('')}>Use library language</button>
		{/if}
		{#if langError}<span class="text-rose-400">{langError}</span>{/if}
	</div>
{/if}

<div class="mt-6 flex flex-wrap items-center gap-2">
	{#each tabs as t (t.value)}
		<button
			class="rounded-full px-3 py-1 text-sm {status === t.value
				? 'bg-amber-500 font-semibold text-slate-950'
				: 'border border-slate-700 text-slate-300 hover:bg-slate-800'}"
			onclick={() => setStatus(t.value)}
		>
			{t.label}
			<span class="opacity-70">{t.value === '' ? allCount : (links[t.value] ?? 0)}</span>
		</button>
	{/each}
</div>

<div class="mt-3 flex flex-wrap items-center gap-2 text-sm">
	<label class="text-slate-400" for="failing">Failing check</label>
	<select id="failing" bind:value={failing} onchange={refilter}
		class="rounded-lg border border-slate-700 bg-slate-900 px-2 py-1.5">
		<option value="">Any</option>
		{#each failingOptions as c (c.id)}
			<option value={c.id}>{c.name} ({summary?.failing[c.id]})</option>
		{/each}
	</select>
	{#if library?.type === 'show'}
		<select bind:value={kind} onchange={refilter} aria-label="Item type"
			class="rounded-lg border border-slate-700 bg-slate-900 px-2 py-1.5">
			<option value="">Shows</option>
			<option value="season">Seasons</option>
		</select>
	{/if}
	<select bind:value={sort} onchange={refilter} aria-label="Sort"
		class="rounded-lg border border-slate-700 bg-slate-900 px-2 py-1.5">
		<option value="title">By title</option>
		<option value="score">Worst health first</option>
	</select>
	<input bind:value={query} oninput={onSearch} placeholder="Filter by title" aria-label="Filter by title"
		class="ml-auto w-56 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5" />
</div>

{#if error}
	<p class="mt-4 text-sm text-rose-400">{error}</p>
{/if}

{#if !loading && items.length === 0}
	<p class="mt-6 text-slate-400">No items match.</p>
{/if}

<ul class="mt-4 divide-y divide-slate-800 rounded-lg border border-slate-800">
	{#each items as it (it.rating_key)}
		<li class="p-3">
			<div class="flex items-center gap-3">
				<span class="w-12 shrink-0 rounded px-1.5 py-0.5 text-center text-xs font-semibold {scoreClass(it.score)}"
					title="Health score">
					{it.score === null ? '—' : `${Math.round(it.score)}%`}
				</span>
				<div class="min-w-0 flex-1">
					<div>
						<a href="/items/{it.rating_key}" class="font-medium hover:text-amber-400">{itemTitle(it)}</a>
						{#if it.year}<span class="text-slate-400"> ({it.year})</span>{/if}
						{#if it.type === 'collection'}
							<span class="ml-1 rounded bg-slate-800 px-1.5 py-0.5 text-xs text-slate-400">collection</span>
						{/if}
					</div>
					{#if it.failing.length}
						<div class="mt-1 flex flex-wrap gap-1">
							{#each it.failing as f (f)}
								<span class="rounded bg-rose-500/10 px-1.5 py-0.5 text-xs text-rose-300">{checkName[f] ?? f}</span>
							{/each}
						</div>
					{/if}
				</div>
				<span class="rounded px-2 py-0.5 text-xs {badge[it.link.status]}">
					{statusLabel[it.link.status]}{it.link.source === 'manual' ? ' · manual' : ''}
				</span>
				{#if it.link.url}
					<a href={it.link.url} target="_blank" rel="noopener"
						class="text-sm text-amber-400 hover:underline">TMDB ↗</a>
				{/if}
				{#if it.type !== 'season'}
					<button class="rounded-lg border border-slate-700 px-2.5 py-1 text-sm hover:bg-slate-800"
						onclick={() => (open = open === it.rating_key ? null : it.rating_key)}>
						{open === it.rating_key ? 'Close' : it.link.status === 'linked' ? 'Change' : 'Match'}
					</button>
				{/if}
			</div>
			{#if open === it.rating_key}
				<div class="mt-3">
					<MatchPanel item={it} onchange={updated} />
				</div>
			{/if}
		</li>
	{/each}
</ul>

{#if total > PAGE}
	<div class="mt-4 flex items-center justify-between text-sm text-slate-400">
		<button class="rounded-lg border border-slate-700 px-3 py-1 disabled:opacity-40" disabled={offset === 0}
			onclick={() => go(-PAGE)}>Previous</button>
		<span>{offset + 1}–{Math.min(offset + PAGE, total)} of {total}</span>
		<button class="rounded-lg border border-slate-700 px-3 py-1 disabled:opacity-40"
			disabled={offset + PAGE >= total} onclick={() => go(PAGE)}>Next</button>
	</div>
{/if}
