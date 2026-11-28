<script lang="ts">
	import { goto } from '$app/navigation';
	import Mascot from '#lib/components/Mascot.svelte';
	import { flag, langName } from '#lib/flags.ts';
	import { api, episodeCode, type ApiError, type SubtitleOverviewRow, type SyncCheck } from '#lib/api.ts';

	// Subtitle studio overview (#105, #21): every movie and episode (grouped by
	// show and season), whether it has a subtitle in
	// its library's language, and how well that subtitle is synced with the
	// reference track. An embedded library-language subtitle counts as 100 %;
	// external ones are scored, from a click.
	// missing_audio: no subtitle, but the audio is in the library language (a warning, not an issue).
	type State = 'missing' | 'missing_audio' | 'desync' | 'unchecked' | 'synced' | 'no_reference' | 'forced_only' | 'error';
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
		if (!r.has_lang && (!c || c.status === 'missing')) return r.audio.includes(r.lang) ? 'missing_audio' : 'missing';
		if (!c) return 'unchecked';
		switch (c.status) {
			case 'checked':
				return c.score < threshold ? 'desync' : 'synced';
			case 'missing':
				return r.audio.includes(r.lang) ? 'missing_audio' : 'missing';
			case 'error':
				return 'error';
			case 'no_reference':
				return 'no_reference';
			default:
				return 'forced_only';
		}
	}
	const attention: State[] = ['missing', 'desync', 'unchecked', 'no_reference', 'error'];
	const inLibrary = $derived(rows.filter((r) => !library || r.library_key === library));
	const tabs = $derived<{ value: Tab; label: string; hint: string }[]>([
		{ value: 'attention', label: 'Needs attention', hint: 'No subtitle, out of sync, sync not measured yet, no reference to measure it with, or the measure failed.' },
		{ value: 'missing', label: 'No subtitle', hint: 'No subtitle in the library language: add one in the studio. Only a warning (yellow) when the audio is already in the library language.' },
		{ value: 'desync', label: 'Out of sync', hint: `The external subtitle scores below ${threshold} % against the reference: re-time it in the studio.` },
		{ value: 'unchecked', label: 'Not measured yet', hint: 'Has an external subtitle whose sync was never measured. Click Check: it reads the subtitle and a reference from Plex.' },
		{ value: 'synced', label: 'In sync', hint: `The subtitle is embedded in the file (in sync by design), or the external one scores ${threshold} % or more.` },
		{ value: 'no_reference', label: 'No reference', hint: 'Has an external subtitle, but no text subtitle in another language to measure it against (image subtitles like PGS cannot be read). Add one in Plex, e.g. an English .srt, then check again.' },
		{ value: 'forced_only', label: 'Forced only', hint: 'The only subtitle in the library language is forced (a few lines, for foreign dialogue): there is no full subtitle to measure.' },
		{ value: 'all', label: 'All', hint: 'Every movie and episode.' }
	]);
	// The No subtitle tab also lists the warnings.
	const inTab = (s: State, t: Tab) =>
		t === 'all' || (t === 'attention' ? attention.includes(s) : s === t || (t === 'missing' && s === 'missing_audio'));
	const tabCount = (t: Tab) => inLibrary.filter((r) => inTab(stateOf(r), t)).length;
	const libraries = $derived([...new Map(rows.map((r) => [r.library_key, r.library_title])).entries()]);
	// Episodes stay grouped by show and season (the server lists them in that
	// order, by episode number); the sort applies inside each group.
	const groupOf = (r: SubtitleOverviewRow) => (r.type === 'episode' ? `${r.show_key}/${r.season_key}` : '');
	const order = $derived(new Map(rows.map((r, i) => [r.rating_key, i])));
	const groupRank = $derived.by(() => {
		const m = new Map<string, number>();
		for (const r of rows) if (!m.has(groupOf(r))) m.set(groupOf(r), m.size);
		return m;
	});
	const matches = (r: SubtitleOverviewRow, q: string) =>
		r.title.toLowerCase().includes(q) || !!r.show_title?.toLowerCase().includes(q);
	const shown = $derived(
		inLibrary
			.filter((r) => inTab(stateOf(r), tab))
			.filter((r) => !query || matches(r, query.toLowerCase()))
			.toSorted((a, b) => groupRank.get(groupOf(a))! - groupRank.get(groupOf(b))! ||
				(sort === 'score' ? rank(a) - rank(b) : 0) || order.get(a.rating_key)! - order.get(b.rating_key)!)
	);
	const visible = $derived(shown.slice(0, limit));
	// Worst first: missing, then by score, then unchecked and the rest.
	function rank(r: SubtitleOverviewRow) {
		const s = stateOf(r);
		if (s === 'missing') return -1;
		if (s === 'missing_audio') return 250;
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
					if (row) {
						row.check = r.check;
						row.source = r.check.status !== 'checked' ? '' : r.check.fit === 'embedded' ? 'embedded' : 'external';
					}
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

	// Batch fix (#38): the No subtitle rows the filters show; drafts only, applied from the review list.
	async function fixMissing() {
		try {
			await api('POST', '/api/subtitles/batch', { keys: shown.map((r) => r.rating_key) });
			goto('/subtitles/batch');
		} catch (e) {
			if ((e as ApiError).status === 409 && (e as Error).message.includes('already running')) goto('/subtitles/batch');
			else error = (e as Error).message;
		}
	}
	// To check: sync never measured, or no subtitle and not yet known whether a new one has a reference.
	const isMissing = (s: State) => s === 'missing' || s === 'missing_audio';
	const noRef = (r: SubtitleOverviewRow) => r.check?.status === 'missing' && r.check.fit === 'no_reference';
	const needsCheck = (r: SubtitleOverviewRow) =>
		stateOf(r) === 'unchecked' || (isMissing(stateOf(r)) && !r.check?.reference_kind && !noRef(r));
	const toCheck = $derived(shown.filter(needsCheck).map((r) => r.rating_key));

	const badge: Record<State, { icon: string; label: string; cls: string }> = {
		missing: { icon: '✗', label: 'No subtitle', cls: 'bg-cherry' },
		missing_audio: { icon: '!', label: 'No subtitle', cls: 'bg-sun text-on-fill' },
		desync: { icon: '⚠', label: 'Out of sync', cls: 'bg-cherry' },
		unchecked: { icon: '?', label: 'Not measured', cls: 'bg-paper text-ink' },
		synced: { icon: '✓', label: 'In sync', cls: 'bg-grass' },
		no_reference: { icon: '?', label: 'No reference', cls: 'bg-sun text-on-fill' },
		forced_only: { icon: '–', label: 'Forced only', cls: 'bg-paper text-ink' },
		error: { icon: '!', label: 'Measure failed', cls: 'bg-sun text-on-fill' }
	};
	type Kind = 'audio' | 'embedded' | 'external';
	const isRef = (r: SubtitleOverviewRow, kind: Kind, l: string) =>
		r.check?.status === 'checked' && r.check.reference_kind === kind && r.check.reference_lang === l;
	// The library language and the reference first, then the rest; at most 4
	// shown so a long list stays narrow.
	function ordered(r: SubtitleOverviewRow, kind: Kind) {
		const weight = (l: string) => (l === r.lang ? 0 : isRef(r, kind, l) ? 1 : 2);
		const all = r[kind].toSorted((a, b) => weight(a) - weight(b));
		return { shown: all.slice(0, 4), hidden: all.slice(4) };
	}

</script>

<svelte:head><title>Subtitle studio · Metadatarr</title></svelte:head>

<h1 class="text-3xl font-bold">Subtitle studio</h1>
<p class="mt-2 max-w-2xl text-muted">
	Movies and episodes without a subtitle in their library's language, and how well their external subtitle is synced with
	the reference track (English by default). An embedded subtitle in the library language is part of the file,
	so it counts as 100 %. A subtitle scoring below {threshold} % is out of sync; the studio can re-time it.
</p>

<div class="mt-6 flex flex-wrap items-center gap-2 text-sm">
	<select bind:value={library} aria-label="Library" class="input-sticker px-2 py-1.5" onchange={() => (limit = 100)}>
		<option value="">All libraries</option>
		{#each libraries as [key, title] (key)}<option value={key}>{title}</option>{/each}
	</select>
	<input bind:value={query} type="search" placeholder="Search a title or show" aria-label="Search a title or show" class="input-sticker px-2 py-1.5" />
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
				{toCheck.length ? `Check ${toCheck.length} not measured` : 'All checked'}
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
<p class="mt-2 text-sm text-muted">{tabs.find((t) => t.value === tab)?.hint}</p>
{#if tab === 'missing'}
	<p class="mt-2 text-sm">
		<button type="button" class="btn-sticker px-3 py-1 font-semibold" disabled={!shown.length} onclick={fixMissing}
			title="Prepares a draft for each item shown from OpenSubtitles.com, in the background; nothing is written to Plex until you apply them">
			Fix missing subtitles… ({shown.length})
		</button>
		<a href="/subtitles/batch" class="ml-2 text-muted underline">Review the last batch</a>
	</p>
{/if}

{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}

{#if loading}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !rows.length}
	<p class="mt-6 card-sticker p-6 text-center">No movies or episodes yet: scan a library first.</p>
{:else if !shown.length}
	<div class="mt-8 card-sticker p-6 text-center">
		<Mascot mood="happy" class="mx-auto h-16 w-16" />
		<p class="mt-2 text-lg font-semibold">Nothing in this group</p>
	</div>
{:else}
	<p class="mt-4 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted">
		<span><span class="rounded border border-line bg-sun px-1 py-0.5 font-bold text-on-fill">{flag('fr')}</span> scored track (library language)</span>
		<span><span class="rounded border border-dashed border-current px-1 py-0.5">{flag('en')}</span> reference track it is compared with</span>
		<span>An embedded subtitle is in sync by design: 100 %, no reference.</span>
	</p>
	<div class="mt-2 overflow-x-auto card-sticker">
		<table class="w-full text-sm">
			<thead class="text-left text-xs text-muted">
				<tr>
					<th class="p-2">Title</th>
					<th class="p-2">Audio</th>
					<th class="p-2">Embedded subs</th>
					<th class="p-2">External subs</th>
					<th class="p-2">Sync quality</th>
					<th class="hidden p-2 md:table-cell">After auto-alignment</th>
					<th class="p-2"><span class="sr-only">Actions</span></th>
				</tr>
			</thead>
			<tbody>
				{#each visible as r, i (r.rating_key)}
					{@const s = stateOf(r)}
					{#if r.type === 'episode' && groupOf(r) !== (i ? groupOf(visible[i - 1]) : '')}
						<tr class="border-t-2 border-line/15 bg-line/5">
							<th colspan="7" class="p-2 text-left font-semibold">
								<a href="/items/{r.show_key}" class="hover:underline">{r.show_title}</a>
								<span class="mx-1 text-muted">·</span>
								<a href="/items/{r.season_key}" class="font-normal hover:underline">{r.season_index ? `Season ${r.season_index}` : 'Specials'}</a>
								{#if !library && libraries.length > 1}<span class="ml-2 text-xs font-normal text-muted">{r.library_title}</span>{/if}
							</th>
						</tr>
					{/if}
					{@const c = r.check}
					{@const studio = `/items/${r.rating_key}/subtitles/${r.lang}?from=subtitles`}
					<tr class="cursor-pointer border-t-2 border-line/15 align-middle hover:bg-line/5"
						onclick={(e) => !(e.target as Element).closest('a, button') && goto(studio)}>
						<td class="p-2">
							{#if r.type === 'episode'}
								<span class="text-xs text-muted">{episodeCode(r)}</span>
								<a href="/items/{r.rating_key}" class="font-semibold hover:underline">{r.title}</a>
							{:else}
								<a href="/items/{r.rating_key}" class="font-semibold hover:underline">{r.title}</a>
								<span class="text-muted">{r.year || ''}</span>
								{#if !library && libraries.length > 1}<span class="block text-xs text-muted">{r.library_title}</span>{/if}
							{/if}
						</td>
						{#each ['audio', 'embedded', 'external'] as const as kind (kind)}
							{@const list = ordered(r, kind)}
							<td class="p-2">
								<span class="flex max-w-32 flex-wrap gap-1 text-sm">
									{#each list.shown as l (l)}
										{@const scored = l === r.lang && r.source === kind}
										{@const ref = isRef(r, kind, l)}
										<span class="rounded border px-1 py-0.5
											{scored ? 'border-line bg-sun font-bold text-on-fill' : ref ? 'border-dashed border-current' : 'border-transparent'}
											{scored || ref || l === r.lang ? '' : 'opacity-60'}"
											title="{langName(l)} ({l}){scored ? ' · scored track' : ref ? ' · reference track the score compares with' : ''}">{flag(l)}</span>
									{:else}<span class="text-muted">—</span>{/each}
									{#if list.hidden.length}<span class="px-1 py-0.5 text-muted" title={list.hidden.join(', ')}>+{list.hidden.length}</span>{/if}
								</span>
								{#if r.source === kind && c?.stream_title}<span class="block max-w-32 truncate text-xs text-muted" title={c.stream_title}>{c.stream_title}</span>{/if}
							</td>
						{/each}
						<td class="p-2">
							<a href={studio} aria-label="Open the {r.lang} subtitle of {r.show_title ? `${r.show_title} ${episodeCode(r)}` : r.title} in the studio"
								class="badge-sticker inline-block whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-semibold {badge[s].cls}">
								{badge[s].icon} {flag(r.lang)} {s === 'desync' || s === 'synced' ? `${c!.score} %` : badge[s].label}
							</a>
							{#if isMissing(s)}
								{#if s === 'missing_audio'}<span class="block text-xs text-muted">{flag(r.lang)} audio: a warning only</span>{/if}
								{#if noRef(r)}<span class="block text-xs text-muted">no text subtitle to time a new one against</span>{/if}
							{:else if s === 'no_reference'}<span class="block text-xs text-muted">add a text subtitle in another language</span>
							{:else if r.source === 'embedded'}<span class="block text-xs text-muted">embedded: in sync by design</span>
							{:else if r.source === 'external'}<span class="block text-xs text-muted">
								external {flag(r.lang)} vs {c!.reference_lang ? `${c!.reference_kind} ${flag(c!.reference_lang)}` : 'reference (re-check to see which)'}</span>{/if}
						</td>
						<td class="hidden p-2 md:table-cell">
							{#if r.source === 'embedded'}<span class="text-muted">—</span>
							{:else if c?.status === 'checked'}
								<span class={c.aligned_score >= threshold ? 'text-ok' : 'text-danger'}>{c.aligned_score} %</span>
								<span class="block text-xs text-muted">{c.fit}</span>
							{:else}<span class="text-muted">—</span>{/if}
						</td>
						<td class="p-2 text-right whitespace-nowrap">
							{#if r.source !== 'embedded'}
								<button type="button" class="rounded border border-line px-2 py-0.5 text-xs disabled:opacity-50"
									disabled={running.has(r.rating_key) || queue.includes(r.rating_key)} onclick={() => check([r.rating_key])}>
									{running.has(r.rating_key) ? 'Checking…' : c ? 'Re-check' : 'Check'}
								</button>
							{/if}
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
