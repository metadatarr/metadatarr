<script lang="ts">
	import Mascot from '#lib/components/Mascot.svelte';
	import { api, type SubtitleOverviewRow, type SyncCheck } from '#lib/api.ts';

	// Subtitle studio overview (#105): every movie, whether it has a subtitle in
	// its library's language, and how well that subtitle is synced with the
	// reference track. Only external tracks are scored; checks run on a click.
	type State = 'missing' | 'desync' | 'unchecked' | 'synced' | 'not_evaluated' | 'error';
	type Tab = 'attention' | State | 'all';

	let rows = $state<SubtitleOverviewRow[]>([]);
	let threshold = $state(80);
	let error = $state<string | null>(null);
	let loading = $state(true);
	let library = $state('');
	let tab = $state<Tab>('attention');
	let query = $state('');
	let sort = $state<'title' | 'score'>('score');
	let limit = $state(100);

	async function load() {
		try {
			const r = await api<{ items: SubtitleOverviewRow[]; threshold: number }>('GET', '/api/subtitles');
			rows = r.items;
			threshold = r.threshold;
		} catch (e) {
			error = (e as Error).message;
		} finally {
			loading = false;
		}
	}
	load();

	function stateOf(r: SubtitleOverviewRow): State {
		const c = r.check;
		if (!r.has_lang && (!c || c.status === 'missing')) return 'missing';
		if (!c) return 'unchecked';
		switch (c.status) {
			case 'checked':
				return c.score < threshold ? 'desync' : 'synced';
			case 'missing':
				return 'missing';
			case 'error':
				return 'error';
			default:
				return 'not_evaluated';
		}
	}
	const attention: State[] = ['missing', 'desync', 'unchecked', 'error'];
	const inLibrary = $derived(rows.filter((r) => !library || r.library_key === library));
	const counts = $derived(
		inLibrary.reduce((acc, r) => ((acc[stateOf(r)] = (acc[stateOf(r)] ?? 0) + 1), acc), {} as Record<State, number>)
	);
	const tabs = $derived<{ value: Tab; label: string; hint: string }[]>([
		{ value: 'attention', label: 'Needs attention', hint: 'Missing, out of sync, unchecked or failed' },
		{ value: 'missing', label: 'Missing', hint: 'No subtitle in the library language' },
		{ value: 'desync', label: 'Out of sync', hint: `External subtitle scoring below ${threshold} %` },
		{ value: 'unchecked', label: 'Unchecked', hint: 'Has a subtitle in the library language, not checked yet' },
		{ value: 'synced', label: 'In sync', hint: `External subtitle scoring ${threshold} % or more` },
		{ value: 'not_evaluated', label: 'Not evaluated', hint: 'Embedded, image or forced only, or no reference track' },
		{ value: 'all', label: 'All', hint: 'Every movie' }
	]);
	const tabCount = (t: Tab) =>
		t === 'all' ? inLibrary.length : t === 'attention' ? attention.reduce((n, s) => n + (counts[s] ?? 0), 0) : (counts[t] ?? 0);
	const libraries = $derived([...new Map(rows.map((r) => [r.library_key, r.library_title])).entries()]);
	const shown = $derived(
		inLibrary
			.filter((r) => tab === 'all' || (tab === 'attention' ? attention.includes(stateOf(r)) : stateOf(r) === tab))
			.filter((r) => !query || r.title.toLowerCase().includes(query.toLowerCase()))
			.toSorted((a, b) => (sort === 'score' ? rank(a) - rank(b) : 0) || a.title.localeCompare(b.title))
	);
	// Worst first: missing, then by score, then unchecked and the rest.
	function rank(r: SubtitleOverviewRow) {
		const s = stateOf(r);
		if (s === 'missing') return -1;
		if (s === 'desync' || s === 'synced') return r.check!.score;
		return s === 'error' ? 200 : s === 'unchecked' ? 300 : 400;
	}

	// Checks: two at a time, from a click; each one reads two tracks from Plex.
	let queue = $state<string[]>([]);
	let running = $state(new Set<string>());
	let done = $state(0);
	let total = $state(0);
	function check(keys: string[]) {
		const added = keys.filter((k) => !queue.includes(k) && !running.has(k));
		queue = [...queue, ...added];
		total += added.length;
		pump();
	}
	function pump() {
		while (running.size < 2 && queue.length) {
			const key = queue[0];
			queue = queue.slice(1);
			running = new Set([...running, key]);
			api<{ check: SyncCheck }>('POST', `/api/items/${key}/subtitles/sync`)
				.then((r) => {
					const row = rows.find((x) => x.rating_key === key);
					if (row) row.check = r.check;
				})
				.catch((e) => (error = `${rows.find((x) => x.rating_key === key)?.title ?? key}: ${(e as Error).message}`))
				.finally(() => {
					running.delete(key);
					running = new Set(running);
					done++;
					if (!queue.length && !running.size) done = total = 0;
					pump();
				});
		}
	}
	const stop = () => ((total -= queue.length), (queue = []));
	const toCheck = $derived(shown.filter((r) => stateOf(r) === 'unchecked').map((r) => r.rating_key));

	const badge: Record<State, { icon: string; label: string; cls: string }> = {
		missing: { icon: '✗', label: 'Missing', cls: 'bg-cherry' },
		desync: { icon: '⚠', label: 'Out of sync', cls: 'bg-cherry' },
		unchecked: { icon: '?', label: 'Unchecked', cls: 'bg-paper text-ink' },
		synced: { icon: '✓', label: 'In sync', cls: 'bg-grass' },
		not_evaluated: { icon: '–', label: 'Not evaluated', cls: 'bg-paper text-ink' },
		error: { icon: '!', label: 'Check failed', cls: 'bg-sun' }
	};
	const why: Record<string, string> = {
		not_external: 'image, forced or unreadable only',
		no_reference: 'no readable reference track'
	};
