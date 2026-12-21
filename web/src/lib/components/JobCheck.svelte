<script lang="ts">
	import { onDestroy } from 'svelte';
	import { api, subtitlesHref, usd, type CheckJob, type CheckJobItem } from '#lib/api.ts';
	import JobHead from '#lib/components/JobHead.svelte';
	import JobSteps, { type JobStep } from '#lib/components/JobSteps.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import type { Tone } from '#lib/library.ts';

	// The AI check (#157): measures the timing of the subtitle Plex plays, then AI
	// reads its lines. It gives a score and writes nothing to Plex.
	let { ongone }: { ongone: () => void } = $props();

	let job = $state.raw<CheckJob | null>(null);
	let min = $state(85);
	let loaded = $state(false);
	let error = $state('');
	let timer: ReturnType<typeof setTimeout> | undefined;
	let gone = false;
	async function load() {
		clearTimeout(timer);
		try {
			const r = await api<{ job: CheckJob | null; checks_min: number }>('GET', '/api/subtitles/check');
			[job, min] = [r.job, r.checks_min || 85];
			error = '';
		} catch (e) {
			error = (e as Error).message;
		}
		loaded = true;
		if (!gone && job?.state === 'running') timer = setTimeout(load, 1500);
	}
	load();
	onDestroy(() => {
		gone = true;
		clearTimeout(timer);
	});
	async function clear() {
		try {
			await api('DELETE', '/api/subtitles/check');
			ongone();
		} catch (e) {
			error = (e as Error).message;
		}
	}

	const items = $derived(job?.items ?? []);
	const n = $derived(items.length);
	const running = $derived(job?.state === 'running');
	const done = $derived(items.filter((x) => x.status !== 'pending').length);
	const measured = $derived(items.filter((x) => x.status !== 'pending' || x.step === 'ai' || x.step === 'score').length);
	const scored = $derived(items.filter((x) => x.check).length);
	const under = $derived(items.filter((x) => x.check && x.check.score < min).length);
	const steps = $derived<JobStep[]>([
		{ label: 'Measure the timing', note: running && measured < n ? `${measured} of ${n}` : 'Done', state: running && measured < n ? 'running' : 'done', cost: 'free' },
		{ label: 'AI reads the lines', note: `${scored} of ${n} read`, state: running ? (measured ? 'running' : 'todo') : 'done', cost: usd(items.reduce((c, x) => c + (x.check?.cost ?? 0), 0)) },
		{ label: 'Score', note: running ? 'Later' : !scored ? 'None' : under ? `${under} under ${min}: worth another subtitle` : `Every one has ${min} or more`, state: running ? 'todo' : under ? 'slow' : 'done' }
	]);
	function chip(x: CheckJobItem): { tone: Tone; label: string } {
		if (x.check) return { tone: x.check.score >= min ? 'ok' : 'warn', label: `Score ${x.check.score}` };
		if (x.status === 'pending') return x.step ? { tone: 'run', label: { measure: 'Measuring', ai: 'AI is reading', score: 'Scoring' }[x.step] } : { tone: 'neutral', label: 'Waiting' };
		return x.status === 'failed' ? { tone: 'danger', label: 'Failed' } : { tone: 'neutral', label: 'Not checked' };
	}
	const verdicts: Record<string, string> = { partial: 'Only a part fits. ', wrong_file: 'It is for something else. ' };
	const noteOf = (x: CheckJobItem) => (x.check ? `Timing ${x.check.sync} %. ${verdicts[x.check.verdict] ?? ''}${x.check.bad} of ${x.check.lines} lines read look${x.check.bad === 1 ? 's' : ''} doubtful. ${n === 1 ? (x.check.reason ?? '') : ''}` : (x.reason ?? ''));
</script>

{#if error}<p class="text-danger" role="alert">{error}</p>{/if}
{#if !loaded}<p class="text-muted">Loading…</p>
{:else if !job}<p class="text-muted">No check yet. Select items in the <a href="/library?view=subtitles" class="text-link underline underline-offset-2">Library</a>, then More, “Check the lines with AI…”.</p>
{:else}
	<JobHead title={n === 1 ? items[0].title : `${n} items`} href={n === 1 ? subtitlesHref(items[0].rating_key, items[0].lang) : undefined} line="AI check. Nothing is written to Plex" tone={running ? 'run' : 'ok'} label={running ? `Checking ${done}/${n}` : 'Done'} share={running ? done / (n || 1) : null} />
	<JobSteps {steps} />
	<section aria-labelledby="checked"><h3 id="checked">Items</h3>
		<ul class="mt-1 divide-y divide-line border-y border-line">
			{#each items as x (x.rating_key)}
				<li class="flex flex-wrap items-center gap-x-3 gap-y-1 py-2"><div class="min-w-0 flex-1 basis-40"><a href={subtitlesHref(x.rating_key, x.lang)} class="font-semibold hover:underline">{x.title}</a><span class="block text-sm text-muted">{noteOf(x)}</span></div>
					<StatusChip {...chip(x)} />{#if x.check && x.check.score < min}<a href={subtitlesHref(x.rating_key, x.lang, { get: 'find' })} class="btn">Get another…</a>{/if}</li>
			{/each}
		</ul></section>
	<div><button type="button" class="btn" onclick={clear}>{running ? 'Stop and remove' : 'Remove from the list'}</button><p class="mt-1 text-sm text-muted">The scores stay on the items.</p></div>
{/if}
