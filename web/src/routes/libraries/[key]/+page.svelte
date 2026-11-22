<script lang="ts">
	import { page } from '$app/state';
	import { untrack } from 'svelte';
	import { api, type ItemView, type Library, type LinkStatus } from '#lib/api.ts';
	import MatchPanel from '#lib/components/MatchPanel.svelte';

	const PAGE = 100;
	const key = $derived(page.params.key ?? '');

	let library = $state<Library | null>(null);
	let items = $state<ItemView[]>([]);
	let total = $state(0);
	let counts = $state<Record<string, number>>({});
	let status = $state<'' | LinkStatus>('');
	let query = $state('');
	let offset = $state(0);
	let open = $state<string | null>(null);
	let error = $state<string | null>(null);
	let loading = $state(true);

	const tabs: { value: '' | LinkStatus; label: string }[] = [
		{ value: '', label: 'All' },
		{ value: 'linked', label: 'Linked' },
		{ value: 'suggested', label: 'To confirm' },
		{ value: 'unmatched', label: 'Unmatched' },
		{ value: 'pending', label: 'Not linked yet' }
	];
	const allCount = $derived(Object.values(counts).reduce((a, b) => a + b, 0));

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
			const qs = new URLSearchParams({ status, q: query, limit: String(PAGE), offset: String(offset) });
			const res = await api<{ items: ItemView[]; total: number; counts: Record<string, number> }>(
				'GET',
				`/api/libraries/${key}/items?${qs}`
			);
			items = res.items;
			total = res.total;
			counts = res.counts;
		} catch (e) {
			error = (e as Error).message;
		} finally {
			loading = false;
		}
	}

	async function loadLibrary() {
		const libs = (await api<{ libraries: Library[] }>('GET', '/api/libraries')).libraries;
		library = libs.find((l) => l.key === key) ?? null;
	}

	function setStatus(s: '' | LinkStatus) {
		status = s;
		offset = 0;
		open = null;
		load();
	}

	let searchTimer: ReturnType<typeof setTimeout> | undefined;
	function onSearch() {
		clearTimeout(searchTimer);
		searchTimer = setTimeout(() => {
			offset = 0;
			load();
		}, 250);
	}

	function updated(it: ItemView) {
		items = items.map((x) => (x.rating_key === it.rating_key ? it : x));
		open = null;
		load(); // refresh counts
	}

	function go(delta: number) {
		offset = Math.max(0, offset + delta);
		open = null;
		load();
	}

	// Reload only when the library changes; filters call load() themselves.
	$effect(() => {
		if (key) {
			untrack(() => {
				loadLibrary();
				load();
			});
		}
	});
</script>

<a href="/" class="text-sm text-slate-400 hover:text-slate-200">← Libraries</a>
<h1 class="mt-2 text-3xl font-bold">{library?.title ?? 'Library'}</h1>
{#if library}
	<p class="mt-1 text-sm text-slate-400">
		{library.type === 'movie' ? 'Movies' : 'TV shows'} · {library.language || 'unknown language'}
	</p>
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
			<span class="opacity-70">{t.value === '' ? allCount : (counts[t.value] ?? 0)}</span>
		</button>
	{/each}
	<input bind:value={query} oninput={onSearch} placeholder="Filter by title" aria-label="Filter by title"
		class="ml-auto w-56 rounded-lg border border-slate-700 bg-slate-900 px-3 py-1.5 text-sm" />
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
				<div class="min-w-0 flex-1">
					<span class="font-medium">{it.title}</span>
					{#if it.year}<span class="text-slate-400"> ({it.year})</span>{/if}
					{#if it.type === 'collection'}
						<span class="ml-1 rounded bg-slate-800 px-1.5 py-0.5 text-xs text-slate-400">collection</span>
					{/if}
				</div>
				<span class="rounded px-2 py-0.5 text-xs {badge[it.link.status]}">
					{statusLabel[it.link.status]}{it.link.source === 'manual' ? ' · manual' : ''}
				</span>
				{#if it.link.url}
					<a href={it.link.url} target="_blank" rel="noopener"
						class="text-sm text-amber-400 hover:underline">TMDB {it.link.id} ↗</a>
				{/if}
				<button class="rounded-lg border border-slate-700 px-2.5 py-1 text-sm hover:bg-slate-800"
					onclick={() => (open = open === it.rating_key ? null : it.rating_key)}>
					{open === it.rating_key ? 'Close' : it.link.status === 'linked' ? 'Change' : 'Match'}
				</button>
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