</script>

<svelte:head><title>Subtitle studio · Metadatarr</title></svelte:head>

<h1 class="text-3xl font-bold">Subtitle studio</h1>
<p class="mt-2 max-w-2xl text-muted">
	Movies without a subtitle in their library's language, and how well their external subtitle is synced with
	the reference track (English by default). Embedded and image subtitles can't be read through Plex, so they
	aren't scored. A subtitle scoring below {threshold} % is out of sync; the studio can re-time it.
</p>

<div class="mt-6 flex flex-wrap items-center gap-2 text-sm">
	<select bind:value={library} aria-label="Library" class="input-sticker px-2 py-1.5" onchange={() => (limit = 100)}>
		<option value="">All movie libraries</option>
		{#each libraries as [key, title] (key)}<option value={key}>{title}</option>{/each}
	</select>
	<input bind:value={query} type="search" placeholder="Search a title" aria-label="Search a title" class="input-sticker px-2 py-1.5" />
	<select bind:value={sort} aria-label="Sort" class="input-sticker px-2 py-1.5">
		<option value="score">Worst first</option>
		<option value="title">Title</option>
	</select>
	<span class="ml-auto flex items-center gap-2">
		{#if total}
			<span aria-live="polite">Checking {done} / {total}…</span>
			<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={stop}>Stop</button>
		{:else}
			<button type="button" class="btn-sticker px-3 py-1 font-semibold" disabled={!toCheck.length} onclick={() => check(toCheck)}
				title="Reads each subtitle and its reference from Plex (read only)">
				{toCheck.length ? `Check sync of ${toCheck.length} unchecked` : 'All checked'}
			</button>
		{/if}
	</span>
</div>

<div class="mt-4 flex flex-wrap gap-2" role="tablist">
	{#each tabs as t (t.value)}
		<button role="tab" aria-selected={tab === t.value} title={t.hint} class="tab-sticker px-3 py-1 text-sm"
			onclick={() => ((tab = t.value), (limit = 100))}>
			{t.label} <span class="opacity-70">{tabCount(t.value)}</span>
		</button>
	{/each}
</div>

{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}

{#if loading}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !rows.length}
	<p class="mt-6 card-sticker p-6 text-center">No movies yet: scan a movie library first.</p>
{:else if !shown.length}
	<div class="mt-8 card-sticker p-6 text-center">
		<Mascot mood="happy" class="mx-auto h-16 w-16" />
		<p class="mt-2 text-lg font-semibold">Nothing in this group</p>
	</div>
{:else}
	<div class="mt-4 overflow-x-auto card-sticker">
		<table class="w-full text-sm">
			<thead class="text-left text-xs text-muted">
				<tr>
					<th class="p-2">Title</th>
					<th class="p-2">Subtitle</th>
					<th class="p-2">Sync quality</th>
					<th class="hidden p-2 md:table-cell">After auto-alignment</th>
					<th class="p-2"><span class="sr-only">Actions</span></th>
				</tr>
			</thead>
			<tbody>
				{#each shown.slice(0, limit) as r (r.rating_key)}
					{@const s = stateOf(r)}
					{@const c = r.check}
					<tr class="border-t-2 border-line/15 align-middle">
						<td class="p-2">
							<a href="/items/{r.rating_key}" class="font-semibold hover:underline">{r.title}</a>
							<span class="text-muted">{r.year || ''}</span>
							{#if !library && libraries.length > 1}<span class="block text-xs text-muted">{r.library_title}</span>{/if}
						</td>
						<td class="p-2">
							<span class="font-mono">{r.lang}</span>
							{#if c?.stream_title}<span class="block max-w-48 truncate text-xs text-muted" title={c.stream_title}>{c.stream_title}</span>{/if}
						</td>
						<td class="p-2">
							<span class="badge-sticker inline-block whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-semibold {badge[s].cls}">
								{badge[s].icon} {s === 'desync' || s === 'synced' ? `${c!.score} %` : badge[s].label}
							</span>
							{#if s === 'not_evaluated' && c}<span class="block text-xs text-muted">{why[c.status] ?? ''}</span>{/if}
						</td>
						<td class="hidden p-2 md:table-cell">
							{#if c?.status === 'checked'}
								<span class={c.aligned_score >= threshold ? 'text-ok' : 'text-danger'}>{c.aligned_score} %</span>
								<span class="block text-xs text-muted">{c.fit}</span>
							{:else}<span class="text-muted">—</span>{/if}
						</td>
						<td class="p-2 text-right whitespace-nowrap">
							{#if s !== 'missing'}
								<button type="button" class="rounded border border-line px-2 py-0.5 text-xs disabled:opacity-50"
									disabled={running.has(r.rating_key) || queue.includes(r.rating_key)} onclick={() => check([r.rating_key])}>
									{running.has(r.rating_key) ? 'Checking…' : c ? 'Re-check' : 'Check'}
								</button>
							{/if}
							<a href="/items/{r.rating_key}/subtitles/{r.lang}" class="btn-sticker ml-1 inline-block px-2 py-0.5 text-xs font-semibold">
								{s === 'missing' ? 'Add' : s === 'desync' ? 'Fix' : 'Open'} in studio
							</a>
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
	{#if shown.length > limit}
		<button type="button" class="btn-sticker mt-3 bg-card px-3 py-1 text-sm text-ink" onclick={() => (limit += 200)}>
			Show more ({shown.length - limit} left)
		</button>
	{/if}
{/if}
