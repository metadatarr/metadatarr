<script lang="ts">
	import { clock, day, duration, type BatchCalls, type JobCalls, type StepCalls } from '#lib/calls.ts';
	import { modelShort } from '#lib/presets.ts';

	// Where a job's OpenRouter requests are (#199, storyboard 16a–16e): what waits,
	// what is out (sent directly or in a batch) and what came back, per step and per
	// batch, with a warning when a provider is slow. It reads Metadatarr only; the
	// worker asks OpenRouter about each open batch once a minute.
	let { calls, group = false }: { calls: JobCalls; group?: boolean } = $props();

	const now = $derived(calls.now);
	const running = $derived(!calls.ended_at);
	const counts = $derived([
		{ n: calls.waiting, label: running ? 'waiting' : 'not sent', fill: 'bg-card' },
		{ n: calls.sending, label: 'sending now', fill: 'bg-sky' },
		{ n: calls.in_batch, label: 'in a batch', fill: 'bg-sky/40' },
		{ n: calls.done, label: 'answered', fill: 'bg-grass' },
		{ n: calls.failed, label: 'failed', fill: 'bg-cherry' }
	]);
	const pct = (n: number) => (calls.requests ? (n * 100) / calls.requests : 0);
	const slow = $derived(calls.batches.filter((b) => b.slow));
	const usesBatch = $derived(calls.steps.some((s) => s.how === 'batch'));
	const openBatches = $derived(calls.batches.filter((b) => !b.finished_at));
	// A finished job folds its batches into one line (16c).
	const shownBatches = $derived(running ? calls.batches : []);
	const stepName: Record<StepCalls['step'], string> = { listen: '✦ Listen', correct: '✦ Correct', prepare: 'Prepare', translate: 'Translate', review: 'Review', escalate: 'Escalate' };
	const how = (s: StepCalls) => ({ direct: 'direct', batch: 'Batch API', reused: 'reused', off: '', '': '—' })[s.how];
	const n = (v: number) => v.toLocaleString();
	function time(s: StepCalls): string {
		if (s.how === 'reused') return group ? 'bibles made before, no call' : 'bible made before, no call';
		if (!s.started_at) return running ? 'not started' : '';
		if (!running && !s.ended_at) return `${clock(s.started_at)} → stopped before the answers`;
		if (s.ended_at) return `${clock(s.started_at)} → ${clock(s.ended_at)} · ${duration(s.started_at, s.ended_at)}`;
		return `since ${clock(s.started_at)} · ${duration(s.started_at, now)}`;
	}
	const failedCell = (s: StepCalls) => (s.failed ? `${s.failed}${s.retried ? ` → ${s.retried} retried` : ''}` : '0');
	const state = (b: BatchCalls) => b.state.replace('_', ' ');
	const stateFill = (b: BatchCalls) => (b.state === 'completed' ? 'bg-grass' : ['failed', 'expired', 'cancelled'].includes(b.state) ? 'bg-cherry' : 'bg-sky');
	const steps = $derived(calls.steps.filter((s) => s.how !== 'off'));
	const off = $derived(calls.steps.filter((s) => s.how === 'off').map((s) => stepName[s.step]));
	const stepLine = (s: StepCalls) =>
		s.how !== 'reused' && !s.started_at ? (running ? 'not started' : '—') : [how(s), s.in_batch ? `${n(s.in_batch)} in a batch` : '', s.sending ? `${s.sending} sending` : '', s.waiting ? `${n(s.waiting)} waiting` : '',
			s.done || s.started_at ? `${n(s.done)} answered` : '', s.failed ? `${s.failed} failed` : '', s.how === 'reused' ? '' : s.started_at ? duration(s.started_at, s.ended_at || now) : '']
			.filter(Boolean).join(' · ');
</script>

