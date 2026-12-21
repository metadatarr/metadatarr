<script lang="ts">
	import { onDestroy } from 'svelte';
	import { api, editorHref, episodeCode, subtitlesHref, type SubtitleBatch, type SubtitleBatchItem, type SubtitleBatchResult } from '#lib/api.ts';
	import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';
	import JobHead from '#lib/components/JobHead.svelte';
	import JobSteps, { type JobStep } from '#lib/components/JobSteps.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import type { Tone } from '#lib/library.ts';

	// The search for subtitles (#38, #65): where each item is, what was found and
	// what became of it. What waits for the user's yes is read in Review.
	let { ongone }: { ongone: () => void } = $props();

	loadChecksMin();
	let data = $state.raw<SubtitleBatch['batch'] | null>(null);
	let error = $state('');
	let busy = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;
	let gone = false;
	async function load() {
		clearTimeout(timer);
		try {
			data = (await api<SubtitleBatch>('GET', '/api/subtitles/batch')).batch;
			error = '';
		} catch (e) {
			error = (e as Error).message;
		}
		if (!gone && (data?.state === 'running' || data?.state === 'paused')) timer = setTimeout(load, data.state === 'running' ? 2000 : 30_000);
	}
	load();
	onDestroy(() => {
		gone = true;
		clearTimeout(timer);
	});
	async function act(method: string, path = '', body = {}) {
		busy = true;
		try {
			await api(method, `/api/subtitles/batch${path}`, body);
			if (method === 'DELETE') return ongone();
			await load();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}

	const items = $derived(data?.items ?? []);
	const n = $derived(items.length);
	const count = (f: (x: SubtitleBatchItem) => boolean) => items.filter(f).length;
	const waits = (x: SubtitleBatchItem) => !!x.draft_id && !x.saved_at;
	const inPlex = (x: SubtitleBatchItem) => x.status === 'written' || x.status === 'kept' || !!x.saved_at;
	const done = $derived(count((x) => x.status !== 'pending'));
	const none = $derived(count((x) => x.status === 'skipped'));
	const waiting = $derived(count(waits));
	const going = $derived(data?.state === 'running' || data?.state === 'paused');
	const alone = $derived(data?.mode === 'ai_checks');
	const until = $derived(data?.paused_until ? new Date(data.paused_until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '');
	const status = $derived<{ tone: Tone; label: string }>(
		data?.state === 'paused' ? { tone: 'neutral', label: `Paused until ${until}` } : going ? { tone: 'run', label: `Searching ${done}/${n}` } : waiting ? { tone: 'wait', label: `${waiting} wait${waiting === 1 ? 's' : ''} for you` } : { tone: 'ok', label: 'Done' });
	const steps = $derived<JobStep[]>([
		{ label: `Search ${data?.source === 'plex' ? 'in Plex' : 'on OpenSubtitles.com'}`, note: `${done} of ${n} searched${none ? `, ${none} without a result` : ''}`, state: going ? 'running' : 'done' },
		{ label: 'Try the best results and line them up', note: `Up to 3 for each, the best one is kept`, state: going ? 'running' : 'done' },
		...(alone || items.some((x) => x.ai_score >= 0) ? [{ label: 'AI checks the lines', note: `${count((x) => x.ai_score >= 0)} scored`, state: going ? 'running' : 'done' } as const] : []),
		{ label: 'Write to Plex', note: `${count(inPlex)} in Plex, ${waiting} to check. ${alone ? `A score of ${checksMin.value} or more is written by itself` : 'You check each one first'}`, state: waiting ? 'wait' : going ? 'todo' : 'done' }
	]);
	const nameOf = (x: SubtitleBatchItem) => (x.type === 'episode' ? `${x.show_title} ${episodeCode(x)}` : x.title);
	function chip(x: SubtitleBatchItem): { tone: Tone; label: string } {
		if (x.status === 'pending') return x.step ? { tone: 'run', label: 'Working' } : { tone: 'neutral', label: 'Waiting' };
		if (inPlex(x)) return { tone: 'ok', label: 'In Plex' };
		if (waits(x)) return { tone: 'wait', label: 'Waiting for you' };
		return x.status === 'skipped' ? { tone: 'danger', label: 'No file found' } : { tone: 'neutral', label: 'Rejected' };
	}
	const noteOf = (x: SubtitleBatchItem) => [
		x.step && `Now: ${x.step}`, x.status === 'kept' && 'It was in sync as it is', x.score > 0 && x.status !== 'skipped' && `Sync ${x.score} %`, x.ai_score >= 0 && `Score ${x.ai_score}`,
		x.reason, x.ai_reason
	].filter(Boolean).join('. ');

	// ---- What was found for an item, and what happened to each result
	let opened = $state('');
	let results = $state.raw<SubtitleBatchResult[] | null>(null);
	let all = $state(false);
	function show(x: SubtitleBatchItem) {
		opened = opened === x.rating_key ? '' : x.rating_key;
		results = null;
		all = false;
	}
	const shown = $derived(items.find((x) => x.rating_key === opened));
	$effect(() => {
		if (!shown) return;
		const key = shown.rating_key;
		void shown.result_count; // again when it moves on
		api<{ results: SubtitleBatchResult[] }>('GET', `/api/subtitles/batch/items/${key}/results`).then((r) => key === opened && (results = r.results)).catch((e) => (error = (e as Error).message));
	});
	const outcomes: Record<SubtitleBatchResult['outcome'], { tone: Tone; label: string }> = {
		not_tried: { tone: 'neutral', label: 'Not tried' }, failed: { tone: 'danger', label: 'Failed' }, tried: { tone: 'neutral', label: 'Tried' }, rejected: { tone: 'warn', label: 'Refused by AI' },
		best: { tone: 'ok', label: 'Best' }, kept: { tone: 'ok', label: 'In Plex' }, written: { tone: 'ok', label: 'In Plex' }
	};
	const triedFirst = $derived((results ?? []).toSorted((a, b) => +(a.outcome === 'not_tried') - +(b.outcome === 'not_tried')));
</script>

{#if error}<p class="text-danger" role="alert">{error}</p>{/if}
{#if !data}{#if !error}<p class="text-muted">Loading…</p>{/if}
{:else if !data.state}<p class="text-muted">No search yet. Select items in the <a href="/library?view=subtitles" class="text-link underline underline-offset-2">Library</a>, then “Get subtitles”.</p>
{:else}
	<JobHead title={n === 1 ? nameOf(items[0]) : `${n} items`} line="Find subtitles" tone={status.tone} label={status.label} share={going ? done / (n || 1) : null} />
	{#if data.state === 'paused'}<p class="rounded-lg bg-warn-soft px-3 py-2 text-warn">The downloads OpenSubtitles.com gives a day are used. It goes on by itself at {until}.</p>{/if}
	<div class="flex flex-wrap gap-2 empty:hidden">
		{#if waiting}<a href="/review" class="btn btn-main max-md:flex-1">Check {waiting === 1 ? 'it' : `the ${waiting}`}</a>{/if}
		{#if data.state === 'paused'}<button type="button" class="btn" disabled={busy} onclick={() => act('POST', '/resume')}>Try now</button>{/if}
		{#if !going && none}<button type="button" class="btn" disabled={busy} onclick={() => act('POST', '/retry', { keys: [] })}>Search again for the {none} without one</button>{/if}
	</div>
	<JobSteps {steps} />
	<section aria-labelledby="searched"><h3 id="searched">Items</h3>
		<ul class="mt-1 divide-y divide-line border-y border-line">
			{#each items as x (x.rating_key)}
				<li class="py-2.5"><div class="flex flex-wrap items-center gap-x-3 gap-y-1">
						<div class="min-w-0 flex-1 basis-40"><a href={waits(x) ? editorHref(x.rating_key, x.lang, x.draft_id) : subtitlesHref(x.rating_key, x.lang)} class="font-semibold hover:underline">{nameOf(x)}</a><span class="block text-sm text-muted [overflow-wrap:anywhere]">{noteOf(x)}</span></div>
						<StatusChip {...chip(x)} /></div>
					<div class="flex flex-wrap items-center gap-2 empty:hidden {x.result_count || x.status === 'skipped' ? 'mt-1.5' : ''}">
						{#if x.status === 'skipped'}<a href={subtitlesHref(x.rating_key, x.lang, { get: 'translate' })} class="btn">Translate it…</a><a href={subtitlesHref(x.rating_key, x.lang, { find: 'hand' })} class="btn">Search by hand…</a>{/if}
						{#if x.result_count}<button type="button" class="text-sm text-link underline underline-offset-2 max-md:min-h-11" aria-expanded={opened === x.rating_key} onclick={() => show(x)}>{x.result_count} result{x.result_count === 1 ? '' : 's'}, {x.tried} tried</button>{/if}</div>
					{#if opened === x.rating_key}
						<div class="mt-2 rounded-lg bg-subtle px-3 py-2 text-sm">
							{#if x.searched}<p class="text-muted">{x.searched}</p>{/if}
							{#if !results}<p class="text-muted">Loading…</p>
							{:else}<ul class="divide-y divide-line">
									{#each all ? triedFirst : triedFirst.slice(0, 6) as r (r.source + r.id)}
										<li class="flex flex-wrap items-center gap-x-3 gap-y-1 py-2"><div class="min-w-0 flex-1 basis-44"><span class="[overflow-wrap:anywhere]">{r.release || 'No name'}</span><span class="block text-muted">{[r.source === 'plex' ? 'Plex' : 'OpenSubtitles.com', r.score && r.outcome !== 'not_tried' && r.outcome !== 'failed' ? `sync ${r.score} %` : '', r.why].filter(Boolean).join(', ')}</span></div>
											<StatusChip {...outcomes[r.outcome]} /><a href={subtitlesHref(x.rating_key, x.lang, { try: `${r.source}:${r.id}` })} class="btn" title="Opens it in the editor. Nothing goes to Plex">Use this one</a></li>
									{/each}</ul>
								{#if triedFirst.length > 6 && !all}<button type="button" class="py-1.5 text-link underline underline-offset-2" onclick={() => (all = true)}>Show all {triedFirst.length}</button>{/if}{/if}
						</div>
					{/if}</li>
			{/each}
		</ul></section>
	<div><button type="button" class="btn" disabled={busy} onclick={() => act('DELETE')}>{going ? 'Stop and remove' : 'Remove from the list'}</button><p class="mt-1 text-sm text-muted">What was found stays in Review.</p></div>
{/if}
