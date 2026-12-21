<script lang="ts">
	import { onDestroy } from 'svelte';
	import { api, ApiError, aiSteps, subtitlesHref, usd, type AIJobDetail, type AIJobRequest } from '#lib/api.ts';
	import { clock, duration, stepNames, type StepCalls } from '#lib/calls.ts';
	import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import JobCalls from '#lib/components/JobCalls.svelte';
	import JobHead from '#lib/components/JobHead.svelte';
	import JobRequests from '#lib/components/JobRequests.svelte';
	import JobSteps, { type JobStep } from '#lib/components/JobSteps.svelte';
	import { langName } from '#lib/flags.ts';
	import { capital, kindName, kindOf, statusOf } from '#lib/jobs.ts';

	// One AI translation (#40), or a subtitle made from the audio (#239): its steps
	// with what each cost, then what to do. On its page, every request too.
	let { id, full, onchanged }: { id: string; full: boolean; onchanged: () => void } = $props();

	loadChecksMin();
	let data = $state.raw<AIJobDetail | null>(null);
	let error = $state('');
	let busy = $state(false);
	let cancelling = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;
	let gone = false;
	async function load() {
		clearTimeout(timer);
		try {
			data = await api<AIJobDetail>('GET', `/api/jobs/${id}`);
			error = '';
		} catch (e) {
			error = e instanceof ApiError && e.status === 404 ? 'This job does not exist any more.' : (e as Error).message;
		}
		if (!gone && data?.job.state === 'running') timer = setTimeout(load, 3000);
	}
	load();
	onDestroy(() => {
		gone = true;
		clearTimeout(timer);
	});
	async function act(what: 'cancel' | 'retry') {
		busy = true;
		cancelling = false;
		try {
			await api('POST', `/api/jobs/${id}/${what}`);
			await load();
			onchanged();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}

	type Step = StepCalls['step'];
	const job = $derived(data?.job);
	const status = $derived(job && statusOf(job));
	const order: Step[] = ['listen', 'correct', ...aiSteps];
	/** The last try of each part. */
	const lastTries = (rs: AIJobRequest[]) => [...new Map(rs.map((r) => [r.chunk, r])).values()];
	const requestsOf = (s: Step) => (data?.requests ?? []).filter((r) => (r.step as Step) === s);
	const slow = $derived(job?.state === 'running' ? data?.calls?.batches.find((b) => b.slow) : undefined);

	const steps = $derived.by<JobStep[]>(() => {
		if (!job) return [];
		const at = job.step === 'ready' || job.state === 'ready' ? order.length : order.indexOf(job.step);
		const list = order.flatMap<JobStep>((s, i) => {
			const rs = requestsOf(s), parts = lastTries(rs);
			if (!rs.length && !job.steps[s]?.model && i !== at) return []; // a step this job does not have
			const back = parts.filter((r) => r.state === 'done').length;
			const cost = rs.length ? usd(rs.reduce((n, r) => n + r.cost, 0)) : '';
			const label = stepNames[s];
			if (i > at) return [{ label, note: job.state === 'running' ? (i === at + 1 ? 'Next' : 'Later') : 'Not done', state: 'todo' }];
			if (i < at) {
				if (rs.length) return [{ label, cost, state: 'done', note: s === 'correct' && job.audio ? `${job.audio.fixed} lines corrected, ${job.audio.dropped} dropped` : s === 'review' || s === 'escalate' ? fixed(s) : 'Done' }];
				return [s === 'prepare' && job.bible ? { label, note: 'Known from another translation, no cost', state: 'done' } : { label, note: 'Nothing to do', state: 'off' }];
			}
			if (job.state !== 'running') return [{ label, cost, note: job.state === 'failed' ? 'It stopped here' : 'Cancelled here', state: job.state === 'failed' ? 'failed' : 'off' }];
			const note = s === 'listen' && job.step_total ? `${job.step_done} of ${job.step_total} minutes heard` : parts.length ? `${back} of ${parts.length} part${parts.length === 1 ? ' is' : 's are'} back` : 'Starting';
			return [{ label, cost, note: slow ? `${note}. Waiting for ${slow.provider || 'the AI provider'} for ${duration(slow.progress_at, data!.calls!.now)}` : note, state: slow ? 'slow' : 'running' }];
		});
		return job.kind === 'subtitle_lab' ? list : [...list, last()];
	});
	function fixed(step: string): string {
		const n = job?.corrections?.filter((c) => c.step === step).length ?? 0;
		return n ? `${n} line${n === 1 ? '' : 's'} corrected` : 'No line to correct';
	}
	function last(): JobStep {
		const label = 'Write to Plex', j = job!;
		const min = j.checks_min || checksMin.value;
		if (j.outcome === 'uploaded') return { label, state: 'done', note: j.written_by === 'ai_checks' ? `Written by itself: it scored ${j.ai_score}` : 'Written by you' };
		if (j.outcome === 'discarded') return { label, state: 'off', note: 'You rejected it. Nothing was written' };
		if (j.outcome === 'in_review') return { label, state: 'wait', note: j.checks_score !== undefined && j.auto_write && j.checks_score < min ? `It scored ${j.checks_score}, under ${min}: check it first` : 'Check it first' };
		return { label, state: j.state === 'running' && j.step === 'ready' ? 'running' : 'todo', note: j.state !== 'running' ? 'Nothing was written' : j.auto_write ? `By itself from a score of ${min}, else you check it` : 'After you check it' };
	}
	const share = $derived(job?.state !== 'running' ? null : (steps.filter((s) => s.state === 'done' || s.state === 'off').length + (job.step_total ? job.step_done / job.step_total : 0)) / Math.max(1, steps.length));
	const log = $derived(job?.log ?? []);
</script>

{#if error}<p class="text-danger" role="alert">{error}</p>{/if}
{#if !job || !status}{#if !error}<p class="text-muted">Loading…</p>{/if}
{:else}
	<JobHead title={job.title || job.rating_key} href={subtitlesHref(job.rating_key, job.lang)} tone={status.tone} label={status.label} {share}
		line={[`${kindName(kindOf(job))}${job.audio ? `, ${Math.round(job.audio.seconds / 60)} min` : ''} to ${langName(job.lang)}`, job.preset, job.mode === 'batch' ? 'at the lower batch price' : ''].filter(Boolean).join(' · ')} />
	{#if job.error}<p class="rounded-lg bg-danger-soft px-3 py-2 text-danger">{capital(job.error)}</p>{/if}

	{#if status.state === 'waiting' || job.state === 'failed'}
		<div class="flex flex-wrap gap-2">
			{#if status.state === 'waiting'}<a href="/review?draft={encodeURIComponent(job.draft_id)}" class="btn btn-main max-md:flex-1">Check it</a>
			{:else}<button type="button" class="btn btn-main max-md:flex-1" disabled={busy} onclick={() => act('retry')}>Try again</button>{/if}
		</div>
	{/if}

	<div>
		<JobSteps {steps} />
		<dl class="mt-3 flex flex-wrap justify-between gap-x-6 gap-y-1 text-muted [&_dd]:ml-1.5 [&_dd]:inline [&_dd]:font-mono [&_dd]:text-ink [&_dt]:inline">
			<div><dt>Estimated</dt><dd>{usd(job.estimate)}</dd></div>
			<div><dt>Spent</dt><dd>{usd(job.cost)}</dd></div>
		</dl>
	</div>

	{#if job.audio?.lines}
		<section aria-labelledby="heard"><h3 id="heard">What was heard</h3>
			<p class="text-sm text-muted">{job.audio.lines.toLocaleString()} lines, {job.audio.doubtful} of them doubtful. Timing {job.audio.timing} %.
				{#if job.audio.name_fixes && Object.keys(job.audio.name_fixes).length}Names corrected: {Object.entries(job.audio.name_fixes).map(([a, b]) => `${a} is ${b}`).join(', ')}.{/if}</p></section>
	{/if}

	{#if full && data?.calls}<JobCalls calls={data.calls} />{/if}

	<section aria-labelledby="log"><h3 id="log">Log</h3>
		<ol class="mt-1 flex flex-col gap-0.5 font-mono text-sm">
			{#each full ? log : log.slice(-6) as l, i (i)}<li class="flex gap-3"><span class="shrink-0 text-muted">{clock(l.at)}</span><span class="min-w-0 [overflow-wrap:anywhere]">{l.msg}</span></li>
			{:else}<li class="text-muted">Nothing yet.</li>{/each}
		</ol>
	</section>

	{#if full && data}<JobRequests {data} />{/if}

	{#if !full || job.state === 'running'}
		<div class="flex flex-wrap gap-2">
			{#if !full}<a href="/jobs/{id}" class="btn">Open full log</a>{/if}
			{#if job.state === 'running'}<button type="button" class="btn" disabled={busy} onclick={() => (cancelling = true)}>Cancel job…</button>{/if}
		</div>
	{/if}
{/if}

{#if cancelling && job}
	<Dialog title="Cancel this job?" onclose={() => (cancelling = false)}>
		<p>Nothing goes to Plex. The {usd(job.cost)} spent so far {job.mode === 'batch' ? 'and the parts already sent are' : 'is'} not paid back.</p>
		{#snippet foot()}
			<button type="button" class="btn" onclick={() => (cancelling = false)}>Keep it running</button>
			<button type="button" class="btn btn-danger" onclick={() => act('cancel')}>Cancel the job</button>
		{/snippet}
	</Dialog>
{/if}
