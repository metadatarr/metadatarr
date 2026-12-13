<script lang="ts">
	import { goto } from '$app/navigation';
	import { onDestroy } from 'svelte';
	import { listParams } from '#lib/nav.svelte.ts';
	import PlanSheet, { type PlanItem, type PlanMode } from '#lib/components/PlanSheet.svelte';
	import DeleteExternalDialog from '#lib/components/DeleteExternalDialog.svelte';
	import { langName } from '#lib/flags.ts';
	import { api, episodeCode, type SubtitleBatch, type SubtitleOverviewRow, type SubtitleState } from '#lib/api.ts';

	// One list (#96, storyboard 01a): what is left to fix, what the running batch
	// does, what waits for review, and one row per show or movie with one action.
	// Today's table is "All tracks" (/subtitles/all).
	let rows = $state<SubtitleOverviewRow[]>([]);
	let batch = $state<SubtitleBatch['batch'] | null>(null);
	let error = $state<string | null>(null);
	let loading = $state(true);
	const params = listParams('subtitle-list');
	let library = $state(params.get('library'));
	let query = $state(params.get('q'));
	$effect(() => params.save({ library, q: query.trim() }, {}));

	async function load() {
		try {
			const [r, b] = await Promise.all([
				api<{ items: SubtitleOverviewRow[] }>('GET', '/api/subtitles'),
				api<SubtitleBatch>('GET', '/api/subtitles/batch')
			]);
			rows = r.items;
			batch = b.batch;
		} catch (e) {
			error = (e as Error).message;
		} finally {
			loading = false;
		}
	}
	load();
	let timer: ReturnType<typeof setInterval> | undefined;
	$effect(() => {
		clearInterval(timer);
		if (batch?.state === 'running' || rows.some((r) => r.state === 'in_progress')) timer = setInterval(load, 10000);
	});
	onDestroy(() => clearInterval(timer));

	const fixable: SubtitleState[] = ['missing', 'missing_audio', 'desync', 'error'];
	const synced = (s: SubtitleState) => s === 'synced' || s === 'validated';
	const inLibrary = $derived(rows.filter((r) => !library || r.library_key === library));
	const libraries = $derived([...new Map(rows.map((r) => [r.library_key, r.library_title])).entries()]);
	const skipped = $derived(inLibrary.filter((r) => r.state === 'skipped_audio').length);
	const toFix = $derived(inLibrary.filter((r) => fixable.includes(r.state)).length);
	const inSync = $derived(inLibrary.filter((r) => synced(r.state)).length);
	const langs = $derived([...new Set(inLibrary.map((r) => r.lang))]);
	const ready = $derived(inLibrary.filter((r) => r.state === 'ready'));
	const readyAI = $derived(ready.filter((r) => r.work?.kind === 'ai').length);

	// The batch: what it is getting, what it wrote, what it left for review.
	const counts = $derived.by(() => {
		const it = batch?.items ?? [];
		return {
			getting: it.filter((x) => x.status === 'pending').length,
			written: it.filter((x) => x.status === 'written' || x.status === 'kept').length,
			forYou: it.filter((x) => (x.status === 'ready' || x.status === 'poor') && !x.saved_at).length,
			skipped: it.filter((x) => x.status === 'skipped').length
		};
	});

	// To do: one row per show (its episodes to fix) or movie, worst first.
	type Group = { key: string; title: string; show: boolean; rows: SubtitleOverviewRow[]; fix: SubtitleOverviewRow[]; noRef: boolean };
	const groups = $derived.by(() => {
		const m = new Map<string, Group>();
		for (const r of inLibrary) {
			const key = r.type === 'episode' ? `show:${r.show_key}` : r.rating_key;
			let g = m.get(key);
			if (!g) m.set(key, (g = { key, title: r.type === 'episode' ? (r.show_title ?? '') : r.title, show: r.type === 'episode', rows: [], fix: [], noRef: false }));
			g.rows.push(r);
			if (fixable.includes(r.state)) g.fix.push(r);
			if (r.state === 'missing_no_ref') g.noRef = true;
		}
		const q = query.trim().toLowerCase();
		return [...m.values()]
			.filter((g) => (g.fix.length || (!g.show && g.noRef)) && (!q || g.title.toLowerCase().includes(q)))
			.toSorted((a, b) => b.fix.length - a.fix.length || Number(a.noRef) - Number(b.noRef) || a.title.localeCompare(b.title));
	});

	function detail(g: Group): string {
		if (g.show) {
			const seasons = [...new Set(g.fix.map((r) => r.season_index ?? 0))].toSorted((a, b) => a - b);
			const span = seasons.length === 1 ? `season ${seasons[0]}` : `seasons ${seasons[0]}–${seasons.at(-1)}`;
			const missing = g.fix.filter((r) => r.state.startsWith('missing')).length;
			const parts = [missing && `${missing} missing`, g.fix.length - missing && `${g.fix.length - missing} out of sync`].filter(Boolean);
			return `Show · ${span} · ${parts.join(', ')}`;
		}
		const r = g.rows[0];
		const what = {
			missing: `no ${langName(r.lang)} subtitle`,
			missing_audio: `no ${langName(r.lang)} subtitle (the audio is ${langName(r.lang)})`,
			desync: `out of sync, ${r.check?.score ?? 0} %`,
			error: "the sync couldn't be measured",
			missing_no_ref: 'no reference to time it against'
		} as Partial<Record<SubtitleState, string>>;
		return `Movie${r.year ? ` · ${r.year}` : ''} · ${what[r.state] ?? r.state}`;
	}
	function badge(g: Group): { text: string; cls: string } {
		if (!g.fix.length) return { text: 'No reference', cls: 'bg-paper' };
		if (g.show) return { text: `${g.fix.length} to fix`, cls: 'bg-cherry' };
		const r = g.fix[0];
		if (r.state === 'desync') return { text: `${r.check?.score ?? 0} %`, cls: 'bg-sun' };
		if (r.state === 'error') return { text: 'Not measured', cls: 'bg-sun' };
		return { text: 'Missing', cls: r.state === 'missing_audio' ? 'bg-sun' : 'bg-cherry' };
	}
	const studio = (r: SubtitleOverviewRow) => `/items/${r.rating_key}/subtitles/${r.lang}`;

	// Selection: whole rows; the bar acts on every item to fix in them.
	let selected = $state(new Set<string>());
	let last = -1;
	function pick(i: number, e: MouseEvent) {
		const on = !selected.has(groups[i].key);
		const next = new Set(selected);
		const [a, b] = e.shiftKey && last >= 0 ? [Math.min(last, i), Math.max(last, i)] : [i, i];
		for (let k = a; k <= b; k++) if (groups[k].fix.length) on ? next.add(groups[k].key) : next.delete(groups[k].key);
		selected = next;
		last = i;
	}
	const picked = $derived(groups.filter((g) => selected.has(g.key)));
	const pickedItems = $derived(picked.flatMap((g) => g.fix));
	const unit = (n: number, show: boolean) => `${n} ${show ? 'episode' : 'item'}${n === 1 ? '' : 's'}`;

	// The plan sheet.
	let plan = $state<{ title: string; subtitle: string; items: PlanItem[]; mode: PlanMode } | null>(null);
	const asPlan = (r: SubtitleOverviewRow): PlanItem => ({
		rating_key: r.rating_key, lang: r.lang, state: r.state,
		label: r.type === 'episode' ? `${r.show_title} ${episodeCode(r)}` : r.title
	});
	function openPlan(gs: Group[], mode: PlanMode = 'ai_checks') {
		const items = gs.flatMap((g) => g.fix);
		const shows = gs.every((g) => g.show);
		plan = {
			title: mode === 'translate' ? `✦ Translate with AI · ${unit(items.length, shows)}` : `Find subtitles · ${unit(items.length, shows)}`,
			subtitle: gs.length === 1 ? (gs[0].show ? `${gs[0].title} · ${detail(gs[0]).split(' · ')[1]}` : gs[0].title) : `${gs.length} ${shows ? 'shows' : 'titles'} · ${unit(items.length, shows)}`,
			items: items.map(asPlan),
			mode
		};
	}

	// A show's row opens in place on its episodes to fix (#115, storyboard 03a).
	let open = $state(new Set<string>());
	function toggleOpen(key: string) {
		const next = new Set(open);
		if (!next.delete(key)) next.add(key);
		open = next;
	}
	function epState(r: SubtitleOverviewRow): { text: string; cls: string } {
		switch (r.state) {
			case 'desync': return { text: `Out of sync · ${r.check?.score ?? 0} %`, cls: 'bg-sun' };
			case 'error': return { text: "Couldn't measure its sync", cls: 'bg-paper' };
			case 'missing_audio': return { text: `No subtitle (${langName(r.lang)} audio)`, cls: 'bg-sun' };
			default: return { text: 'No subtitle', cls: 'bg-cherry' };
		}
	}

	// An item Plex holds more than once (#117): its external tracks per file, "French ×2".
	function tracksOf(langs: string[]): string {
		if (!langs.length) return 'No external subtitle';
		const n = new Map<string, number>();
		for (const l of langs) n.set(l, (n.get(l) ?? 0) + 1);
		return 'External: ' + [...n].map(([l, k]) => `${langName(l)}${k > 1 ? ` ×${k}` : ''}`).join(', ');
	}

	// Delete external subtitles… (#115): counts first, deletes after the red button.
	let deleting = $state<{ keys: string[]; lang: string; unit: string } | null>(null);
	// Re-check: queued on the server, measured in the background.
	let measuring = $state(0);
	async function recheck() {
		error = null;
		try {
			measuring = ((await api<{ measuring: string[] }>('POST', '/api/subtitles/recheck', { keys: pickedItems.map((r) => r.rating_key) })).measuring ?? []).length;
			selected = new Set();
		} catch (e) {
			error = (e as Error).message;
		}
	}
