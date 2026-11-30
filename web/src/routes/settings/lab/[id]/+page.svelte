<script lang="ts">
	import BackLink from '#lib/components/BackLink.svelte';
	import { onDestroy } from 'svelte';
	import { page } from '$app/state';
	import { api, aiSteps, usd, type LabResult, type LabRunDetail } from '#lib/api.ts';

	// A translation lab run (#42): its variants side by side, then cue by cue.
	let data = $state<LabRunDetail | null>(null);
	let error = $state<string | null>(null);
	let notice = $state<string | null>(null);
	let onlyDiff = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;

	async function load() {
		clearTimeout(timer);
		try {
			data = await api<LabRunDetail>('GET', `/api/lab/runs/${page.params.id}`);
			error = null;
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

	const pct = (part: number, whole: number) => (whole ? `${Math.round((100 * part) / whole)} %` : '—');
	const duration = (s: number) => (s < 60 ? `${s} s` : s < 3600 ? `${Math.round(s / 60)} min` : `${(s / 3600).toFixed(1)} h`);
	const sum = (r: LabResult, k: 'prompt_tokens' | 'cached_tokens' | 'output_tokens' | 'reasoning_tokens') => r.steps.reduce((a, s) => a + s[k], 0);
	const k = (n: number) => (n >= 1000 ? `${(n / 1000).toFixed(1)}k` : `${n}`);
	function stateLabel(r: LabResult) {
		if (!r.job) return '— job deleted';
		if (r.job.state === 'ready') return `✅ ${duration(r.seconds)}`;
		if (r.job.state === 'failed') return `❌ ${r.job.step}: ${r.job.error}`;
		if (r.job.state === 'cancelled') return `⏹ cancelled at ${r.job.step}`;
		return `◐ ${r.job.step}${r.job.step_total > 1 ? ` ${r.job.step_done}/${r.job.step_total}` : ''} · ${duration(r.seconds)}`;
	}
	const best = $derived.by(() => {
		const scored = data?.results.filter((r) => r.chrf >= 0) ?? [];
		return scored.length > 1 ? Math.max(...scored.map((r) => r.chrf)) : -1;
	});

	async function useInSettings(r: LabResult) {
		if (!r.job) return;
		const steps = r.job.steps;
		const lines = aiSteps.map((st) => `${st}: ${steps[st]?.model || 'off'}${steps[st]?.model ? ` · reasoning ${steps[st]?.reasoning || 'default'}` : ''}`);
		if (!confirm(`Use variant ${r.name} in Settings?\n\n${lines.join('\n')}\n\nThe subtitle translation steps' models and reasoning will change.`)) return;
		const body: Record<string, string> = {};
		for (const st of aiSteps) {
			body[`ai_model_subtitle_${st}`] = steps[st]?.model || 'off';
			body[`ai_reasoning_subtitle_${st}`] = steps[st]?.reasoning || 'default';
		}
		try {
			await api('PUT', '/api/settings', body);
			notice = `Variant ${r.name} is now in Settings.`;
			error = null;
		} catch (e) {
			error = (e as Error).message;
		}
	}

	const cues = $derived.by(() => {
		if (!data) return [];
		return data.source.map((src, i) => {
			const texts = data!.results.map((r) => r.texts[i] ?? '');
			const differ = texts.some((t) => t !== texts[0]) || (!!data!.human[i] && texts.some((t) => t !== data!.human[i]));
			return { n: data!.run.from + i, src, texts, human: data!.human[i] ?? '', differ };
		});
	});
</script>

<svelte:head><title>Lab run #{page.params.id} · Metadatarr</title></svelte:head>

<BackLink href="/settings/lab" label="Translation lab" />
<h1 class="mt-2 text-3xl font-bold">
	<a href="/settings" class="text-muted hover:underline">Settings</a> / <a href="/settings/lab" class="text-muted hover:underline">Translation lab</a> / #{page.params.id}
</h1>
{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}
{#if notice}<p class="mt-4 text-sm" role="status">✅ {notice}</p>{/if}

{#if !data}
	<p class="mt-6 text-muted">Loading…</p>
{:else}
	{@const run = data.run}
	<p class="mt-2 text-muted">
		<b class="text-ink">{run.title}</b> · reference #{run.reference_id} → {run.lang} · cues {run.from}–{run.to} of {run.total} ·
		{run.mode} · bible: {run.new_bible ? 'a new one' : 'reuse a stored one'} · {run.human_id ? `scored against track #${run.human_id}` : 'no human subtitle'} ·
		{new Date(run.created_at).toLocaleString()}
	</p>

	<div class="mt-4 overflow-x-auto card-sticker">
		<table class="w-full text-left text-sm [&_td]:px-2 [&_td]:py-1.5 [&_th]:px-2 [&_th]:py-1.5">
			<thead>
				<tr><th class="text-xs text-muted"></th>
					{#each data.results as r (r.name)}<th class="min-w-[14rem] text-lg">{r.name}</th>{/each}
				</tr>
			</thead>
			<tbody>
				<tr class="border-t border-line/20"><th class="text-xs text-muted">models</th>
					{#each data.results as r (r.name)}
						<td class="text-xs">{#each r.steps as s (s.step)}<span class="block"><b>{s.step}</b> <span class="font-mono">{s.model}</span>{s.reasoning ? ` · ${s.reasoning}` : ''}</span>{/each}</td>
					{/each}
				</tr>
				<tr class="border-t border-line/20"><th class="text-xs text-muted">state</th>
					{#each data.results as r (r.name)}
						<td>{stateLabel(r)}{#if r.job}<a href="/jobs/{r.job.id}" class="ml-2 text-xs underline">job #{r.job.id}</a>{/if}</td>
					{/each}
				</tr>
				<tr class="border-t border-line/20"><th class="text-xs text-muted">cost: estimate / real</th>
					{#each data.results as r (r.name)}
						<td><span class="font-mono">{usd(r.estimate)} / <b>{usd(r.job?.cost ?? 0)}</b></span>
							<span class="block text-xs text-muted">{#each r.steps as s (s.step)}{s.step} {s.reused ? 'reused' : `${usd(s.estimate)} / ${usd(s.cost)}`} · {/each}</span>
						</td>
					{/each}
				</tr>
				<tr class="border-t border-line/20"><th class="text-xs text-muted">tokens in (cached) / out</th>
					{#each data.results as r (r.name)}
						<td class="font-mono">{k(sum(r, 'prompt_tokens'))} ({pct(sum(r, 'cached_tokens'), sum(r, 'prompt_tokens'))}) / {k(sum(r, 'output_tokens'))}</td>
					{/each}
				</tr>
				<tr class="border-t border-line/20"><th class="text-xs text-muted">reasoning tokens</th>
					{#each data.results as r (r.name)}<td class="font-mono">{k(sum(r, 'reasoning_tokens'))}</td>{/each}
				</tr>
				<tr class="border-t border-line/20"><th class="text-xs text-muted">retries / shifted chunks</th>
					{#each data.results as r (r.name)}<td class="font-mono">{r.retries} / {r.shifted}</td>{/each}
				</tr>
				<tr class="border-t border-line/20"><th class="text-xs text-muted">flags after translate → end</th>
					{#each data.results as r (r.name)}
						<td class="font-mono">{r.flags_translate < 0 ? '—' : r.flags_translate} → {r.flags_end < 0 || r.job?.state !== 'ready' ? '—' : r.flags_end}</td>
					{/each}
				</tr>
				<tr class="border-t border-line/20"><th class="text-xs text-muted">corrections</th>
					{#each data.results as r (r.name)}
						<td><b>{r.corrections}</b>
							{#if r.reasons.length}<span class="block text-xs text-muted">{r.reasons.slice(0, 6).map((x) => `${x.reason} ${x.count}`).join(' · ')}</span>{/if}
						</td>
					{/each}
				</tr>
				<tr class="border-t border-line/20"><th class="text-xs text-muted" title="Character n-gram F-score against the human subtitle, 0–100: a guide, several good translations exist">score vs human (chrF)</th>
					{#each data.results as r (r.name)}
						<td class="font-mono {r.chrf >= 0 && r.chrf === best ? 'font-bold' : ''}">{r.chrf < 0 ? '—' : r.chrf.toFixed(1)}{r.chrf >= 0 && r.chrf === best ? ' ★' : ''}</td>
					{/each}
				</tr>
				<tr class="border-t border-line/20"><th></th>
					{#each data.results as r (r.name)}
						<td>{#if r.job}<button class="btn-sticker bg-card px-2 py-1 text-xs text-ink" onclick={() => useInSettings(r)}>Use {r.name} in Settings</button>{/if}</td>
					{/each}
				</tr>
			</tbody>
		</table>
	</div>

	<div class="mt-6 flex flex-wrap items-center gap-3">
		<h2 class="text-lg font-semibold">Cue by cue</h2>
		<label class="text-sm"><input type="checkbox" bind:checked={onlyDiff} /> only cues where the variants (or the human subtitle) differ</label>
	</div>
	<div class="mt-2 overflow-x-auto card-sticker">
		<table class="w-full text-left text-sm [&_td]:px-2 [&_td]:py-1 [&_td]:align-top [&_th]:px-2 [&_th]:py-1">
			<thead class="text-xs text-muted">
				<tr><th>#</th><th>Source</th>{#each data.results as r (r.name)}<th>{r.name}</th>{/each}{#if run.human_id}<th>Human</th>{/if}</tr>
			</thead>
			<tbody>
				{#each cues.filter((c) => !onlyDiff || c.differ) as c (c.n)}
					<tr class="border-t border-line/20">
						<td class="font-mono text-xs text-muted">{c.n}</td>
						<td class="whitespace-pre-line text-muted">{c.src}</td>
						{#each c.texts as t, i (i)}<td class="whitespace-pre-line {c.differ && t !== c.texts[0] ? 'bg-sun/20' : ''}">{t}</td>{/each}
						{#if run.human_id}<td class="whitespace-pre-line italic">{c.human || '—'}</td>{/if}
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{/if}
