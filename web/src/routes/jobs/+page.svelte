<script lang="ts">
	import { onDestroy } from 'svelte';
	import { keepScroll, listParams } from '#lib/nav.svelte.ts';
	import { api, usd, type AIJob, type AIJobList, type BulkJob } from '#lib/api.ts';

	// AI subtitle translations (#40): running now or through OpenRouter's Batch
	// API. Each one opens on its own page with every step and cost.
	let data = $state<AIJobList | null>(null);
	let error = $state<string | null>(null);
	const params = listParams('jobs');
	let filter = $state<'' | AIJob['state']>(params.get('state') as '' | AIJob['state']);
	const restoreScroll = keepScroll('jobs-scroll');
	let timer: ReturnType<typeof setTimeout> | undefined;

	async function load() {
		clearTimeout(timer);
		try {
			data = await api<AIJobList>('GET', `/api/jobs${filter ? `?state=${filter}` : ''}`);
			error = null;
		} catch (e) {
			error = (e as Error).message;
		}
		if (data?.running) timer = setTimeout(load, 5000);
	}
	$effect(() => {
		params.save({ state: filter });
		load().then(restoreScroll);
	});
	onDestroy(() => clearTimeout(timer));

	// The batch action from a list (#59), if any: it has its own review page.
	let bulk = $state<BulkJob | null>(null);
	api<{ job: BulkJob | null }>('GET', '/api/bulk').then((r) => (bulk = r.job)).catch(() => {});
	const bulkState = { preparing: 'being prepared', ready: 'ready to review', applying: 'being applied', done: 'done' };

	const filters: { key: '' | AIJob['state']; label: string }[] = [
		{ key: '', label: 'All' },
		{ key: 'running', label: 'Running' },
		{ key: 'ready', label: 'Ready' },
		{ key: 'failed', label: 'Failed' },
		{ key: 'cancelled', label: 'Cancelled' }
	];
	const badge: Record<AIJob['state'], string> = {
		running: 'bg-sky',
		ready: 'bg-grass',
		failed: 'bg-cherry',
		cancelled: 'bg-paper text-ink'
	};
	const ago = (at: string) => {
		const m = Math.round((Date.now() - new Date(at).getTime()) / 60000);
		return m < 1 ? 'just now' : m < 60 ? `${m} min ago` : m < 1440 ? `${Math.round(m / 60)} h ago` : new Date(at).toLocaleDateString();
	};
	function stepLabel(j: AIJob) {
		if (j.state === 'ready') return '✅ ready';
		if (j.state === 'failed') return `❌ ${j.step}`;
		if (j.state === 'cancelled') return `cancelled at ${j.step}`;
		if (j.step === 'ready') return j.kind === 'subtitle_lab' ? '◐ finishing' : '◐ making the draft';
		const waiting = j.mode === 'batch' && j.step_total > 0 && j.step_done < j.step_total;
		return `${waiting ? '⏳' : '◐'} ${j.step}${j.step_total > 1 ? ` ${j.step_done}/${j.step_total}` : ''}`;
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
<p class="mt-2 max-w-2xl text-muted">
	AI subtitle translations, started from the subtitle studio. A background job goes through OpenRouter's Batch API at
	about half the price (results within 24 h, usually minutes). Open one to see each step, request, token and cost.
	A finished job makes a studio draft: nothing is written to Plex until you save it there.
</p>
{#if bulk}
	<p class="mt-3 card-sticker p-3 text-sm">
		Batch action ({bulk.action === 'ai_text' ? `AI ${bulk.field}` : bulk.action}, {bulk.items.length} items): {bulkState[bulk.state]}.
		<a href="/bulk" class="font-semibold underline">Open it</a>
	</p>
{/if}

<div class="mt-4 flex flex-wrap gap-1 text-sm" role="group" aria-label="Filter by state">
	{#each filters as f (f.key)}
		<button type="button" aria-pressed={filter === f.key} onclick={() => (filter = f.key)}
			class="rounded-full border-2 px-3 py-1 {filter === f.key ? 'border-line bg-card font-semibold' : 'border-transparent hover:border-line'}">
			{f.label}{f.key === 'running' && data?.running ? ` ${data.running}` : ''}
		</button>
	{/each}
</div>

{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}

{#if !data}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !data.jobs.length}
	<p class="mt-6 card-sticker p-6 text-center">
		No {filter || ''} job yet: start a translation from an item's subtitle studio (✨ Translate with AI).
	</p>
{:else}
	<div class="mt-4 overflow-x-auto card-sticker">
		<table class="w-full text-left text-sm [&_td]:px-2 [&_th]:px-2">
			<thead class="text-xs text-muted">
				<tr><th class="p-2">#</th><th>Item</th><th>Lang</th><th>Mode</th><th>Step</th><th class="text-right">Cost</th><th>Updated</th><th></th></tr>
			</thead>
			<tbody>
				{#each data.jobs as j (j.id)}
					<tr class="border-t border-line/20">
						<td class="p-2"><a href="/jobs/{j.id}" class="font-mono underline">{j.id}</a></td>
						<td class="max-w-[22rem] truncate"><a href="/jobs/{j.id}" class="font-semibold hover:underline" title={j.title}>{j.title || j.rating_key}</a></td>
						<td class="font-mono">{j.lang}</td>
						<td>{j.mode}</td>
						<td>
							<span class="badge-sticker whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-semibold {badge[j.state]}">{stepLabel(j)}</span>
							{#if j.error}<span class="block max-w-[20rem] truncate text-xs text-danger" title={j.error}>{j.error}</span>{/if}
						</td>
						<td class="text-right font-mono" title="estimate {usd(j.estimate)}">{usd(j.cost)}</td>
						<td class="whitespace-nowrap text-xs text-muted">{ago(j.updated_at)}</td>
						<td class="p-2 text-right">
							{#if j.draft_id}
								<a href="/items/{j.rating_key}/subtitles/{j.lang}?draft={j.draft_id}" class="whitespace-nowrap text-xs underline">Open draft</a>
							{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{/if}
