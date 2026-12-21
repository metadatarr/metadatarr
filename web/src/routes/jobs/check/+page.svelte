<script lang="ts">
	import Screen from '#lib/components/Screen.svelte';
	import { onDestroy } from 'svelte';
	import JobSteps, { type JobStep } from '#lib/components/JobSteps.svelte';
	import { api, subtitlesHref, usd, type CheckJob, type CheckJobItem } from '#lib/api.ts';

	// The ✦ AI check job (#157, storyboard 10f): measure the sync of the subtitle Plex
	// plays (free), the AI reads its lines, the final score is saved for the list and
	// the item. Nothing is written to Plex. From an item page it is a batch of 1: the
	// same page, with its score shown large.
	let job = $state<CheckJob | null>(null);
	let min = $state(85);
	let loaded = $state(false);
	let error = $state<string | null>(null);
	let timer: ReturnType<typeof setTimeout> | undefined;
	async function load() {
		clearTimeout(timer);
		try {
			const r = await api<{ job: CheckJob | null; checks_min: number }>('GET', '/api/subtitles/check');
			[job, min] = [r.job, r.checks_min || 85];
			error = null;
		} catch (e) {
			error = (e as Error).message;
		}
		loaded = true;
		if (job?.state === 'running') timer = setTimeout(load, 1500);
	}
	load();
	onDestroy(() => clearTimeout(timer));

	const items = $derived(job?.items ?? []);
	const n = $derived(items.length);
	const count = (f: (it: CheckJobItem) => boolean): number => items.filter(f).length;
	const running = $derived(job?.state === 'running');
	const measured = $derived(count((it) => it.status !== 'pending' || it.step === 'ai' || it.step === 'score'));
	const scored = $derived(count((it) => !!it.check));
	const cost = $derived(items.reduce((c: number, it: CheckJobItem) => c + (it.check?.cost ?? 0), 0));
	const median = $derived.by(() => {
		const s = items.flatMap((it) => (it.check ? [it.check.score] : [])).toSorted((a, b) => a - b);
		return s.length ? s[Math.floor(s.length / 2)] : null;
	});
	const steps = $derived<JobStep[]>([
		{ label: 'Measure sync', note: running ? `${measured} of ${n} · free` : n === 1 && items[0].check ? `${items[0].check.sync} % in sync · free` : 'done · free', state: running && measured < n ? 'running' : 'done' },
		{ label: '✦ AI reads the lines', note: n === 1 && items[0].check ? `${items[0].check.lines} lines · ${items[0].check.bad} doubtful` : `${scored} of ${n}`, state: running ? (measured ? 'running' : 'waiting') : 'done' },
		{ label: 'Final score', note: running ? 'waiting' : n === 1 && items[0].check ? `${items[0].check.score} · saved on the list` : median !== null ? `median ${median} · saved on the list` : 'none', state: running ? 'waiting' : 'done' }
	]);
	const one = $derived(n === 1 && !running ? items[0] : null);
	function then(it: CheckJobItem): string {
		if (it.status === 'pending') return it.step === 'ai' ? '… AI reading' : it.step === 'score' ? '… saving' : it.step ? '… measuring' : 'waiting';
		if (it.status === 'skipped') return it.reason ?? 'skipped';
		if (it.status === 'failed') return `✕ ${it.reason ?? 'failed'}`;
		return it.check!.score >= min ? 'good' : `under ${min}: worth a better file`;
	}
	const ring = (score: number) => (score >= min ? 'border-grass' : score >= 50 ? 'border-sun' : 'border-cherry');
</script>

<svelte:head><title>✦ AI check · Jobs · Metadatarr</title></svelte:head>

<Screen title="✦ AI check{!n ? '' : ` · ${n === 1 ? items[0].title : `${n} items`}`}" back={{ href: '/jobs', label: 'Jobs' }} wide>
{#snippet meta()}{#if job}<span class="badge-sticker rounded-full px-3 py-0.5 text-sm font-semibold {running ? 'bg-sky' : 'bg-grass'}">{running ? 'Running' : 'Done'}</span>{/if}{/snippet}
{#snippet actions()}
	{#if job}
		<button type="button" class="btn-sticker bg-card px-3 py-1 text-sm text-ink"
			onclick={async () => { await api('DELETE', '/api/subtitles/check'); await load(); }}>{running ? 'Stop and clear' : 'Clear'}</button>
	{/if}
{/snippet}
{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}
{#if !loaded}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !job}
	<p class="mt-6 card-sticker p-6 text-center">No AI check yet: tick items in the <a href="/library?view=subtitles" class="underline">Library</a>, then More, <b>Check the lines with AI…</b></p>
{:else}
	<p class="mt-1 text-sm text-muted">{n} item{n === 1 ? '' : 's'}{n === 1 ? ' · a batch of 1' : ''} · started {new Date(job.started_at).toLocaleString()} · {usd(cost)}</p>
	<JobSteps {steps} />

	{#if one?.check}
		<section class="mt-4 flex flex-wrap items-center gap-7 card-sticker p-5">
			<div class="flex size-36 flex-col items-center justify-center rounded-full border-[10px] {ring(one.check.score)}">
				<b class="text-4xl">{one.check.score}</b><span class="text-xs text-muted">final score</span>
			</div>
			<div class="flex min-w-0 flex-1 flex-col gap-2">
				<span>Sync <b>{one.check.sync} %</b> · AI confidence <b>{Math.round(one.check.confidence * 100)} %</b>{one.check.verdict !== 'match' ? ` · ${one.check.verdict.replace('_', ' ')}` : ''} ({one.check.bad} doubtful of {one.check.lines} lines read)</span>
				{#if one.check.reason}<span class="text-sm text-muted">{one.check.reason}</span>{/if}
				<span class="text-sm text-muted">Nothing was written to Plex. The score shows on the Subtitles list and the item page.</span>
				<span class="mt-1 flex flex-wrap gap-2">
					<a href={subtitlesHref(one.rating_key, one.lang)} class="btn-sticker px-3 py-1 font-semibold">Open the item page</a>
					{#if one.check.score < min}<a href={subtitlesHref(one.rating_key, one.lang)} class="btn-sticker bg-card px-3 py-1 text-ink">Find a better file…</a>{/if}
				</span>
			</div>
		</section>
	{:else}
		<div class="mt-4 overflow-x-auto card-sticker">
			<table class="w-full text-left text-sm [&_td]:px-2 [&_th]:px-2">
				<thead class="text-xs text-muted">
					<tr><th class="p-2">Item (opens its page)</th><th>1 Sync</th><th>2 ✦ AI</th><th>3 Final score</th><th>Then</th></tr>
				</thead>
				<tbody>
					{#each items as it (it.rating_key)}
						<tr class="border-t border-line">
							<td class="p-2"><a href={subtitlesHref(it.rating_key, it.lang)} class="font-semibold hover:underline">{it.title}</a></td>
							<td>{it.check ? `${it.check.sync} %` : ''}</td>
							<td>{it.check ? `${it.check.verdict.replace('_', ' ')} · ${Math.round(it.check.confidence * 100)} %` : ''}</td>
							<td class="font-semibold">{it.check?.score ?? ''}</td>
							<td class="max-w-[20rem] truncate {it.status === 'failed' ? 'text-danger' : 'text-muted'}" title={then(it)}>{then(it)}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		<p class="mt-2 text-sm text-muted">Nothing is written to Plex. Items under {min} show in the Library under Subtitles to fix.</p>
	{/if}
{/if}
</Screen>
