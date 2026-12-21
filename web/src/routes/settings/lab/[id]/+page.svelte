<script lang="ts">
	import { onDestroy } from 'svelte';
	import { page } from '$app/state';
	import { api, aiSteps, shortDate, usd, type LabResult, type LabRunDetail } from '#lib/api.ts';
	import { stepNames } from '#lib/calls.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import SettingsScreen from '#lib/components/SettingsScreen.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { langName } from '#lib/flags.ts';
	import { modelShort } from '#lib/presets.ts';

	// A run of the translation lab (#42): its mixes side by side, then line by line.
	let data = $state.raw<LabRunDetail | null>(null);
	let error = $state('');
	let onlyDiff = $state(true);
	let timer: ReturnType<typeof setTimeout> | undefined;

	async function load() {
		clearTimeout(timer);
		try {
			data = await api<LabRunDetail>('GET', `/api/lab/runs/${page.params.id}`);
			error = '';
		} catch (e) {
			error = (e as Error).message;
		}
		if (data?.results.some((r) => r.job?.state === 'running')) timer = setTimeout(load, 5000);
	}
	$effect(() => {
		void page.params.id;
		load();
	});
	onDestroy(() => clearTimeout(timer));

	const time = (s: number) => (s < 60 ? `${s} s` : s < 3600 ? `${Math.round(s / 60)} min` : `${(s / 3600).toFixed(1)} h`);
	const k = (n: number) => (n >= 1000 ? `${(n / 1000).toFixed(1)}k` : `${n}`);
	const sum = (r: LabResult, f: 'prompt_tokens' | 'cached_tokens' | 'output_tokens' | 'reasoning_tokens') => r.steps.reduce((n, s) => n + s[f], 0);
	const scores = $derived(data?.results.map((r) => r.chrf).filter((n) => n >= 0) ?? []);
	const best = $derived(scores.length > 1 ? Math.max(...scores) : -1);
	const done = (r: LabResult) => r.job?.state === 'ready';

	// The table: what each mix cost and how well it did.
	const facts: { label: string; hint?: string; of: (r: LabResult) => string }[] = [
		{ label: 'Price', of: (r) => usd(r.job?.cost ?? 0) },
		{ label: 'Price expected', of: (r) => usd(r.estimate) },
		{ label: 'Time', of: (r) => time(r.seconds) },
		{ label: 'Doubtful lines', hint: 'Too long, missing or not translated: after translating, then at the end', of: (r) => (r.flags_translate < 0 ? '…' : `${r.flags_translate}, then ${r.flags_end < 0 || !done(r) ? '…' : r.flags_end}`) },
		{ label: 'Lines corrected', of: (r) => `${r.corrections}${r.reasons.length ? ` (${r.reasons.slice(0, 4).map((x) => `${x.reason} ${x.count}`).join(', ')})` : ''}` },
		{ label: 'Requests tried again', of: (r) => `${r.retries}${r.shifted ? `, ${r.shifted} for shifted lines` : ''}` },
		{ label: 'Text read and written', hint: 'In tokens, the unit AI is billed in', of: (r) => `${k(sum(r, 'prompt_tokens'))} read (${k(sum(r, 'cached_tokens'))} at a lower price), ${k(sum(r, 'output_tokens'))} written, ${k(sum(r, 'reasoning_tokens'))} of it thinking` }
	];

	const lines = $derived((data?.source ?? []).map((src, i) => {
		const texts = data!.results.map((r) => r.texts[i] ?? '');
		const human = data!.human[i] ?? '';
		return { n: data!.run.from + i, src, texts, human, differ: texts.length > 1 ? texts.some((t) => t !== texts[0]) : texts[0] !== human };
	}));
	const shown = $derived(lines.filter((l) => !onlyDiff || l.differ));

	// A mix that did well becomes a preset.
	let saving = $state.raw<LabResult | null>(null);
	let name = $state('');
	let busy = $state(false);
	let failed = $state('');
	let saved = $state('');
	async function save() {
		if (!saving?.job) return;
		busy = true;
		failed = '';
		try {
			await api('POST', '/api/ai/presets', { name: name.trim(), is_default: false, batch: data?.run.mode === 'batch', steps: saving.job.steps });
			saved = name.trim();
			saving = null;
		} catch (e) {
			failed = (e as Error).message;
		} finally {
			busy = false;
		}
	}
</script>