<section class="mt-4 card-sticker p-3 sm:p-4" aria-labelledby="calls-title">
	<div class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
		<h2 id="calls-title" class="text-xl font-semibold">OpenRouter calls</h2>
		<span class="text-sm text-muted">
			{#if running}started {clock(calls.started_at)} · {duration(calls.started_at, now)}{:else}{clock(calls.started_at)} → {clock(calls.ended_at)} · {duration(calls.started_at, calls.ended_at)}{/if}{#if calls.last_answer_at}{' '}· last answer {clock(calls.last_answer_at)}{/if}
		</span>
	</div>

	{#if !calls.requests}
		<p class="mt-2 text-sm text-muted">{running ? 'No request yet.' : 'No OpenRouter call: a translation made before was reused.'}</p>
	{:else}
		{#each running ? slow : [] as b (b.id)}
			<div role="status" class="mt-3 rounded-xl border-[3px] border-line bg-sun/70 p-3 text-sm text-on-fill">
				<b class="block text-base">Waiting on {b.provider || 'the provider'} for {duration(b.progress_at, now)}</b>
				OpenRouter has {b.done ? `answered only ${n(b.done)} of the ${n(b.requests)} requests of batch …${b.id.slice(-4)} so far` : `not answered any of the ${n(b.requests)} requests of batch …${b.id.slice(-4)} yet`}.
				That happens with a busy provider: OpenRouter keeps the batch{b.expires_at ? ` until ${day(b.expires_at, now)}` : ' up to 24 h'}. If it expires, its requests are retried once.
				<span class="mt-1 block opacity-80">Nothing is wrong on your side. You can leave the job running, or cancel it (paid answers that arrive later are not used).</span>
			</div>
		{/each}

		<div class="mt-3 flex flex-wrap items-center gap-2">
			{#each counts as c (c.label)}
				<span class="badge-sticker rounded-lg px-2 py-0.5 text-xs sm:text-sm {c.fill} {c.fill === 'bg-card' ? 'text-ink' : ''}"><b>{n(c.n)}</b> {c.label}</span>
			{/each}
			<span class="ml-auto text-xs text-muted">{n(calls.requests)} request{calls.requests === 1 ? '' : 's'} · {n(calls.done)} answered{calls.retried ? ` · ${calls.retried} retried` : ''}</span>
		</div>
		<div class="mt-2 flex h-3 overflow-hidden rounded-full border-2 border-line bg-card" role="img"
			aria-label="{n(calls.done)} of {n(calls.requests)} requests answered, {n(calls.in_batch + calls.sending)} out at OpenRouter">
			<div class="bg-grass" style="width: {pct(calls.done)}%"></div>
			<div class="bg-sky" style="width: {pct(calls.sending)}%"></div>
			<div class="bg-[repeating-linear-gradient(45deg,var(--color-sky)_0_6px,transparent_6px_12px)]" style="width: {pct(calls.in_batch)}%"></div>
			<div class="bg-cherry" style="width: {pct(calls.failed - calls.retried)}%"></div>
		</div>

		<!-- Per step: a table on a computer, one line each on a phone (16e). -->
		<div class="mt-3 hidden overflow-x-auto sm:block">
			<table class="w-full text-left text-sm [&_td]:px-2 [&_td]:py-1 [&_th]:px-2">
				<thead class="text-xs text-muted">
					<tr><th>Step</th><th>Model</th><th>How</th><th>Waiting</th><th>Sending</th><th>In a batch</th><th>Answered</th><th>Failed</th><th>Time</th></tr>
				</thead>
				<tbody>
					{#each calls.steps as s (s.step)}
						<tr class="border-t border-line/20 {s.how === 'off' ? 'text-muted' : ''}">
							<td class="whitespace-nowrap {s.how === 'off' ? '' : 'font-semibold'}">{stepName[s.step]}{s.step === 'prepare' && group ? ' (bibles)' : ''}</td>
							{#if s.how === 'off'}
								<td colspan="8">off in this preset</td>
							{:else}
								<td class="whitespace-nowrap">{s.model ? modelShort(s.model) : '—'}</td>
								<td class="whitespace-nowrap">{how(s)}</td>
								{#if s.how === 'reused' || !s.started_at}
									<td>—</td><td>—</td><td>—</td><td>—</td><td>—</td>
								{:else}
									<td>{n(s.waiting)}</td><td>{n(s.sending)}</td><td>{n(s.in_batch)}</td><td>{n(s.done)}</td><td class="whitespace-nowrap">{failedCell(s)}</td>
								{/if}
								<td>{time(s)}</td>
							{/if}
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		<ul class="mt-3 space-y-0.5 text-xs sm:hidden">
			{#each steps as s (s.step)}
				<li><b>{stepName[s.step]}</b> · {stepLine(s) || 'not started'}</li>
			{/each}
			{#if off.length}<li class="text-muted">{off.join(', ')}: off</li>{/if}
		</ul>

		{#if calls.in_flight.length}
			<div class="mt-3 rounded-xl border-2 border-line p-2 text-sm">
				<b>Sending now ({calls.sending})</b>
				<ul class="mt-1 space-y-0.5 text-xs sm:text-sm">
					{#each calls.in_flight as f (`${f.job_id}-${f.step}-${f.chunk}-${f.attempt}`)}
						<li>
							{#if group}<a href="/jobs/{f.job_id}" class="font-mono underline">#{f.job_id}</a>{' '}{/if}{stepName[f.step as StepCalls['step']] ?? f.step} chunk {f.chunk + 1}{#if f.attempt > 1}{' '}({f.attempt === 2 ? '2nd' : `${f.attempt}th`} try{f.retry ? `: ${f.retry}` : ''}){/if}
							· sent {clock(f.sent_at)} · <b>{duration(f.sent_at, now)}</b>
						</li>
					{/each}
				</ul>
			</div>
		{/if}

		{#if shownBatches.length}
			<h3 class="mt-3 text-sm font-semibold">Batches at OpenRouter ({calls.batches.length})</h3>
			<div class="mt-1 space-y-2">
				{#each shownBatches as b (b.id)}
					{@const out = Math.max(0, b.requests - b.done - b.failed)}
					<div class="rounded-xl border-2 border-line p-2 {b.slow ? 'bg-sun/20' : ''}">
						<div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
							<span class="font-mono text-xs" title={b.id}>…{b.id.slice(-4)}</span>
							<span class="badge-sticker rounded-full px-2 text-xs {stateFill(b)}">{state(b)}</span>
							<span>at <b>{b.provider || 'a provider not known yet'}</b></span>
							<span class="ml-auto"><b>{n(b.done)}</b> of {n(b.requests)} answered{b.failed ? ` · ${n(b.failed)} failed` : ''}</span>
						</div>
						<div class="mt-1 flex h-2.5 overflow-hidden rounded-full border-2 border-line bg-card" aria-hidden="true">
							<div class="bg-grass" style="width: {b.requests ? (b.done * 100) / b.requests : 0}%"></div>
							{#if !b.finished_at}<div class="bg-[repeating-linear-gradient(45deg,var(--color-sky)_0_6px,transparent_6px_12px)]" style="width: {b.requests ? (out * 100) / b.requests : 0}%"></div>{/if}
						</div>
						<div class="mt-1 flex flex-wrap gap-x-4 text-xs text-muted">
							<span>sent {clock(b.submitted_at)}</span>
							{#if b.finished_at}
								<span>answered {clock(b.finished_at, true)} · {duration(b.submitted_at, b.finished_at)}{b.cost ? ` · $${b.cost.toFixed(3)}` : ''}</span>
							{:else}
								<span>waiting <b class="text-ink">{duration(b.submitted_at, now)}</b></span>
								<span>OpenRouter checked {b.checked_at ? `${duration(b.checked_at, now)} ago` : 'not yet'}</span>
								{#if b.expires_at}<span>expires {day(b.expires_at, now)}</span>{/if}
							{/if}
							{#if group && b.mine !== b.requests}<span>{n(b.mine)} of its requests are this job's</span>{/if}
						</div>
					</div>
				{/each}
			</div>
		{:else if calls.batches.length}
			<details class="mt-3 text-sm">
				<summary class="cursor-pointer text-muted">{calls.batches.length} finished batch{calls.batches.length === 1 ? '' : 'es'}</summary>
				<ul class="mt-1 space-y-0.5 text-xs">
					{#each calls.batches as b (b.id)}
						<li><span class="font-mono">…{b.id.slice(-4)}</span> · {state(b)} at {b.provider || '?'} · {n(b.done)} of {n(b.requests)} answered · {duration(b.submitted_at, b.finished_at)}</li>
					{/each}
				</ul>
			</details>
		{/if}

		{#if running}
			<p class="mt-2 text-xs text-muted">
				{#if usesBatch && openBatches.length}Batch API: half price, OpenRouter answers within minutes to hours (24 h at most). Nothing to do: Metadatarr checks the batches once a minute and goes on by itself.
				{:else}Direct calls: Metadatarr waits for each answer (usually seconds), at most 4 at once.{/if}
			</p>
		{/if}
	{/if}
</section>
