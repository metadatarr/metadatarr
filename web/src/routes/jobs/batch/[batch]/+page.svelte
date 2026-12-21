<script lang="ts">
	import Screen from '#lib/components/Screen.svelte';
	import { onDestroy } from 'svelte';
	import { page } from '$app/state';
	import JobSteps, { type JobStep } from '#lib/components/JobSteps.svelte';
	import OpenRouterCalls from '#lib/components/OpenRouterCalls.svelte';
	import TranslatePlan from '#lib/components/TranslatePlan.svelte';
	import { api, editorHref, subtitlesHref, usd, type AIJob, type AIJobGroup } from '#lib/api.ts';
	import { goto } from '$app/navigation';
	import WhenReady, { lastChoice } from '#lib/components/WhenReady.svelte';
	import { Plan } from '#lib/translatePlan.svelte.ts';
	import { duration, type JobCalls } from '#lib/calls.ts';
	import { modelShort, reviewLabels } from '#lib/presets.ts';

	// An ✦ AI translation job of several items (#157, storyboard 10e): the translations one
	// plan started, with the kind's steps and one row per item. Each row opens the item;
	// its own translation page (#id) keeps every request and cost.
	const batch = $derived(page.params.batch ?? '');
	let jobs = $state<AIJob[] | null>(null);
	let calls = $state<JobCalls | null>(null);
	let error = $state<string | null>(null);
	let timer: ReturnType<typeof setTimeout> | undefined;
	async function load() {
		clearTimeout(timer);
		try {
			// Its own route (#199): the Jobs list's also reads the OpenRouter balance.
			const d = await api<AIJobGroup>('GET', `/api/jobs/batch/${encodeURIComponent(batch)}`);
			jobs = d.jobs;
			calls = d.calls;
			error = null;
		} catch (e) {
			error = (e as Error).message;
		}
		if (jobs?.some((j) => j.state === 'running')) timer = setTimeout(load, 5000);
	}
	// The plan before it is started (#222, storyboard 18d): the job page shows its "Plan" step
	// active, with the plan itself. Once started (or discarded) it is the job of today.
	let planned = $state<boolean | null>(null);
	let checkFirst = $state(lastChoice());
	const plan = new Plan(() => {
		planned = false;
		load();
	});
	$effect(() => {
		if (!batch) return;
		planned = null;
		api('GET', `/api/subtitles/translate/plans/${encodeURIComponent(batch)}`)
			.then((p) => {
				planned = (p as { state: string }).state !== 'started';
				if (planned) plan.follow(batch);
			})
			.catch(() => (planned = false))
			.finally(() => {
				if (!planned) load();
			});
	});
	onDestroy(() => {
		clearTimeout(timer);
		plan.stop();
	});

	const n = $derived(jobs?.length ?? 0);
	const translating = (j: AIJob) => j.state === 'running' && j.step !== 'ready';
	const count = (f: (j: AIJob) => boolean): number => (jobs ?? []).filter(f).length;
	const running = $derived(count((j) => j.state === 'running'));
	const failed = $derived(count((j) => j.state === 'failed'));
	const uploaded = $derived(count((j) => j.outcome === 'uploaded'));
	const review = $derived(count((j) => j.outcome === 'in_review'));
	const scored = $derived(count((j) => j.checks_score !== undefined));
	const finished = $derived(count((j) => j.state !== 'running'));
	// A provider with no answer for a while (#199, storyboard 16c).
	const slowBatch = $derived(calls && !calls.ended_at ? calls.batches.find((b) => b.slow) : undefined);
	const steps = $derived<JobStep[]>([
		{ label: 'Plan', note: 'models and cost, confirmed', state: 'done' },
		slowBatch
			? { label: 'Translate', note: `waiting on ${slowBatch.provider || 'the provider'}`, state: 'slow' }
			: { label: 'Translate', note: count(translating) ? `${n - count(translating)} of ${n}` : 'done', state: count(translating) ? 'running' : 'done' },
		{ label: '✦ AI checks', note: running ? `${scored} of ${n} scored` : `${scored} scored`, state: running ? (count(translating) < n ? 'running' : 'waiting') : 'done' },
		{ label: 'Write / Review', note: finished < n ? 'waiting' : `${uploaded} to Plex · ${review} in review${failed ? ` · ${failed} failed` : ''}`,
			state: finished < n ? 'waiting' : failed ? 'failed' : 'done' }
	]);
	const status = $derived(running ? 'Running' : review ? 'In review' : failed ? 'Failed' : 'Done');
	const cost = $derived((jobs ?? []).reduce((c: number, j: AIJob) => c + j.cost, 0));
	const estimated = $derived((jobs ?? []).reduce((c: number, j: AIJob) => c + Math.max(0, j.estimate), 0));
	// The presets the translations ran with (#180, storyboard 14e), and the values each had at Start.
	const presetCounts = $derived.by(() => {
		const m = new Map<string, number>();
		for (const j of jobs ?? []) if (j.preset) m.set(j.preset, (m.get(j.preset) ?? 0) + 1);
		return [...m.entries()];
	});
	const tints = ['bg-run-soft', 'bg-warn-soft', 'bg-danger-soft', 'bg-ok-soft'];
	const tint = (name: string) => tints[Math.max(0, presetCounts.findIndex(([n]) => n === name)) % tints.length];
	function values(j: AIJob): string {
		const parts = (['prepare', 'translate', 'review', 'escalate'] as const)
			.filter((s) => j.steps[s]?.model)
			.map((s) => `${s}: ${modelShort(j.steps[s]!.model)}, reasoning ${j.steps[s]!.reasoning || 'default'}`);
		const review = !j.steps.review?.model ? 'off' : (j.steps.review.scope ?? 'flagged');
		return `${parts.join(' · ')} · ${reviewLabels[review]} · ${j.mode === 'batch' ? 'Batch API' : 'at once'}`;
	}
	let shownPreset = $state<AIJob | null>(null);
	function where(j: AIJob): string {
		if (j.state === 'running') return j.step === 'ready' ? '… AI checks' : `… ${j.step}${j.step_total > 1 ? ` ${j.step_done}/${j.step_total}` : ''}`;
		if (j.state === 'failed') return `✕ ${j.error || 'failed'}`;
		if (j.state === 'cancelled') return 'cancelled';
		return j.outcome === 'uploaded' ? '→ Plex' : j.outcome === 'in_review' ? '→ Review' : j.outcome === 'discarded' ? 'discarded' : 'done';
	}
