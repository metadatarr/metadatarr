<script lang="ts">
	import { usd, type AIJobDetail, type AIJobRequest, type AIStep } from '#lib/api.ts';
	import { clock, stepNames, type StepCalls } from '#lib/calls.ts';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { modelShort } from '#lib/presets.ts';
	import { plainIssue } from '#lib/review.ts';

	// Everything a translation asked and got: what AI settled first, what it
	// corrected, the lines still doubtful, then each request with its tokens.
	let { data }: { data: AIJobDetail } = $props();

	const job = $derived(data.job);
	const n = (v: number) => v.toLocaleString();
	const sum = (rs: AIJobRequest[], f: (r: AIJobRequest) => number) => rs.reduce((a, r) => a + f(r), 0);
	const steps = $derived([...new Set(data.requests.map((r) => r.step))].map((step) => ({ step, rs: data.requests.filter((r) => r.step === step) })));
	const lines = (r: AIJobRequest) => (!r.nums.length ? '' : r.nums.length === r.nums.at(-1)! - r.nums[0] + 1 ? `lines ${r.nums[0]} to ${r.nums.at(-1)}` : `${r.nums.length} lines`);
	type Settled = {
		characters?: { name: string; gender: string; note?: string }[];
		address?: { from: string; to: string; form: string }[];
		glossary?: { source: string; target: string }[];
		tone?: string;
		notes?: string[];
	};
	const settled = $derived.by<[string, string][]>(() => {
		let b: Settled;
		try {
			b = JSON.parse(job.bible ?? '');
		} catch {
			return [];
		}
		return ([
			['Characters', b.characters?.map((c) => `${c.name} (${c.gender})${c.note ? `, ${c.note}` : ''}`).join('; ')],
			['Who says “tu” or “vous”', b.address?.map((a) => `${a.from} to ${a.to}: ${a.form}`).join('; ')],
			['Words kept the same', b.glossary?.map((g) => `${g.source} is ${g.target}`).join('; ')],
			['Tone', b.tone], ['Notes', b.notes?.join('; ')]
		] as [string, string | undefined][]).filter((x): x is [string, string] => !!x[1]);
	});
	const summary = 'cursor-pointer py-2.5 font-semibold';
	const pre = 'mt-1 max-h-72 overflow-auto rounded-lg bg-field p-3 font-mono text-xs whitespace-pre-wrap [overflow-wrap:anywhere]';
</script>

<section class="divide-y divide-line border-y border-line" aria-label="Everything it did">
	{#if settled.length}
		<details><summary class={summary}>Names and tone <span class="font-normal text-muted">settled before translating</span></summary>
			<dl class="grid gap-x-4 gap-y-1.5 pb-3 text-sm md:grid-cols-[12rem_1fr]">{#each settled as [k, v] (k)}<dt class="text-muted">{k}</dt><dd class="max-md:mb-1.5">{v}</dd>{/each}</dl></details>
	{/if}
	{#if job.corrections?.length}
		<details><summary class={summary}>{n(job.corrections.length)} line{job.corrections.length === 1 ? '' : 's'} corrected</summary>
			<ul class="flex flex-col gap-2.5 pb-3 text-sm">{#each job.corrections as c, i (i)}<li><span class="font-mono text-muted">{c.n}</span> <span class="text-muted line-through">{c.before || '(empty)'}</span><br />{c.after} <span class="text-muted">{c.why}</span></li>{/each}</ul></details>
	{/if}
	{#if job.flags?.length}
		<details><summary class={summary}>{n(job.flags.length)} line{job.flags.length === 1 ? '' : 's'} still doubtful <span class="font-normal text-muted">too long, too fast or a word that changes</span></summary>
			<ul class="pb-3 text-sm">{#each job.flags.slice(0, 200) as f (f.n)}<li><span class="font-mono text-muted">{f.n}</span> {f.issues.map(plainIssue).join('. ')}</li>{/each}</ul></details>
	{/if}
	{#each steps as { step, rs } (step)}
		<details><summary class={summary}>{stepNames[step as StepCalls['step']]} <span class="font-normal text-muted">{rs.length} request{rs.length === 1 ? '' : 's'}, {usd(sum(rs, (r) => r.cost))}{job.steps[step as AIStep]?.model ? `, ${modelShort(job.steps[step as AIStep]!.model)}${job.steps[step as AIStep]!.reasoning ? `, thinking: ${job.steps[step as AIStep]!.reasoning}` : ''}` : ''}</span></summary>
			<ul class="divide-y divide-line pb-2 pl-3 text-sm">
				{#each rs as r (r.id)}
					<li class="py-2"><div class="flex flex-wrap items-center gap-x-3 gap-y-0.5"><b class="font-semibold">Part {r.chunk + 1}</b><span class="text-muted">{lines(r)}{r.attempt > 1 ? `, try ${r.attempt}` : ''}</span>
							<StatusChip tone={r.state === 'done' ? 'ok' : r.state === 'failed' ? 'danger' : 'run'} label={{ pending: 'Waiting', submitted: 'Sent', done: 'Answered', failed: 'Failed' }[r.state]} />
							<span class="ml-auto font-mono">{usd(r.cost)}</span></div>
						{#if r.error}<p class="text-danger">{r.error}</p>{/if}
						<p class="text-muted">{n(r.prompt_tokens)} tokens in, {n(r.cached_tokens)} from the cache{r.cache_write_tokens ? ` (${n(r.cache_write_tokens)} written to it)` : ''}, {n(r.output_tokens)} out, {n(r.reasoning_tokens)} of them thinking. {usd(r.est_cost)} at the listed price.{r.finished_at ? ` ${clock(r.finished_at)}.` : ''}{r.batch_id ? ` Batch …${r.batch_id.slice(-6)}${r.provider ? ` at ${r.provider}` : ''}.` : ''}</p>
						<details><summary class="cursor-pointer text-link">What was asked and answered</summary>
							<pre class={pre}>{r.user}</pre><p class="mt-2 text-muted">Answer{r.max_tokens ? `, ${n(r.max_tokens)} tokens at most` : ''}</p><pre class={pre}>{r.answer || 'None'}</pre></details></li>
				{/each}
			</ul></details>
	{/each}
	{#if data.prefix}
		<details><summary class={summary}>What every request starts with <span class="font-normal text-muted">the rules and the whole script, so the cache makes it cheaper</span></summary><pre class="{pre} mb-3">{data.prefix}</pre></details>
	{/if}
</section>