{#snippet chip(r: LabResult)}
	{#if !r.job}<StatusChip tone="neutral" label="Deleted" />
	{:else if done(r)}<StatusChip tone="ok" label="Done" />
	{:else if r.job.state === 'failed'}<StatusChip tone="danger" label="Failed" title={r.job.error} />
	{:else if r.job.state === 'cancelled'}<StatusChip tone="neutral" label="Stopped" />
	{:else}<StatusChip tone="run" label="Running{r.job.step_total > 1 ? ` ${r.job.step_done}/${r.job.step_total}` : ''}" />{/if}
{/snippet}

<SettingsScreen title="Lab run {page.params.id}" parent={{ href: '/settings/lab', label: 'Translation lab' }} wide>
	{#if error}<p class="mb-3 text-danger" role="alert">{error}</p>{/if}
	{#if saved}<p class="mb-3 text-ok" role="status">{saved} is saved. <a href="/settings/presets" class="underline underline-offset-2">Open the presets</a> to give it to a show.</p>{/if}
	{#if !data}{#if !error}<p class="text-muted">Loading…</p>{/if}
	{:else}
		{@const run = data.run}
		<p class="mb-3 text-muted"><b class="font-semibold text-ink">{run.title}</b>, into {langName(run.lang) || run.lang}, lines {run.from} to {run.to} of {run.total}, {run.mode === 'batch' ? 'at the batch price' : 'at once'}, {shortDate(run.created_at)}.</p>
		<div class="grid gap-4 md:grid-cols-2 {data.results.length > 2 ? '2xl:grid-cols-4' : ''}">
			{#each data.results as r (r.name)}
				<section class="panel flex min-w-0 flex-col" aria-label="Mix {r.name}">
					<div class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-2.5"><h2 class="text-lg">{r.name}</h2>{@render chip(r)}
						{#if r.chrf >= 0}<span class="ml-auto text-sm" title="How close its lines are to the subtitle you trust, from 0 to 100. A guide only: a line has several good translations.">Close to yours: <b class="font-mono">{r.chrf.toFixed(1)}</b>{r.chrf === best ? ', the closest' : ''}</span>{/if}</div>
					<div class="flex-1 px-4 py-3">
						{#if r.job?.state === 'failed'}<p class="mb-2 text-sm text-danger">{r.job.error}</p>{/if}
						<ul class="text-sm">{#each r.steps as s (s.step)}<li class="flex justify-between gap-3"><span class="min-w-0"><span class="text-muted">{stepNames[s.step]}:</span> {modelShort(s.model)}</span><span class="font-mono">{s.reused ? 'reused' : usd(s.cost)}</span></li>{/each}</ul>
						<dl class="mt-3 border-t border-line pt-3 text-sm">{#each facts as f (f.label)}<div class="flex justify-between gap-4 py-0.5"><dt class="shrink-0 text-muted" title={f.hint}>{f.label}</dt><dd class="text-right">{f.of(r)}</dd></div>{/each}</dl>
					</div>
					{#if r.job}<div class="flex flex-wrap gap-2 border-t border-line px-4 py-3"><button type="button" class="btn" disabled={!done(r)} onclick={() => { saving = r; name = `Lab ${run.id} ${r.name}`; failed = ''; }}>Save {r.name} as a preset…</button><a href="/jobs/{r.job.id}" class="btn">Open its job</a></div>{/if}
				</section>
			{/each}
		</div>

		<div class="mt-6 flex flex-wrap items-center gap-x-6 gap-y-2"><h2 class="text-lg">Line by line</h2>
			<label class="flex min-h-9 items-center gap-2.5"><input type="checkbox" bind:checked={onlyDiff} />Only the lines that differ</label><span class="text-sm text-muted">{shown.length} of {lines.length}</span></div>
		<div class="panel mt-2 divide-y divide-line">
			{#each shown as l (l.n)}
				<div class="grid gap-x-4 gap-y-1.5 px-4 py-2.5 md:grid-cols-[3rem_repeat(var(--n),minmax(0,1fr))]" style="--n: {1 + data.results.length + (run.human_id ? 1 : 0)}">
					<span class="font-mono text-sm text-muted">{l.n}</span>
					<p class="whitespace-pre-line text-muted">{l.src}</p>
					{#each l.texts as t, i (i)}<p class="whitespace-pre-line"><b class="mr-1.5 text-sm text-muted">{data.results[i].name}</b>{t || '…'}</p>{/each}
					{#if run.human_id}<p class="whitespace-pre-line"><b class="mr-1.5 text-sm text-muted">Yours</b>{l.human || '…'}</p>{/if}
				</div>
			{:else}<p class="px-4 py-3 text-sm text-muted">{lines.some((l) => l.texts.some(Boolean)) ? 'Every line is the same.' : 'No line is translated yet.'}</p>{/each}
		</div>
	{/if}
</SettingsScreen>

{#if saving}
	<Dialog title="Save {saving.name} as a preset" width="md:w-[28rem]" onclose={() => (saving = null)}>
		<ul class="text-sm">{#each aiSteps as s (s)}<li><span class="text-muted">{stepNames[s]}:</span> {saving.job?.steps[s]?.model ? modelShort(saving.job.steps[s].model) : 'off'}</li>{/each}</ul>
		<label class="mt-3 block text-sm text-muted">Name<input class="field mt-1 block w-full text-ink" maxlength="40" bind:value={name} /></label>
		{#if failed}<p class="mt-2 text-danger" role="alert">Not saved: {failed}</p>{/if}
		{#snippet foot()}
			<button type="button" class="btn" onclick={() => (saving = null)}>Cancel</button>
			<button type="button" class="btn btn-main" disabled={busy || !name.trim()} onclick={save}>Save the preset</button>
		{/snippet}
	</Dialog>
{/if}