</script>

<svelte:head><title>Subtitles · Metadatarr</title></svelte:head>

<div class="flex flex-wrap items-end justify-between gap-4">
	<div>
		<h1 class="text-3xl font-semibold">Subtitles</h1>
		{#if !loading}
			<div class="mt-2 flex flex-wrap items-center gap-3 text-sm">
				<span class="font-semibold">{toFix} to fix</span>
				<div class="h-3 w-48 overflow-hidden rounded-full border-2 border-line bg-card" role="progressbar" aria-valuemin="0"
					aria-valuemax={inLibrary.length} aria-valuenow={inSync} aria-label="In sync">
					<div class="h-full bg-grass" style="width:{inLibrary.length ? (inSync / inLibrary.length) * 100 : 0}%"></div>
				</div>
				<span class="text-muted">{inSync} of {inLibrary.length} in sync{langs.length === 1 ? ` in ${langName(langs[0])}` : ''}</span>
			</div>
		{/if}
	</div>
	<div class="flex flex-wrap items-center gap-3 text-sm">
		{#if batch?.items.length}
			<a href="/subtitles/batch" class="rounded-full border-2 border-line bg-card px-3 py-1 hover:bg-sun/30">
				{batch?.mode === 'ai_checks' ? '✦ ' : ''}{batch?.state === 'paused' ? 'Paused' : counts.getting ? `Getting ${counts.getting}` : 'Done'}
				· {counts.written} written to Plex · {counts.forYou} for you{counts.skipped ? ` · ${counts.skipped} not found` : ''}
			</a>
		{/if}
		{#if skipped}
			<span class="rounded-full border-2 border-line bg-sky/30 px-3 py-1" data-testid="skipped-pill">
				{skipped} video{skipped === 1 ? '' : 's'} skipped: audio in the library language ·
				<a href="/subtitles/all" class="font-semibold underline">See them</a> · <a href="/settings" class="font-semibold underline">Settings</a>
			</span>
		{/if}
		<a href="/subtitles/all" class="btn-sticker bg-card px-3 py-1 text-ink">All tracks</a>
	</div>
</div>

{#if error}<p class="mt-4 text-danger" role="alert">{error}</p>{/if}

{#if ready.length}
	<section class="mt-6 flex flex-wrap items-center gap-4 card-sticker bg-sky/30 p-4">
		<div class="flex-1">
			<b class="text-lg">{ready.length} need{ready.length === 1 ? 's' : ''} your eyes</b>
			<span class="block text-sm text-muted">
				{[ready.length - readyAI && `${ready.length - readyAI} download${ready.length - readyAI === 1 ? '' : 's'} to check`,
					readyAI && `${readyAI} AI translation${readyAI === 1 ? '' : 's'}`].filter(Boolean).join(' · ')}
			</span>
		</div>
		<a href="/subtitles/review" class="btn-sticker px-5 py-2 font-semibold">Review</a>
	</section>
{/if}

<div class="mt-8 flex flex-wrap items-end justify-between gap-3">
	<h2 class="text-2xl font-semibold">To do</h2>
	<div class="flex flex-wrap items-center gap-3 text-sm">
		{#if libraries.length > 1}
			<label class="flex items-center gap-2">Library
				<select bind:value={library} class="rounded-lg border-2 border-line bg-card px-2 py-1">
					<option value="">All</option>
					{#each libraries as [k, t] (k)}<option value={k}>{t}</option>{/each}
				</select>
			</label>
		{/if}
		<input bind:value={query} type="search" aria-label="Search" placeholder="Search a title or show"
			class="w-64 rounded-lg border-2 border-line bg-card px-3 py-1" />
	</div>
</div>

{#if loading}
	<p class="mt-4 text-muted">Loading…</p>
{:else if !groups.length}
	<p class="mt-4 card-sticker p-4">{query ? 'Nothing matches.' : 'Nothing to fix: every subtitle is there and in sync. 🎉'}</p>
{:else}
	<div class="mt-3 card-sticker p-0">
		{#if selected.size}
			<div class="sticky top-0 z-10 flex flex-wrap items-center gap-3 rounded-t-[inherit] border-b-2 border-line px-4 py-2 text-sm" style="background: color-mix(in srgb, var(--color-sun) 40%, var(--color-card))" role="toolbar" aria-label="Selected">
				<b>{picked.length} selected · {unit(pickedItems.length, picked.every((g) => g.show))}</b>
				<span class="flex-1"></span>
				<button type="button" class="btn-sticker px-3 py-1 font-semibold" onclick={() => openPlan(picked)}>Find subtitles ({pickedItems.length})…</button>
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => openPlan(picked, 'translate')}>✦ Translate with AI…</button>
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => (deleting = { keys: pickedItems.map((r) => r.rating_key), lang: pickedItems[0].lang, unit: picked.every((g) => g.show) ? 'episode' : 'item' })}>Delete external subtitles…</button>
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={recheck}>Re-check</button>
				<button type="button" class="px-2 underline" onclick={() => (selected = new Set())}>Clear</button>
			</div>
		{/if}
		<ul>
			{#each groups as g, i (g.key)}
				{@const b = badge(g)}
				{@const opened = g.show && open.has(g.key)}
				<li class="border-b border-line/20 last:border-b-0 {selected.has(g.key) ? 'bg-sun/15' : ''}">
					<!-- On a phone the badge and the button go to a second line, under the title. -->
					<div class="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-4 py-2.5 sm:flex-nowrap">
						<input type="checkbox" aria-label="Select {g.title}" checked={selected.has(g.key)} disabled={!g.fix.length}
							onclick={(e) => pick(i, e)} />
						{#if g.show}
							<button type="button" class="w-4 text-muted" aria-expanded={opened} aria-label="{opened ? 'Close' : 'Open'} {g.title}"
								onclick={() => toggleOpen(g.key)}>{opened ? '▾' : '▸'}</button>
						{:else}<span class="w-4"></span>{/if}
						<img src="/api/items/{g.show ? g.rows[0].show_key : g.rows[0].rating_key}/image/poster?w=80" alt="" loading="lazy" width="32" height="48"
							class="h-12 w-8 rounded border-2 border-line object-cover" onerror={(e) => ((e.currentTarget as HTMLElement).style.visibility = 'hidden')} />
						<div class="min-w-0 flex-1">
							{#if g.show}
								<button type="button" class="text-left font-semibold hover:underline" onclick={() => toggleOpen(g.key)}>{g.title}</button>
							{:else}
								<a href={studio(g.rows[0])} class="font-semibold hover:underline">{g.title}</a>
								{@const vs = g.rows[0].versions ?? []}
								{#if vs.length > 1}<span class="ml-1 rounded-full border border-line bg-sky/40 px-2 text-xs" title={vs.map((v) => `${v.resolution || 'version'}: ${tracksOf(v.external)}`).join('\n')}>{vs.length} versions · {vs.map((v) => v.resolution).filter(Boolean).join(' / ')}</span>{/if}
							{/if}
							<span class="block truncate text-sm text-muted">{detail(g)}</span>
						</div>
						<div class="flex w-full items-center gap-3 pl-7 sm:contents">
						<span class="badge-sticker whitespace-nowrap rounded-full px-2.5 py-0.5 text-xs font-semibold {b.cls}">{b.text}</span>
						{#if g.fix.length}
							<button type="button" class="btn-sticker whitespace-nowrap px-3 py-1 font-semibold" onclick={() => openPlan([g])}>Find subtitles{g.fix.length > 1 ? ` (${g.fix.length})` : ''}…</button>
						{:else}
							<button type="button" class="btn-sticker w-24 bg-card px-3 py-1 text-ink" onclick={() => goto(studio(g.rows[0]))}>Open</button>
						{/if}
						</div>
					</div>
					{#if opened}
						<ul class="border-t border-line/20 bg-paper/50 pb-1" aria-label="Episodes of {g.title} to fix">
							{#each g.fix.toSorted((a, b) => (a.season_index ?? 0) - (b.season_index ?? 0) || (a.episode_index ?? 0) - (b.episode_index ?? 0)) as r (r.rating_key)}
								{@const st = epState(r)}
								{@const vs = r.versions ?? []}
								<li class="flex items-center gap-3 py-1.5 pr-4 pl-10 text-sm sm:pl-[5.75rem]">
									<span class="w-16 shrink-0 font-mono text-xs text-muted">{episodeCode(r)}</span>
									<a href={studio(r)} class="min-w-0 flex-1 truncate hover:underline">{r.title}
										{#if vs.length > 1}<span class="ml-2 rounded-full border border-line bg-sky/40 px-2 text-xs" title="Plex holds {vs.length} files of this episode">{vs.length} versions{vs[0].resolution ? ` · ${vs[0].resolution}` : ''}</span>{/if}</a>
									<span class="hidden w-44 truncate text-xs text-muted sm:block">{vs.length > 1 ? tracksOf(vs[0].external) : r.external.length ? `External: ${r.external.map(langName).join(', ')}` : 'No external subtitle'}</span>
									<a href={studio(r)} class="badge-sticker whitespace-nowrap rounded-full px-2.5 py-0.5 text-xs font-semibold {st.cls}">{st.text}</a>
								</li>
								{#each vs.slice(1) as v, k (k)}
									<li class="flex items-center gap-3 py-1 pr-4 pl-10 text-sm sm:pl-[5.75rem]" aria-label="{r.title}, version {k + 2}">
										<span class="w-16 shrink-0"></span>
										<span class="min-w-0 flex-1 truncate"><span class="ml-0 rounded-full border border-line bg-paper px-2 text-xs">{v.resolution || `Version ${k + 2}`}</span></span>
										<span class="hidden w-44 truncate text-xs text-muted sm:block">{tracksOf(v.external)}</span>
										<span class="w-[7.5rem]"></span>
									</li>
								{/each}
							{/each}
						</ul>
					{/if}
				</li>
			{/each}
		</ul>
	</div>
	<p class="mt-2 text-sm text-muted">Most to fix first. A show opens on its episodes. Tick rows (Shift-click for a range) and the bar above acts on all of them; a row's own Find subtitles opens the plan for that show or movie.</p>
	{#if measuring}<p class="mt-1 text-sm text-muted" role="status">{measuring} queued for a re-check: measured in the background.</p>{/if}
{/if}

{#if plan}
	<PlanSheet title={plan.title} subtitle={plan.subtitle} items={plan.items} mode={plan.mode} onclose={() => (plan = null)} />
{/if}
{#if deleting}
	<DeleteExternalDialog keys={deleting.keys} lang={deleting.lang} unit={deleting.unit}
		ondone={() => { selected = new Set(); load(); }} onclose={() => (deleting = null)} />
{/if}
