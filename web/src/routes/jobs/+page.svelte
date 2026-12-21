<script lang="ts">
	import { onDestroy } from 'svelte';
	import { goto } from '$app/navigation';
	import { keepScroll, listParams } from '#lib/nav.svelte.ts';
	import { api, usd, type AIJob, type AIJobList, type TranslatePlan } from '#lib/api.ts';
	import { listLine } from '#lib/calls.ts';

	// Jobs (#157, storyboard 10d): one row per job, never per file. A job is one of
	// four kinds, each with its own steps: a metadata batch (from a library's table),
	// an ✦ AI translation, Find subtitles and the ✦ AI check (from the subtitle list or
	// an item page). A job started from an item page is a batch of 1.
	type Kind = 'bulk' | 'translate' | 'find_subtitles' | 'ai_check' | 'import_subtitles';
	type State = 'running' | 'waiting' | 'done' | 'failed';
	type Row = {
		key: string;
		kind: Kind;
		lab: boolean;
		id: string; // "#12", or "—" for the Find subtitles run and the metadata batch
		title: string;
		items: number;
		step: string;
		progress: string;
		state: State;
		label: string; // the state as shown: "Uploaded", "In review"…
		href: string;
		cost: number | null;
		updated: string;
		until?: string;
		failed: number[]; // failed AI jobs, which can be retried
		estimated?: boolean; // the cost is a plan's estimate, not spent
		calls?: { text: string; warn: boolean } | null; // where its OpenRouter requests are (#199)
	};

	let data = $state<AIJobList | null>(null);
	let error = $state<string | null>(null);
	const params = listParams('jobs');
	// Old links: ?state=running|in_review|uploaded|failed|cancelled.
	const legacy: Record<string, State> = { in_review: 'waiting', ready: 'waiting', uploaded: 'done', cancelled: 'done' };
	let kind = $state<Kind | ''>(params.get('kind') as Kind | '');
	let stateFilter = $state<State | ''>((legacy[params.get('state')] ?? params.get('state')) as State | '');
	$effect(() => params.save({ kind, state: stateFilter }));
	const restoreScroll = keepScroll('jobs-scroll');
	let timer: ReturnType<typeof setTimeout> | undefined;

	async function load() {
		clearTimeout(timer);
		try {
			data = await api<AIJobList>('GET', '/api/jobs');
			error = null;
		} catch (e) {
			error = (e as Error).message;
		}
		if (data?.running || data?.plans?.some((p) => p.state !== 'priced')) timer = setTimeout(load, 5000);
	}
	load().then(restoreScroll);
	onDestroy(() => clearTimeout(timer));

	const stepNames: Record<string, string> = { prepare: 'Plan', translate: 'Translate', review: 'Translate · review', escalate: 'Translate · second look', ready: '✦ AI checks' };
	// The AI translations: jobs started together from one plan are one row.
	function translationRows(jobs: AIJob[]): Row[] {
		const groups = new Map<string, AIJob[]>();
		for (const j of jobs) {
			const k = j.batch ? `b:${j.batch}` : `j:${j.id}`;
			groups.set(k, [...(groups.get(k) ?? []), j]);
		}
		return [...groups.entries()].map(([key, js]) => {
			js = js.toSorted((a, b) => a.id - b.id);
			const running = js.filter((j) => j.state === 'running');
			const failed = js.filter((j) => j.state === 'failed');
			const uploaded = js.filter((j) => j.outcome === 'uploaded').length;
			const review = js.filter((j) => j.outcome === 'in_review').length;
			const n = js.length;
			let st: State, label: string, step: string, progress: string;
			if (running.length) {
				st = 'running';
				label = 'Running';
				const j = running[0];
				step = stepNames[j.step] ?? j.step;
				progress = n > 1 ? `${n - running.length} of ${n}` : j.step_total > 1 ? `${j.step_done} of ${j.step_total} requests` : '';
			} else {
				step = 'done';
				const parts = [uploaded && `${uploaded} uploaded`, review && `${review} in review`, failed.length && `${failed.length} failed`].filter(Boolean);
				progress = parts.join(' · ');
				if (n === 1 && js[0].checks_score !== undefined) progress += ` · AI checks ${js[0].checks_score}`;
				if (n === 1 && failed.length) progress = js[0].error || 'failed';
				if (review) [st, label] = ['waiting', 'In review'];
				else if (failed.length) [st, label] = ['failed', 'Failed'];
				else if (js.every((j) => j.state === 'cancelled')) [st, label] = ['done', 'Cancelled'];
				else if (uploaded) [st, label] = ['done', 'Uploaded'];
				else [st, label] = ['done', js[0].kind === 'subtitle_lab' ? 'Done' : 'Discarded'];
			}
			const href = n > 1 ? `/jobs/batch/${js[0].batch}` : `/jobs/${js[0].id}`;
			return {
				key, kind: 'translate', lab: js[0].kind === 'subtitle_lab', id: `#${js[0].id}`,
				title: n > 1 ? `${summary(js.map((j) => j.title || j.rating_key))} · ${n} items` : js[0].title || js[0].rating_key,
				items: n, step, progress, state: st, label, href,
				cost: js.reduce((c, j) => c + j.cost, 0), updated: js.map((j) => j.updated_at).toSorted().at(-1)!,
				failed: failed.map((j) => j.id),
				calls: listLine(js.map((j) => j.calls), running.length > 0, js[0].created_at, js.map((j) => j.updated_at).toSorted().at(-1)!)
			} satisfies Row;
		});
	}
	// "Show S01E02", "Show S01E05" → "Show"; else the first title and how many more.
	function summary(titles: string[]): string {
		const shows = new Set(titles.map((t) => t.replace(/\s+(?:[—-]\s+)?S\d+E\d+.*$/, '')));
		return shows.size === 1 ? [...shows][0] : `${titles[0]} and ${titles.length - 1} more`;
	}
	// The plans not started (#222, storyboard 18c): the "Plan" step of an ✦ AI translation, priced by the server.
	function planRows(plans: TranslatePlan[]): Row[] {
		return plans.map((p) => {
			const running = p.state === 'pricing' || p.state === 'starting';
			const titles = [...new Set(p.groups.map((g) => g.title))];
			const unit = p.groups.length && p.groups.every((g) => g.type === 'show') ? 'episodes' : 'items';
			return {
				key: `plan:${p.id}`, kind: 'translate', lab: false, id: 'Plan',
				title: `${titles.length ? (titles.length === 1 ? titles[0] : `${titles[0]} and ${titles.length - 1} more`) : '✦ AI translation'} · ${p.items} ${unit}`,
				items: p.items, step: p.state === 'starting' ? 'Starting' : 'Plan',
				progress: p.state === 'pricing' ? `${p.priced} / ${p.items} priced` : p.state === 'starting' ? 'making the jobs' : p.start?.over ? `Priced · over your ${usd(p.start.limit)} limit` : `Priced · ${p.items} ${unit}`,
				state: running ? 'running' : 'waiting', label: running ? 'Running' : 'Waiting for you', href: `/jobs/batch/${p.id}`,
				cost: p.total, estimated: true, updated: p.priced_at || p.created_at, failed: []
			} satisfies Row;
		});
	}
	const rows = $derived.by<Row[]>(() => {
		if (!data) return [];
		const others: Row[] = data.others.map((o) => ({
			key: o.kind, kind: o.kind, lab: false, id: '—', title: o.title.replace(/^(Find subtitles|✦ AI check|Import subtitles) · /, ''), items: o.items,
			step: o.state === 'running' ? (o.kind === 'bulk' ? (o.step.startsWith('applying') ? 'Write to Plex' : 'Prepare') : o.kind === 'ai_check' ? 'Measure · ✦ AI reads' : o.kind === 'import_subtitles' ? 'Upload to Plex' : 'Search & re-time') : o.waiting ? 'Your review' : 'done',
			progress: o.step, state: o.state === 'running' ? 'running' : o.waiting ? 'waiting' : 'done',
			label: o.state === 'running' ? (o.until ? 'Paused' : 'Running') : o.waiting ? 'Waiting for you' : 'Done',
			href: o.href, cost: null, updated: o.updated_at, until: o.until, failed: []
		}));
		return [...others, ...planRows(data.plans ?? []), ...translationRows(data.jobs)].toSorted((a, b) => b.updated.localeCompare(a.updated));
	});
	const kinds: { key: Kind | ''; label: string }[] = [
		{ key: '', label: 'All' },
		{ key: 'bulk', label: 'Metadata batch' },
		{ key: 'translate', label: '✦ AI translation' },
		{ key: 'find_subtitles', label: 'Find subtitles' },
		{ key: 'ai_check', label: '✦ AI check' },
		{ key: 'import_subtitles', label: 'Import subtitles' }
	];
	const states: { key: State | ''; label: string }[] = [
		{ key: '', label: 'All' },
		{ key: 'running', label: 'Running' },
		{ key: 'waiting', label: 'Waiting for you' },
		{ key: 'done', label: 'Done' },
		{ key: 'failed', label: 'Failed' }
	];
	const inKind = $derived(rows.filter((r) => !kind || r.kind === kind));
	const shown = $derived(inKind.filter((r) => !stateFilter || r.state === stateFilter));
	const kindLabel = (r: Row) => (r.lab ? 'Translation lab' : kinds.find((k) => k.key === r.kind)!.label);
	const badge: Record<State, string> = { running: 'bg-sky', waiting: 'bg-sun', done: 'bg-grass', failed: 'bg-cherry' };
	const ago = (at: string) => {
		const m = Math.round((Date.now() - new Date(at).getTime()) / 60000);
		return m < 1 ? 'just now' : m < 60 ? `${m} min ago` : m < 1440 ? `${Math.round(m / 60)} h ago` : new Date(at).toLocaleDateString();
	};
	// A row opens its job page, as its link would (Ctrl/⌘ or Shift: a new tab).
	function openRow(e: MouseEvent, href: string) {
		if ((e.target as Element).closest('a, button, label, input')) return;
		if (e.ctrlKey || e.metaKey || e.shiftKey) window.open(href, '_blank', 'noopener');
		else goto(href);
	}

	// Retry the failed AI jobs of the ticked rows (#150).
	let selected = $state<string[]>([]);
	let retrying = $state(false);
	let retryResult = $state<{ retried: number[]; skipped: number[] } | null>(null);
	const failedRows = $derived(shown.filter((r) => r.failed.length));
	$effect(() => {
		const keep = selected.filter((k) => failedRows.some((r) => r.key === k));
		if (keep.length !== selected.length) selected = keep;
	});
	const allFailed = $derived(failedRows.length > 0 && failedRows.every((r) => selected.includes(r.key)));
	const selectedIds = $derived(failedRows.filter((r) => selected.includes(r.key)).flatMap((r) => r.failed));
	const toggle = (k: string) => (selected = selected.includes(k) ? selected.filter((x) => x !== k) : [...selected, k]);
	async function retrySelected() {
		retrying = true;
		try {
			retryResult = await api<{ retried: number[]; skipped: number[] }>('POST', '/api/jobs/retry', { ids: selectedIds });
			selected = [];
			error = null;
			await load();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			retrying = false;
		}
	}
