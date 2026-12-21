<script lang="ts">
	import Screen from '#lib/components/Screen.svelte';
	import { onDestroy } from 'svelte';
	import { goto } from '$app/navigation';
	import { ago } from '#lib/time.ts';
	import { listParams } from '#lib/nav.svelte.ts';
	import { api, usd, type AIJobList } from '#lib/api.ts';
	import { jobKinds, jobRows, type JobKind, type JobRow, type JobState } from '#lib/jobs.ts';

	let data = $state<AIJobList | null>(null);
	let error = $state<string | null>(null);
	const params = listParams('jobs');
	// Old links: ?state=running|in_review|uploaded|failed|cancelled.
	const legacy: Record<string, JobState> = { in_review: 'waiting', ready: 'waiting', uploaded: 'done', cancelled: 'done' };
	let kind = $state<JobKind | ''>(params.get('kind') as JobKind | '');
	let stateFilter = $state<JobState | ''>((legacy[params.get('state')] ?? params.get('state')) as JobState | '');
	$effect(() => params.save({ kind, state: stateFilter }));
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
	load();
	onDestroy(() => clearTimeout(timer));

	const rows = $derived(data ? jobRows(data) : []);
	const states: { key: JobState | ''; label: string }[] = [
		{ key: '', label: 'All' },
		{ key: 'running', label: 'Running' },
		{ key: 'waiting', label: 'Waiting for you' },
		{ key: 'done', label: 'Done' },
		{ key: 'failed', label: 'Failed' }
	];
	const inKind = $derived(rows.filter((r) => !kind || r.kind === kind));
	const shown = $derived(inKind.filter((r) => !stateFilter || r.state === stateFilter));
	const kindLabel = (r: JobRow) => (r.lab ? 'Translation lab' : jobKinds.find((k) => k.key === r.kind)!.label);
	const badge: Record<JobState, string> = { running: 'bg-sky', waiting: 'bg-wait', done: 'bg-grass', failed: 'bg-cherry' };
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

<Screen title="Jobs" sub={data ? `Spent this month ${usd(data.spent_month)}${data.balance !== null ? ` · OpenRouter balance ${usd(data.balance)}` : ''}` : ''} wide>
<div class="mt-4 flex flex-wrap items-center gap-1.5 text-sm">
	<span class="mr-1 text-muted">Kind</span>
	{#each jobKinds as k (k.key)}
		<button type="button" aria-pressed={kind === k.key} onclick={() => (kind = k.key)}
			class="rounded-full border border-line px-3 py-0.5 font-semibold {kind === k.key ? 'bg-select text-ink' : 'bg-card'}">{k.label}</button>
	{/each}
	<span class="w-4"></span>
	<span class="mr-1 text-muted">State</span>
	{#each states as s (s.key)}
		{@const n = inKind.filter((r) => r.state === s.key).length}
		<button type="button" aria-pressed={stateFilter === s.key} onclick={() => (stateFilter = s.key)}
			class="rounded-full border border-line px-3 py-0.5 font-semibold {stateFilter === s.key ? 'bg-select text-ink' : 'bg-card'}">{s.label}{s.key && n ? ` ${n}` : ''}</button>
	{/each}
</div>

{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}

{#if !data}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !shown.length}
	<p class="mt-6 card-sticker p-6 text-center">
		No job here yet. Tick items in the <a href="/library" class="underline">Library</a>, or start one from an item.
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
					<tr class="cursor-pointer border-t border-line hover:bg-subtle {selected.includes(r.key) ? 'bg-select' : ''}" onclick={(e) => openRow(e, r.href)}>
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
							{#if r.calls}<span class="mt-0.5 block truncate text-xs {r.calls.warn ? 'w-fit max-w-full rounded-md border border-line bg-sun px-1.5 text-on-fill' : 'text-muted'}" title={r.calls.text}>{r.calls.text}</span>{/if}</td>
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
	<div class="sticky bottom-4 z-10 mt-4 flex flex-wrap items-center gap-3 rounded-2xl border border-line bg-select px-4 py-3 text-ink shadow-lg">
		<b>{selectedIds.length} failed translation{selectedIds.length === 1 ? '' : 's'} selected</b>
		<span class="text-sm opacity-80">Only failed jobs can be selected.{#if data?.balance != null}{' '}OpenRouter balance {usd(data.balance)}{/if}</span>
		<span class="flex-1"></span>
		<button type="button" class="min-h-11 rounded-full border border-line px-4" disabled={retrying} onclick={() => (selected = [])}>Clear</button>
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
</Screen>