</script>

<svelte:head><title>✦ AI translation · Jobs · Metadatarr</title></svelte:head>

<Screen title="✦ AI translation{planned ? ' · plan' : jobs?.length ? ` #${jobs[0].id}` : ''}" back={{ href: '/jobs', label: 'Jobs' }} sub={!planned && jobs?.length ? `${n} items` : ''} wide>
{#snippet meta()}{#if !planned && jobs?.length}<span class="badge-sticker rounded-full px-3 py-0.5 text-sm font-semibold {running ? 'bg-sky' : review ? 'bg-wait' : failed ? 'bg-cherry' : 'bg-grass'}">{status}</span>{/if}{/snippet}
{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}
{#if planned}
	<p class="mt-1 text-sm text-muted">Priced by the server in the background: you can leave this page. Nothing is sent to the AI or written to Plex before Start.</p>
	<JobSteps steps={[{ label: 'Plan', note: 'models and cost', state: 'running' }, { label: 'Translate', note: 'not started', state: 'waiting' },
		{ label: '✦ AI checks', note: 'not started', state: 'waiting' }, { label: 'Write / Review', note: 'not started', state: 'waiting' }]} />
	<div class="max-w-2xl">
		<TranslatePlan {plan} />
		<WhenReady bind:review={checkFirst} many disabled={plan.waiting} />
		<div class="mt-4 flex flex-wrap gap-2.5">
			<button type="button" class="btn btn-main" disabled={!plan.ready} onclick={() => plan.start(checkFirst)}>{plan.startLabel}</button>
			<button type="button" class="btn" disabled={plan.busy || plan.starting} onclick={async () => (await plan.discard()) && goto('/jobs')}>Discard the plan</button>
		</div>
	</div>
{:else if planned === null}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !jobs}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !jobs.length}
	<p class="mt-6 card-sticker p-6">This job has no translation (any more). <a href="/jobs" class="underline">All jobs</a></p>
{:else}
	<p class="mt-1 text-sm text-muted">{jobs[0].lang.toUpperCase()} · started {new Date(jobs[0].created_at).toLocaleString()}{#if running && calls}{' '}· running {duration(jobs[0].created_at, calls.now)}{/if} · {usd(cost)} so far of ~{usd(estimated)} estimated</p>
	{#if presetCounts.length}
		<p class="mt-2 flex flex-wrap items-center gap-2 text-sm"><span>Presets:</span>
			{#each presetCounts as [name, k] (name)}<span class="badge-sticker rounded-full px-2 py-0.5 text-xs font-semibold {tint(name)}">{name} · {k}</span>{/each}</p>
	{/if}
	<JobSteps {steps} />
	{#if calls}<OpenRouterCalls {calls} group />{/if}
	<div class="mt-4 overflow-x-auto card-sticker">
		<table class="w-full text-left text-sm [&_td]:px-2 [&_th]:px-2">
			<thead class="text-xs text-muted">
				<tr><th class="p-2">Item (opens its page)</th><th>Preset</th><th>Translation</th><th>✦ AI checks score</th><th>Then</th><th class="text-right">Cost</th></tr>
			</thead>
			<tbody>
				{#each jobs as j (j.id)}
					<tr class="border-t border-line">
						<td class="p-2"><a href={j.outcome === 'in_review' && j.draft_id ? editorHref(j.rating_key, j.lang, j.draft_id) : subtitlesHref(j.rating_key, j.lang)} class="font-semibold hover:underline">{j.title || j.rating_key}</a></td>
						<td>{#if j.preset}<button type="button" class="badge-sticker whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-semibold {tint(j.preset)}"
							title="Show the values it ran with" onclick={() => (shownPreset = shownPreset?.id === j.id ? null : j)}>{j.preset}</button>{/if}</td>
						<td><a href="/jobs/{j.id}" class="font-mono underline">#{j.id}</a> {j.state === 'running' ? 'running' : j.state}</td>
						<td>{j.checks_score ?? ''}</td>
						<td class="max-w-[18rem] truncate font-semibold {j.state === 'failed' ? 'text-danger' : ''}" title={where(j)}>{where(j)}</td>
						<td class="text-right font-mono">{usd(j.cost)}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
	{#if shownPreset}
		<section class="mt-3 card-sticker p-3 text-sm">
			<h2 class="font-semibold">{shownPreset.preset}, as it was when #{shownPreset.id} started</h2>
			<p class="mt-1">{values(shownPreset)}</p>
			<p class="mt-1 text-xs text-muted">Editing the preset later doesn't change this job; a retry uses these same values.</p>
		</section>
	{/if}
	{#if review}
		<p class="mt-4 flex items-center gap-3"><span class="flex-1 text-sm text-muted">Translations scoring under the minimum wait for you.</span>
			<a href="/review" class="btn-sticker px-4 py-1.5 font-semibold">Review the {review} waiting</a></p>
	{/if}
{/if}
</Screen>