</script>

<svelte:head><title>Jobs · Metadatarr</title></svelte:head>

<div class="flex flex-wrap items-end gap-3">
	<h1 class="text-3xl font-bold">Jobs</h1>
	{#if data}
		<p class="ml-auto text-sm text-muted">
			Spent this month <b class="text-ink">{usd(data.spent_month)}</b>{#if data.balance !== null}
				· OpenRouter balance <b class="text-ink">{usd(data.balance)}</b>{/if}
		</p>
	{/if}
</div>

<div class="mt-4 flex flex-wrap items-center gap-1.5 text-sm">
	<span class="mr-1 text-muted">Kind</span>
	{#each kinds as k (k.key)}
		<button type="button" aria-pressed={kind === k.key} onclick={() => (kind = k.key)}
			class="rounded-full border-2 border-line px-3 py-0.5 font-semibold {kind === k.key ? 'bg-ink text-paper' : 'bg-card'}">{k.label}</button>
	{/each}
	<span class="w-4"></span>
	<span class="mr-1 text-muted">State</span>
	{#each states as s (s.key)}
		{@const n = inKind.filter((r) => r.state === s.key).length}
		<button type="button" aria-pressed={stateFilter === s.key} onclick={() => (stateFilter = s.key)}
			class="rounded-full border-2 border-line px-3 py-0.5 font-semibold {stateFilter === s.key ? 'bg-ink text-paper' : 'bg-card'}">{s.label}{s.key && n ? ` ${n}` : ''}</button>
	{/each}
</div>

{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}

{#if !data}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !shown.length}
	<p class="mt-6 card-sticker p-6 text-center">
		No job here yet. Start one from the <a href="/subtitles" class="underline">subtitle list</a>, an item page, or a library's table.
	</p>
{:else}
	<div class="mt-4 overflow-x-auto card-sticker">
		<table class="w-full text-left text-sm [&_td]:px-2 [&_th]:px-2">
			<thead class="text-xs text-muted">
				<tr>
					<th class="w-10 p-2">
						{#if failedRows.length}
							<input type="checkbox" class="size-4 align-middle accent-ink" checked={allFailed}
								indeterminate={selected.length > 0 && !allFailed} onchange={() => (selected = allFailed ? [] : failedRows.map((r) => r.key))}
								aria-label="Select all failed jobs" title="Select all failed jobs" />
						{/if}
					</th>
					<th class="p-2">Job</th><th>Kind</th><th>Items</th><th>Step</th><th>Progress</th><th>State</th><th class="text-right">Cost</th><th>Updated</th>
				</tr>
			</thead>
			<tbody>
				{#each shown as r (r.key)}
					<tr class="cursor-pointer border-t border-line/20 hover:bg-line/5 {selected.includes(r.key) ? 'bg-sun/20' : ''}" onclick={(e) => openRow(e, r.href)}>
						<td class="p-2">
							{#if r.failed.length}
								<label class="-m-2 flex size-10 cursor-pointer items-center justify-center">
									<input type="checkbox" class="size-4 accent-ink" checked={selected.includes(r.key)} onchange={() => toggle(r.key)} aria-label="Select job {r.id}" />
								</label>
							{/if}
						</td>
						<td class="p-2"><a href={r.href} class="font-mono underline">{r.id}</a></td>
						<td class="whitespace-nowrap font-semibold">{kindLabel(r)}</td>
						<td class="max-w-[22rem] truncate"><a href={r.href} class="font-semibold hover:underline" title={r.title}>{r.title}</a>
							{#if r.calls}<span class="mt-0.5 block truncate text-xs {r.calls.warn ? 'w-fit max-w-full rounded-md border-2 border-line bg-sun px-1.5 text-on-fill' : 'text-muted'}" title={r.calls.text}>{r.calls.text}</span>{/if}</td>
						<td class="whitespace-nowrap">{r.step}</td>
						<td class="max-w-[16rem] truncate text-muted" title={r.progress}>{r.progress}
							{#if r.until}<span class="block text-xs">resumes at {new Date(r.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}</span>{/if}</td>
						<td><span class="badge-sticker whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-semibold {badge[r.state]}">{r.label}</span></td>
						<td class="text-right font-mono {r.estimated ? 'text-muted' : ''}" title={r.estimated ? 'An estimate: nothing is spent before Start' : ''}>{r.cost === null ? '' : `${r.estimated ? '~' : ''}${usd(r.cost)}`}</td>
						<td class="whitespace-nowrap text-xs text-muted">{ago(r.updated)}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
	<p class="mt-2 text-sm text-muted">One row per job. A job started from an item page is a batch of 1. "Waiting for you": something to check in Review, or a metadata batch to tick.</p>
{/if}

{#if selected.length}
	<div class="sticky bottom-4 z-10 mt-4 flex flex-wrap items-center gap-3 rounded-2xl bg-ink px-4 py-3 text-paper shadow-[4px_4px_0_var(--color-cherry)]">
		<b>{selectedIds.length} failed translation{selectedIds.length === 1 ? '' : 's'} selected</b>
		<span class="text-sm opacity-80">Only failed jobs can be selected.{#if data?.balance != null}{' '}OpenRouter balance {usd(data.balance)}{/if}</span>
		<span class="flex-1"></span>
		<button type="button" class="min-h-11 rounded-full border-2 border-paper px-4" disabled={retrying} onclick={() => (selected = [])}>Clear</button>
		<button type="button" class="btn-sticker min-h-11 px-5 font-semibold" disabled={retrying} onclick={retrySelected}>
			{retrying ? 'Retrying…' : `Retry ${selectedIds.length}`}
		</button>
	</div>
{:else if retryResult}
	<div role="status" class="sticky bottom-4 z-10 mt-4 flex flex-wrap items-center gap-3 card-sticker bg-grass px-4 py-3">
		<b>{retryResult.retried.length} job{retryResult.retried.length === 1 ? '' : 's'} retried.</b>
		{#if retryResult.skipped.length}
			<span>{retryResult.skipped.length} skipped: {retryResult.skipped.map((id) => `#${id}`).join(', ')}
				{retryResult.skipped.length === 1 ? 'was' : 'were'} no longer failed.</span>
		{/if}
		<span class="flex-1"></span>
		<button type="button" class="btn-sticker min-h-11 bg-card px-4 text-ink" onclick={() => (retryResult = null)}>OK</button>
	</div>
{/if}
