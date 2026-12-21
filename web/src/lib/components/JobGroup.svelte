<script lang="ts">
	import { onDestroy } from 'svelte';
	import { api, editorHref, subtitlesHref, usd, type AIJob, type AIJobGroup } from '#lib/api.ts';
	import JobCalls from '#lib/components/JobCalls.svelte';
	import JobHead from '#lib/components/JobHead.svelte';
	import JobSteps, { type JobStep } from '#lib/components/JobSteps.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import TranslatePlan from '#lib/components/TranslatePlan.svelte';
	import WhenReady, { lastChoice } from '#lib/components/WhenReady.svelte';
	import { langName } from '#lib/flags.ts';
	import { capital, jobRows, statusOf } from '#lib/jobs.ts';
	import { modelsLine } from '#lib/presets.ts';
	import { Plan } from '#lib/translatePlan.svelte.ts';

	// Translations started together (#157), or their plan while it waits (#222).
	let { batch, ongone }: { batch: string; ongone: () => void } = $props();

	let data = $state.raw<AIJobGroup | null>(null);
	let error = $state('');
	let timer: ReturnType<typeof setTimeout> | undefined;
	let gone = false;
	async function load() {
		clearTimeout(timer);
		try {
			data = await api<AIJobGroup>('GET', `/api/jobs/batch/${encodeURIComponent(batch)}`);
			error = '';
		} catch (e) {
			error = (e as Error).message;
		}
		if (!gone && data?.jobs.some((j) => j.state === 'running')) timer = setTimeout(load, 5000);
	}
	let planned = $state<boolean | null>(null);
	let checkFirst = $state(lastChoice());
	const plan = new Plan(() => {
		planned = false;
		load();
	});
	// svelte-ignore state_referenced_locally
	api<{ state: string }>('GET', `/api/subtitles/translate/plans/${encodeURIComponent(batch)}`)
		.then((p) => {
			planned = p.state !== 'started';
			if (planned && !gone) plan.follow(batch);
		})
		.catch(() => (planned = false))
		.finally(() => !planned && load());
	onDestroy(() => {
		gone = true;
		clearTimeout(timer);
		plan.stop();
	});

	const jobs = $derived(data?.jobs ?? []);
	const row = $derived(jobs.length ? jobRows({ jobs, others: [], plans: [], running: 0, spent_month: 0, balance: null })[0] : null);
	const n = $derived(jobs.length);
	const count = (f: (j: AIJob) => boolean) => jobs.filter(f).length;
	const slow = $derived(data && !data.calls.ended_at ? data.calls.batches.find((b) => b.slow) : undefined);
	const steps = $derived.by<JobStep[]>(() => {
		const translating = count((j) => j.state === 'running' && j.step !== 'ready'), running = count((j) => j.state === 'running');
		const [inPlex, waiting, failed] = [count((j) => j.outcome === 'uploaded'), count((j) => j.outcome === 'in_review'), count((j) => j.state === 'failed')];
		return [
			{ label: 'Translate', note: translating ? `${n - translating} of ${n} done${slow ? `. Waiting for ${slow.provider || 'the AI provider'}` : ''}` : 'Done', state: slow ? 'slow' : translating ? 'running' : 'done' },
			{ label: 'Check the lines', note: `${count((j) => j.checks_score !== undefined)} of ${n} scored`, state: running ? (translating < n ? 'running' : 'todo') : 'done' },
			{ label: 'Write to Plex', note: [`${inPlex} in Plex`, waiting && `${waiting} wait${waiting === 1 ? 's' : ''} for you`, failed && `${failed} failed`].filter(Boolean).join(', '), state: waiting ? 'wait' : running ? 'todo' : failed ? 'failed' : 'done' }
		];
	});
	// The presets they ran with, as they were at the start.
	const presets = $derived([...new Map(jobs.filter((j) => j.preset).map((j) => [j.preset!, j])).values()]);
</script>

{#if error}<p class="text-danger" role="alert">{error}</p>{/if}
{#if planned}
	<JobHead title="{plan.data?.items ?? ''} item{plan.data?.items === 1 ? '' : 's'} to translate" line="AI translation{plan.data ? ` to ${langName(plan.data.lang)}` : ''}" tone={plan.pricing ? 'run' : 'wait'} label={plan.pricing ? 'Counting the price' : 'Not started'} />
	<p class="text-muted">Nothing is sent to AI and nothing is spent before you start it.</p>
	<div><TranslatePlan {plan} />
		<WhenReady bind:review={checkFirst} many disabled={plan.waiting} /></div>
	<div class="flex flex-wrap gap-2">
		<button type="button" class="btn btn-main max-md:flex-1" disabled={!plan.ready} onclick={() => plan.start(checkFirst)}>{plan.startLabel}</button>
		<button type="button" class="btn" disabled={plan.busy || plan.starting} onclick={async () => (await plan.discard()) && ongone()}>Remove the plan</button>
	</div>
{:else if !data}{#if !error}<p class="text-muted">Loading…</p>{/if}
{:else if !row}<p class="text-muted">This job does not exist any more.</p>
{:else}
	<JobHead title={row.title} line="AI translation to {langName(jobs[0].lang)}" tone={row.tone} label={row.label} share={row.state === 'running' ? row.share : null} />
	{#if row.act}<div class="flex"><a href="/review" class="btn btn-main max-md:flex-1">{row.act.label}</a></div>{/if}
	<div><JobSteps {steps} />
		<dl class="mt-3 flex flex-wrap justify-between gap-x-6 gap-y-1 text-muted [&_dd]:ml-1.5 [&_dd]:inline [&_dd]:font-mono [&_dd]:text-ink [&_dt]:inline">
			<div><dt>Estimated</dt><dd>{usd(jobs.reduce((c, j) => c + Math.max(0, j.estimate), 0))}</dd></div><div><dt>Spent</dt><dd>{usd(jobs.reduce((c, j) => c + j.cost, 0))}</dd></div></dl></div>
	<section aria-labelledby="its-items"><h3 id="its-items">Items</h3>
		<ul class="mt-1 divide-y divide-line border-y border-line">
			{#each jobs as j (j.id)}
				{@const s = statusOf(j)}
				<li class="flex flex-wrap items-center gap-x-3 gap-y-1 py-2">
					<div class="min-w-0 flex-1 basis-40"><a href={j.outcome === 'in_review' && j.draft_id ? editorHref(j.rating_key, j.lang, j.draft_id) : subtitlesHref(j.rating_key, j.lang)} class="font-semibold hover:underline">{j.title || j.rating_key}</a>
						<span class="block text-sm {j.error ? 'text-danger' : 'text-muted'}">{capital(j.error) || [j.checks_score !== undefined && `Score ${j.checks_score}`, j.preset, usd(j.cost)].filter(Boolean).join(', ')}</span></div>
					<StatusChip tone={s.tone} label={s.label} /><a href="/jobs/{j.id}" class="text-sm text-link underline underline-offset-2">Log</a></li>
			{/each}
		</ul></section>
	{#if presets.length}
		<section aria-labelledby="its-presets"><h3 id="its-presets">Presets, as they were at the start</h3>
			{#each presets as j (j.preset)}<p class="text-sm text-muted"><b class="font-semibold text-ink">{j.preset}</b>: {modelsLine(j.steps)}</p>{/each}</section>
	{/if}
	<JobCalls calls={data.calls} group />
{/if}
