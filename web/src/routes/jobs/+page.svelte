<script lang="ts">
	import { onDestroy } from 'svelte';
	import { goto } from '$app/navigation';
	import { keepScroll, listParams } from '#lib/nav.svelte.ts';
	import { api, usd, type AIJob, type AIJobList } from '#lib/api.ts';

	// AI subtitle translations (#40): running now or through OpenRouter's Batch
	// API. Each one opens on its own page with every step and cost.
	let data = $state<AIJobList | null>(null);
	let error = $state<string | null>(null);
	const params = listParams('jobs');
	type Filter = '' | 'running' | 'in_review' | 'uploaded' | 'failed' | 'cancelled';
	const saved = params.get('state');
	let filter = $state<Filter>((saved === 'ready' ? 'in_review' : saved) as Filter);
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


	// A finished translation is in review or uploaded (#138, storyboard 05c).
	const filters: { key: Filter; label: string }[] = [
		{ key: '', label: 'All' },
		{ key: 'running', label: 'Running' },
		{ key: 'in_review', label: 'In review' },
		{ key: 'uploaded', label: 'Uploaded' },
		{ key: 'failed', label: 'Failed' },
		{ key: 'cancelled', label: 'Cancelled' }
	];
	const badge: Record<string, string> = {
		running: 'bg-sky',
		ready: 'bg-grass',
		failed: 'bg-cherry',
		cancelled: 'bg-paper text-ink',
		uploaded: 'bg-grass',
		in_review: 'bg-sun',
		discarded: 'bg-paper text-ink'
	};
	const ago = (at: string) => {
		const m = Math.round((Date.now() - new Date(at).getTime()) / 60000);
		return m < 1 ? 'just now' : m < 60 ? `${m} min ago` : m < 1440 ? `${Math.round(m / 60)} h ago` : new Date(at).toLocaleDateString();
	};
	// A row opens the job's details, as its link would (Ctrl/⌘ or Shift: a new tab).
	function openRow(e: MouseEvent, href: string) {
		if ((e.target as Element).closest('a, button')) return;
		if (e.ctrlKey || e.metaKey || e.shiftKey) window.open(href, '_blank', 'noopener');
		else goto(href);
	}
	function stepLabel(j: AIJob) {
		if (j.outcome === 'uploaded') return `● uploaded · ${j.written_by === 'ai_checks' ? `AI checks ${j.ai_score}` : 'by you'}`;
		if (j.outcome === 'in_review') return '◐ in review';
		if (j.outcome === 'discarded') return '— draft discarded';
		if (j.state === 'ready') return j.kind === 'subtitle_lab' ? '✅ sample translated' : '✅ ready';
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
	Background work: AI subtitle translations, the Find subtitles batch and batch actions from the lists. Click one for its
	details. AI translations start from the subtitle studio. A background job goes through OpenRouter's Batch API at
	about half the price (results within 24 h, usually minutes). Open one to see each step, request, token and cost.
	A finished translation waits for you in review, unless it was started to write good matches to Plex and passed
	the AI checks: then it is uploaded.
</p>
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
{:else if !data.jobs.length && !data.others.length}
	<p class="mt-6 card-sticker p-6 text-center">
		No {filters.find((f) => f.key === filter)?.label.toLowerCase().replace('all', '') ?? ''} job yet: start a translation from an item's subtitle studio (✨ Translate with AI).
	</p>
{:else}
	<div class="mt-4 overflow-x-auto card-sticker">
		<table class="w-full text-left text-sm [&_td]:px-2 [&_th]:px-2">
			<thead class="text-xs text-muted">
				<tr><th class="p-2">#</th><th>Item</th><th>Lang</th><th>Mode</th><th>Step</th><th class="text-right">Cost</th><th>Updated</th><th></th></tr>
			</thead>
			<tbody>
				{#each data.others as o (o.kind)}
					<tr class="cursor-pointer border-t border-line/20 hover:bg-line/5" onclick={(e) => openRow(e, o.href)}>
						<td class="p-2 text-muted">—</td>
						<td class="max-w-[22rem] truncate"><a href={o.href} class="font-semibold hover:underline" title={o.title}>{o.title}</a></td>
						<td></td>
						<td>background</td>
						<td>
							<span class="badge-sticker whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-semibold {badge[o.state]}">
								{o.state === 'ready' ? '✅' : o.until ? '⏸' : '◐'} {o.step}
							</span>
							{#if o.until}<span class="block text-xs text-muted">resumes at {new Date(o.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}</span>{/if}
						</td>
						<td></td>
						<td class="whitespace-nowrap text-xs text-muted">{ago(o.updated_at)}</td>
						<td></td>
					</tr>
				{/each}
				{#each data.jobs as j (j.id)}
					<tr class="cursor-pointer border-t border-line/20 hover:bg-line/5" onclick={(e) => openRow(e, `/jobs/${j.id}`)}>
						<td class="p-2"><a href="/jobs/{j.id}" class="font-mono underline">{j.id}</a></td>
						<td class="max-w-[22rem] truncate"><a href="/jobs/{j.id}" class="font-semibold hover:underline" title={j.title}>{j.title || j.rating_key}</a></td>
						<td class="font-mono">{j.lang}</td>
						<td>{j.mode}</td>
						<td>
							<span class="badge-sticker whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-semibold {badge[j.outcome ?? j.state]}">{stepLabel(j)}</span>
							{#if j.error}<span class="block max-w-[20rem] truncate text-xs text-danger" title={j.error}>{j.error}</span>{/if}
						</td>
						<td class="text-right font-mono" title="estimate {usd(j.estimate)}">{usd(j.cost)}</td>
						<td class="whitespace-nowrap text-xs text-muted">{ago(j.updated_at)}</td>
						<td class="p-2 text-right">
							{#if j.outcome === 'in_review'}
								<a href="/jobs/{j.id}" class="whitespace-nowrap text-xs underline">Review</a>
							{:else if j.outcome === 'uploaded'}
								<a href="/items/{j.rating_key}/subtitles/{j.lang}" class="whitespace-nowrap text-xs underline">Open in studio</a>
							{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{/if}
