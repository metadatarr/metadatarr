<script lang="ts">
	import BackLink from '#lib/components/BackLink.svelte';
	import DraftReview from '#lib/components/DraftReview.svelte';
	import OpenRouterCalls from '#lib/components/OpenRouterCalls.svelte';
	import { onDestroy } from 'svelte';
	import { page } from '$app/state';
	import { api, ApiError, aiSteps, usd, type AIJobDetail, type AIJobRequest, type AIStep, subtitlesHref } from '#lib/api.ts';

	// One AI translation job (#40): every step of the pipeline, its requests,
	// tokens and cost, the bible, the checks and the review's corrections.
	const id = $derived(page.params.id ?? '');
	let data = $state<AIJobDetail | null>(null);
	let error = $state<string | null>(null);
	let notFound = $state(false);
	let busy = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;

	async function load() {
		clearTimeout(timer);
		try {
			data = await api<AIJobDetail>('GET', `/api/jobs/${id}`);
			error = null;
		} catch (e) {
			if (e instanceof ApiError && e.status === 404) notFound = true;
			else error = (e as Error).message;
		}
		if (data?.job.state === 'running') timer = setTimeout(load, 3000);
	}
	$effect(() => {
		if (id) load();
	});
	onDestroy(() => clearTimeout(timer));

	async function act(what: 'cancel' | 'retry') {
		busy = true;
		try {
			await api('POST', `/api/jobs/${id}/${what}`);
			await load();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}

	const job = $derived(data?.job);
	// A translation ends on "in review" then "uploaded" (#138, storyboard 05a/05b):
	// written by the AI checks, it skips the review; otherwise it waits for you.
	type Stage = AIStep | 'listen' | 'correct' | 'checks' | 'ready' | 'in review' | 'uploaded';
	const isLab = $derived(job?.kind === 'subtitle_lab');
	const stages = $derived<Stage[]>([...(job?.audio ? ['listen' as const, 'correct' as const] : []), 'prepare', 'translate', 'checks', 'review', 'escalate', ...(isLab ? ['ready' as const] : ['in review' as const, 'uploaded' as const])]);
	const outcome = $derived(job?.state === 'ready' ? job.outcome : undefined);
	const byStep = $derived.by(() => {
		const m: Partial<Record<AIStep | 'listen' | 'correct', AIJobRequest[]>> = {};
		for (const r of data?.requests ?? []) (m[r.step] ??= []).push(r);
		return m;
	});
	// at: where the job is in stages (checks sit between translate and review;
	// a translation waiting for you is at "in review").
	const at = $derived.by(() => {
		if (!job) return 0;
		if (job.state === 'ready') return outcome === 'in_review' ? stages.indexOf('in review') : stages.length;
		if (job.step === 'ready') return isLab ? stages.indexOf('ready') : stages.indexOf('in review');
		return Math.max(stages.indexOf(job.step), 0);
	});
	function stageState(s: Stage, i: number): 'done' | 'current' | 'waiting' | 'skipped' | 'failed' {
		if (!job) return 'waiting';
		const reused = s === 'prepare' && !byStep.prepare && !!job.bible;
		if (i < at) {
			if (s === 'in review') return outcome === 'uploaded' && job.written_by === 'ai_checks' ? 'skipped' : 'done';
			if (s === 'uploaded') return outcome === 'uploaded' ? 'done' : 'skipped';
			if (s === 'checks' || s === 'ready') return 'done';
			return byStep[s as AIStep | 'listen' | 'correct'] || reused ? 'done' : 'skipped';
		}
		if (i === at) return job.state === 'failed' ? 'failed' : job.state === 'running' || outcome === 'in_review' ? 'current' : 'waiting';
		return 'waiting';
	}
	const mark = { done: '●', current: '◐', waiting: '○', skipped: '—', failed: '✕' };
	const checksLine = (score?: number) => `AI checks ${score ?? '–'}${job?.checks_min ? ` ${(score ?? 0) >= job.checks_min ? '≥' : '<'} ${job.checks_min}` : ''}`;
	function stageNote(s: Stage, st: string): string {
		if (!job) return '';
		if (s === 'prepare' && !byStep.prepare && job.bible) return 'reused';
		if (s === 'checks') return st === 'done' ? `${job.flags?.length ?? 0} flagged` : '';
		if (s === 'ready') return job.state !== 'ready' ? '' : 'sample translated';
		if (s === 'in review') {
			if (job.state === 'running' && st === 'current') return 'making the draft';
			if (outcome === 'in_review') return `waiting for you${job.auto_write ? ` · ${checksLine(job.checks_score)}` : ''}`;
			if (outcome === 'uploaded') return job.written_by === 'ai_checks' ? `skipped: ${checksLine(job.ai_score)}` : 'checked by you';
			if (outcome === 'discarded') return 'rejected';
			return '';
		}
		if (s === 'uploaded') {
			if (outcome === 'uploaded') return `in Plex · written by ${job.written_by === 'ai_checks' ? 'the AI checks' : 'you'}`;
			if (outcome === 'discarded') return 'draft discarded';
			return '';
		}
		if (s === 'listen' && st === 'current' && job.step_total) return `${job.step_done} / ${job.step_total} min`;
		if (s === 'correct' && job.audio && st === 'done') return `${Object.keys(job.audio.name_fixes ?? {}).length} names · ${job.audio.fixed} fixed · ${job.audio.dropped} dropped`;
		const rs = latest(byStep[s as AIStep | 'listen' | 'correct'] ?? []);
		if (!rs.length) return st === 'skipped' ? 'nothing to do' : '';
		return `${rs.filter((r) => r.state === 'done').length}/${rs.length}`;
	}
	// latest keeps the last try of each chunk.
	function latest(rs: AIJobRequest[]) {
		const m = new Map<number, AIJobRequest>();
		for (const r of rs) m.set(r.chunk, r);
		return [...m.values()];
	}
	const sum = (rs: AIJobRequest[], f: (r: AIJobRequest) => number) => rs.reduce((a, r) => a + f(r), 0);
	const all = $derived(data?.requests ?? []);
	const inTokens = $derived(sum(all, (r) => r.prompt_tokens));
	const cachedTokens = $derived(sum(all, (r) => r.cached_tokens));
	const range = (r: AIJobRequest) =>
		!r.nums.length ? '—' : r.nums.length === r.nums[r.nums.length - 1] - r.nums[0] + 1 ? `${r.nums[0]}–${r.nums[r.nums.length - 1]}` : `${r.nums.length} cues`;
	const when = (at: string) => (at ? new Date(at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' }) : '');
	type Bible = {
		characters?: { name: string; gender: string; note?: string }[];
		address?: { from: string; to: string; form: string }[];
		glossary?: { source: string; target: string }[];
		tone?: string;
		notes?: string[];
	};
	const bible = $derived.by((): Bible | null => {
		try {
			return job?.bible ? JSON.parse(job.bible) : null;
		} catch {
			return null;
		}
	});
	const stateBadge: Record<string, string> = {
		running: 'bg-sky', ready: 'bg-grass', failed: 'bg-cherry', cancelled: 'bg-paper text-ink',
		uploaded: 'bg-grass', in_review: 'bg-sun', discarded: 'bg-paper text-ink'
	};
	const badgeText = $derived(outcome === 'in_review' ? 'in review' : outcome === 'discarded' ? 'draft discarded' : outcome ?? job?.state ?? '');
</script>

<svelte:head><title>Job #{id} · Metadatarr</title></svelte:head>

<BackLink href="/jobs" label="Jobs" />

{#if notFound}
	<p class="mt-6 card-sticker p-6 text-center">No job #{id}.</p>
{:else if !job}
	{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{:else}<p class="mt-6 text-muted">Loading…</p>{/if}
{:else}
	<div class="mt-2 flex flex-wrap items-center gap-3">
		<h1 class="text-3xl font-bold">Job #{job.id}</h1>
		<span class="badge-sticker rounded-full px-2 py-0.5 text-xs font-semibold {stateBadge[outcome ?? job.state]}">{badgeText}</span>
		<span class="ml-auto flex gap-2 text-sm">
			{#if outcome === 'uploaded'}
				<a class="btn-sticker bg-card px-3 py-1 text-ink" href={subtitlesHref(job.rating_key, job.lang)}>Open the item</a>
			{:else if job.draft_id && !outcome}
				<a class="btn-sticker px-3 py-1 font-semibold" href={subtitlesHref(job.rating_key, job.lang, job.draft_id)}>Open draft</a>
			{/if}
			{#if job.state === 'failed'}
				<button type="button" class="btn-sticker px-3 py-1" disabled={busy} onclick={() => act('retry')}>Retry</button>
			{/if}
			{#if job.state === 'running'}
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={busy} onclick={() => act('cancel')}
					title="Answers still due are recorded but not used (OpenRouter batches can't be cancelled)">Cancel</button>
			{/if}
		</span>
	</div>
	<p class="mt-1 text-muted">
		<a href="/items/{job.rating_key}" class="font-semibold text-ink hover:underline">{job.title || job.rating_key}</a>
		{#if job.audio}
			· <span class="badge-sticker rounded-full px-2 py-0.5 text-xs font-semibold">From the audio</span> {Math.round(job.audio.seconds / 60)} min, track #{job.audio.stream} → <span class="font-mono">{job.lang}</span>
		{:else}
		· track #{job.reference_id} → <span class="font-mono">{job.lang}</span>
		{/if}
		· {job.mode === 'batch' ? 'background job (OpenRouter Batch API)' : 'translated now'}
		· started {new Date(job.created_at).toLocaleString()}
	</p>
	{#if error}<p class="mt-2 text-sm text-danger" role="alert">{error}</p>{/if}
	{#if job.error}<p class="mt-2 rounded-lg bg-cherry/30 p-2 text-sm" role="alert">{job.error}</p>{/if}

	<!-- The pipeline -->
	<ol class="mt-5 flex flex-wrap gap-x-2 gap-y-3 text-sm" aria-label="Steps">
		{#each stages as s, i (s)}
			{@const st = stageState(s, i)}
			<li class="flex items-center gap-2">
				{#if i > 0}<span class="h-0.5 w-6 bg-line/40" aria-hidden="true"></span>{/if}
				<span class="flex flex-col items-center">
					<span class="text-lg leading-none {st === 'failed' ? 'text-danger' : st === 'current' ? 'text-link' : ''}" aria-hidden="true">{mark[st]}</span>
					<span class="font-semibold">{s}</span>
					<span class="text-xs text-muted">{st === 'waiting' ? 'waiting' : stageNote(s, st) || st}</span>
				</span>
			</li>
		{/each}
	</ol>

	{#if job.audio && job.audio.lines}
		<section class="mt-4 card-sticker p-4 text-sm" aria-label="What was heard">
			<h2 class="font-semibold">✦ What was heard</h2>
			<p class="mt-1">{job.audio.lines.toLocaleString()} lines · {job.audio.doubtful} doubted by the speech checks{#each Object.entries(job.audio.flags ?? {}) as [f, n] (f)} · {f} {n}{/each}</p>
			{#if job.audio.name_fixes && Object.keys(job.audio.name_fixes).length}
				<p class="mt-1 text-muted">Names corrected: {#each Object.entries(job.audio.name_fixes) as [a, b], i (a)}{i ? ', ' : ''}<span class="font-mono">{a} → {b}</span>{/each}</p>
			{/if}
			<p class="mt-1 text-muted">Timing score {job.audio.timing}%{#if job.audio.fixed || job.audio.dropped} · ✦ Correct fixed {job.audio.fixed} and dropped {job.audio.dropped} lines{/if}</p>
		</section>
	{/if}

	{#if data?.calls}<OpenRouterCalls calls={data.calls} />{/if}

	{#if outcome === 'uploaded'}
		<p class="mt-5 rounded-lg bg-grass/30 p-3 text-sm">
			<b>In Plex.</b>
			{#if job.written_by === 'ai_checks'}Written automatically: AI checks score {job.ai_score}{job.checks_min ? `, the minimum is ${job.checks_min}` : ''} (“Write good matches to Plex”).{:else}Written by you from the review.{/if}
		</p>
	{:else if outcome === 'discarded'}
		<p class="mt-5 rounded-lg bg-paper p-3 text-sm"><b>Draft discarded.</b> It was rejected in the review: nothing was written to Plex.</p>
	{:else if outcome === 'in_review' && job.draft_id}
		<p class="mt-5 rounded-lg bg-sun/30 p-3 text-sm">
			<b>Not in Plex yet.</b>
			{#if job.held}{job.held.replace(/^left for review: /, '').replace(/: it waits in review$/, '')}: review it below.{:else}Review it below.{/if}
		</p>
		<section class="mt-4 card-sticker p-4" aria-label="Review this translation">
			<DraftReview ratingKey={job.rating_key} lang={job.lang} draftId={job.draft_id} jobLink={false} onvalidated={load} onrejected={load}>
				{#snippet heading({ actions })}
					<div class="flex flex-wrap items-start justify-between gap-4">
						<div>
							<h2 class="text-xl font-semibold">Review this translation</h2>
							<span class="text-sm text-muted">The same screen as Review. {job.checks_score === undefined ? '' : job.auto_write ? checksLine(job.checks_score) : `AI checks ${job.checks_score}`}</span>
						</div>
						{#if actions}{@render actions()}{/if}
					</div>
				{/snippet}
			</DraftReview>
		</section>
	{/if}

	{#if outcome === 'in_review' && job.draft_id}
		<details class="mt-4 card-sticker p-4 text-sm">
			<summary class="cursor-pointer font-semibold">Cost, steps and log</summary>
			{@render details()}
		</details>
	{:else}
		{@render details()}
	{/if}
{/if}

{#snippet details()}
	{#if job}
		<!-- Cost -->
		<section class="mt-5 card-sticker p-4 text-sm" aria-label="Cost">
			<p>
				Estimated <b>{usd(job.estimate)}</b> · spent so far <b>{usd(job.cost)}</b>
				· at the listed {job.mode === 'batch' ? 'batch ' : ''}prices {usd(job.est_cost)}
			</p>
			<p class="mt-1 text-xs text-muted">
				{all.length} request{all.length === 1 ? '' : 's'} · {inTokens.toLocaleString()} input tokens, of which
				{cachedTokens.toLocaleString()} ({inTokens ? Math.round((cachedTokens * 100) / inTokens) : 0} %) served from the provider's cache
				· {sum(all, (r) => r.output_tokens).toLocaleString()} output tokens, of which {sum(all, (r) => r.reasoning_tokens).toLocaleString()} reasoning.
				{#if job.mode === 'batch'}OpenRouter reports a batch's cost, not each request's: it is shared out in proportion to their tokens.{/if}
			</p>
		</section>

		<!-- Steps -->
		{#each aiSteps as step (step)}
			{@const rs = byStep[step] ?? []}
			{@const cfg = job.steps[step]}
			<details class="mt-4 card-sticker p-4 text-sm" open={rs.length > 0 || (step === 'prepare' && !!job.bible)}>
				<summary class="cursor-pointer">
					<span class="font-semibold">{aiSteps.indexOf(step) + (step === 'prepare' || step === 'translate' ? 1 : 2)}. {step}</span>
					<span class="text-muted">
						{#if cfg?.model}· <span class="font-mono">{cfg.model}</span>{cfg.reasoning ? ` · reasoning ${cfg.reasoning}` : ''}{:else}· off{/if}
						{#if rs.length}· {rs.length} request{rs.length === 1 ? '' : 's'} · {usd(sum(rs, (r) => r.cost))}{/if}
						{#if step === 'prepare' && !rs.length && job.bible}· reused from another job of the same show or film: no cost{/if}
					</span>
				</summary>

				{#if rs.length}
					<div class="mt-2 overflow-x-auto">
						<table class="w-full text-left text-xs [&_td]:px-1.5 [&_th]:px-1.5">
							<thead class="text-muted">
								<tr><th class="py-1">Chunk</th><th>Cues</th><th>Try</th><th>State</th><th>Batch</th><th class="text-right">In (cached)</th><th class="text-right">Out (reasoning)</th><th class="text-right">Listed</th><th class="text-right">Cost</th><th></th></tr>
							</thead>
							<tbody>
								{#each rs as r (r.id)}
									<tr class="border-t border-line/20 align-top">
										<td class="py-1">{r.chunk + 1}</td>
										<td>{range(r)}</td>
										<td>{r.attempt}</td>
										<td>{r.state === 'done' ? '✅' : r.state === 'failed' ? '❌' : '⏳'} {r.state}
											{#if r.error}<span class="block max-w-[18rem] text-danger">{r.error}</span>{/if}</td>
										<td class="max-w-[10rem] truncate font-mono" title={r.batch_id}>{r.batch_id ? `${r.batch_id}${r.provider ? ` · ${r.provider}` : ''}` : '—'}</td>
										<td class="text-right">{r.prompt_tokens.toLocaleString()} ({r.cached_tokens.toLocaleString()}{r.cache_write_tokens ? `, +${r.cache_write_tokens.toLocaleString()} written` : ''})</td>
										<td class="text-right">{r.output_tokens.toLocaleString()} ({r.reasoning_tokens.toLocaleString()})</td>
										<td class="text-right">{usd(r.est_cost)}</td>
										<td class="text-right font-semibold">{usd(r.cost)}</td>
										<td class="text-right">{when(r.finished_at)}</td>
									</tr>
									<tr>
										<td colspan="10" class="pb-2">
											<details>
												<summary class="cursor-pointer text-link">Prompt and answer</summary>
												<p class="mt-1 text-muted">After the shared prefix (below), this request's message:</p>
												<pre class="mt-1 max-h-64 overflow-auto whitespace-pre-wrap rounded bg-paper p-2 font-mono">{r.user}</pre>
												<p class="mt-1 text-muted">Raw answer{r.max_tokens ? ` (max ${r.max_tokens.toLocaleString()} tokens)` : ''}:</p>
												<pre class="mt-1 max-h-64 overflow-auto whitespace-pre-wrap rounded bg-paper p-2 font-mono">{r.answer || '—'}</pre>
											</details>
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				{/if}

				{#if step === 'prepare' && bible}
					<div class="mt-2 grid gap-2 text-xs sm:grid-cols-[7rem_1fr]">
						<span class="font-semibold">Characters</span>
						<span>{(bible.characters ?? []).map((c) => `${c.name} (${c.gender})${c.note ? `: ${c.note}` : ''}`).join(' · ') || '—'}</span>
						<span class="font-semibold">Address</span>
						<span>{(bible.address ?? []).map((a) => `${a.from} → ${a.to}: ${a.form}`).join(' · ') || '—'}</span>
						<span class="font-semibold">Glossary</span>
						<span>{(bible.glossary ?? []).map((g) => `${g.source} → ${g.target}`).join(' · ') || '—'}</span>
						<span class="font-semibold">Tone</span>
						<span>{bible.tone || '—'}</span>
						{#if bible.notes?.length}<span class="font-semibold">Notes</span><span>{bible.notes.join(' · ')}</span>{/if}
					</div>
					<details class="mt-2 text-xs">
						<summary class="cursor-pointer text-link">The bible as sent to the other steps</summary>
						<pre class="mt-1 max-h-64 overflow-auto whitespace-pre-wrap rounded bg-paper p-2 font-mono">{job.bible}</pre>
					</details>
				{/if}

				{#if step === 'translate' && job.flags && at > stages.indexOf('checks')}
					<h3 class="mt-3 font-semibold">Checks (Go, free)</h3>
					<p class="text-xs text-muted">
						The rules after this step: at most 2 lines of 42 characters, about 17 characters per second, no line missing or left
						untranslated, balanced &lt;i&gt; tags, the bible's terms. {job.flags.length} cue{job.flags.length === 1 ? '' : 's'} flagged now (after the review and escalate steps, if they ran).
					</p>
					{#if job.flags.length}
						<ul class="mt-1 max-h-48 overflow-auto text-xs">
							{#each job.flags.slice(0, 200) as f (f.n)}<li><span class="font-mono">{f.n}</span>: {f.issues.join(', ')}</li>{/each}
						</ul>
					{/if}
				{/if}

				{#if (step === 'review' || step === 'escalate') && job.corrections?.some((c) => c.step === step)}
					{@const cs = job.corrections.filter((c) => c.step === step)}
					<h3 class="mt-3 font-semibold">{cs.length} correction{cs.length === 1 ? '' : 's'}</h3>
					<div class="overflow-x-auto">
						<table class="mt-1 w-full text-left text-xs [&_td]:px-1.5 [&_th]:px-1.5">
							<thead class="text-muted"><tr><th class="py-1">Cue</th><th>Before</th><th>After</th><th>Why</th></tr></thead>
							<tbody>
								{#each cs as c (c.n)}
									<tr class="border-t border-line/20 align-top">
										<td class="py-1 font-mono">{c.n}</td>
										<td class="whitespace-pre-line text-danger line-through decoration-1">{c.before || '(empty)'}</td>
										<td class="whitespace-pre-line text-ok">{c.after}</td>
										<td>{c.why}</td>
									</tr>
								{/each}
							</tbody>
						</table>
					</div>
				{/if}
			</details>
		{/each}

		<details class="mt-4 card-sticker p-4 text-sm">
			<summary class="cursor-pointer font-semibold">Shared prefix <span class="font-normal text-muted">(every request starts with it, so providers serve it from their cache: rules, the work, the whole source script, no timing)</span></summary>
			<pre class="mt-2 max-h-96 overflow-auto whitespace-pre-wrap rounded bg-paper p-2 font-mono text-xs">{data?.prefix}</pre>
		</details>

		{#if data?.batches.length}
			<section class="mt-4 card-sticker p-4 text-sm">
				<h2 class="font-semibold">OpenRouter batches</h2>
				<div class="mt-1 overflow-x-auto">
				<table class="mt-1 w-full text-left text-xs [&_td]:px-1.5 [&_th]:px-1.5">
					<thead class="text-muted"><tr><th class="py-1">Batch</th><th>Model</th><th>Provider</th><th>State</th><th class="text-right">Requests</th><th class="text-right">Batch cost</th><th>Submitted</th><th>Finished</th></tr></thead>
					<tbody>
						{#each data.batches as b (b.id)}
							<tr class="border-t border-line/20">
								<td class="py-1 font-mono">{b.id}</td><td class="font-mono">{b.model}</td><td>{b.provider || '—'}</td><td>{b.state}</td>
								<td class="text-right">{b.requests}</td><td class="text-right">{usd(b.cost)}</td><td>{when(b.submitted_at)}</td><td>{when(b.finished_at)}</td>
							</tr>
						{/each}
					</tbody>
				</table>
				</div>
				<p class="mt-1 text-xs text-muted">A batch can hold the requests of several jobs: its cost covers all of them.</p>
			</section>
		{/if}

		<section class="mt-4 card-sticker p-4 text-sm">
			<h2 class="font-semibold">Log</h2>
			<ol class="mt-1 space-y-0.5 font-mono text-xs">
				{#each job.log ?? [] as l, i (i)}<li><span class="text-muted">{when(l.at)}</span> {l.msg}</li>{/each}
			</ol>
		</section>
	{/if}
{/snippet}

