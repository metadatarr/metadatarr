<script lang="ts">
	import { usd } from '#lib/api.ts';
	import { clock, day, duration, stepNames, type BatchCalls, type JobCalls, type StepCalls } from '#lib/calls.ts';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import type { Tone } from '#lib/library.ts';
	import { modelShort } from '#lib/presets.ts';

	// Where a job's requests to OpenRouter are (#199): what waits, what is out and
	// what came back, per step and per batch. It reads Metadatarr only; the server
	// asks OpenRouter about each open batch once a minute.
	let { calls, group = false }: { calls: JobCalls; group?: boolean } = $props();

	const n = (v: number) => v.toLocaleString();
	const running = $derived(!calls.ended_at);
	const slow = $derived(running ? calls.batches.filter((b) => b.slow) : []);
	const counts = $derived([
		calls.waiting && `${n(calls.waiting)} ${running ? 'waiting' : 'not sent'}`, calls.sending && `${n(calls.sending)} sending now`, calls.in_batch && `${n(calls.in_batch)} in a batch`,
		`${n(calls.done)} answered`, calls.failed && `${n(calls.failed)} failed${calls.retried ? `, ${n(calls.retried)} tried again` : ''}`
	].filter(Boolean).join(', '));
	const how = { direct: 'at once', batch: 'in a batch', reused: 'known already', off: 'off', '': '' };
	function time(s: StepCalls): string {
		if (!s.started_at) return s.how === 'reused' ? 'No request' : running ? 'Not started' : '';
		return s.ended_at || running ? duration(s.started_at, s.ended_at || calls.now) : 'Stopped';
	}
	const tone = (b: BatchCalls): Tone => (b.slow ? 'warn' : b.state === 'completed' ? 'ok' : ['failed', 'expired', 'cancelled'].includes(b.state) ? 'danger' : 'run');
</script>

<section aria-labelledby="calls">
	<h3 id="calls">Requests to OpenRouter</h3>
	{#if !calls.requests}<p class="text-sm text-muted">{running ? 'None yet.' : 'None: a translation made before was used again.'}</p>
	{:else}
		<p class="text-sm text-muted">{n(calls.requests)} in all: {counts}. {running ? `Started ${clock(calls.started_at)}, ${duration(calls.started_at, calls.now)} ago` : `It took ${duration(calls.started_at, calls.ended_at)}`}{calls.last_answer_at ? `, last answer ${clock(calls.last_answer_at)}` : ''}.</p>
		{#each slow as b (b.id)}
			<p role="status" class="mt-2 rounded-lg bg-warn-soft px-3 py-2 text-warn">{b.provider || 'The AI provider'} has {b.done ? `answered ${n(b.done)} of ${n(b.requests)} requests` : 'not answered yet'}, for {duration(b.progress_at, calls.now)}. That happens when it is busy: OpenRouter waits for it {b.expires_at ? `until ${day(b.expires_at, calls.now)}` : 'up to a day'}, then asks once more. You can leave it running.</p>
		{/each}
		<div class="mt-2 overflow-x-auto">
			<table class="w-full text-left text-sm [&_td]:py-1.5 [&_td]:pr-4 [&_th]:pr-4 [&_th]:pb-1">
				<thead class="text-muted"><tr><th>Step</th><th class="max-md:hidden">Model</th><th class="max-md:hidden">Sent</th><th>Answered</th><th>Failed</th><th>Time</th></tr></thead>
				<tbody>
					{#each calls.steps.filter((s) => s.how !== 'off') as s (s.step)}
						<tr class="border-t border-line"><td class="font-semibold">{stepNames[s.step]}</td><td class="whitespace-nowrap max-md:hidden">{s.model ? modelShort(s.model) : ''}</td><td class="whitespace-nowrap max-md:hidden">{how[s.how]}</td>
							<td class="font-mono">{s.started_at ? `${n(s.done)}/${n(s.done + s.waiting + s.sending + s.in_batch + s.failed - s.retried)}` : ''}</td><td class="font-mono">{s.failed || ''}</td><td class="whitespace-nowrap">{time(s)}</td></tr>
					{/each}
				</tbody>
			</table>
		</div>
		{#if calls.in_flight.length}
			<h4 class="mt-3 font-semibold">Sending now</h4>
			<ul class="text-sm text-muted">
				{#each calls.in_flight as f (`${f.job_id}-${f.step}-${f.chunk}-${f.attempt}`)}
					<li>{#if group}<a href="/jobs/{f.job_id}" class="text-link underline underline-offset-2">Job {f.job_id}</a>, {/if}{stepNames[f.step as StepCalls['step']] ?? f.step}, part {f.chunk + 1}{f.attempt > 1 ? `, try ${f.attempt}${f.retry ? ` (${f.retry})` : ''}` : ''}: sent {duration(f.sent_at, calls.now)} ago</li>
				{/each}
			</ul>
		{/if}
		{#if calls.batches.length}
			<details class="mt-3" open={running}><summary class="cursor-pointer font-semibold">{calls.batches.length} batch{calls.batches.length === 1 ? '' : 'es'} <span class="font-normal text-muted">at a lower price, answered within a day</span></summary>
				<ul class="mt-1 divide-y divide-line border-y border-line">
					{#each calls.batches as b (b.id)}
						<li class="flex flex-wrap items-center gap-x-3 gap-y-0.5 py-2 text-sm">
							<StatusChip tone={tone(b)} label={b.state.replace('_', ' ')} /><span class="font-mono text-muted" title={b.id}>…{b.id.slice(-6)}</span><span>{b.provider || 'Provider not known yet'}</span>
							<span class="ml-auto">{n(b.done)} of {n(b.requests)} answered{b.failed ? `, ${n(b.failed)} failed` : ''}</span>
							<span class="basis-full text-muted">Sent {clock(b.submitted_at)}, {b.finished_at ? `answered in ${duration(b.submitted_at, b.finished_at)}` : `${duration(b.submitted_at, calls.now)} ago`}{b.cost ? `. ${usd(b.cost)}` : ''}{group && b.mine !== b.requests ? `. ${n(b.mine)} of its requests are from this job` : ''}</span></li>
					{/each}
				</ul></details>
		{/if}
	{/if}
</section>
