<script lang="ts">
	import {
		api,
		aiSteps,
		usd,
		type AIModel,
		type AIStep,
		type AIStepConfig,
		type LabEstimate,
		type LabRun,
		type LabVariant,
		type Setting,
		type SubtitleInfo,
		type SubtitleOverviewRow
	} from '#lib/api.ts';
	import { langName } from '#lib/flags.ts';
	import { goto } from '$app/navigation';

	// Translation lab (#42): 1 to 4 configurations of the AI subtitle translation
	// tried on the same sample, then compared (on its own page). Settings stay as
	// they are; nothing is written to Plex.
	let rows = $state<SubtitleOverviewRow[] | null>(null);
	let query = $state('');
	let item = $state<SubtitleOverviewRow | null>(null);
	let info = $state<SubtitleInfo | null>(null);
	let lang = $state('');
	let reference = $state(0);
	let human = $state(0);
	let sample = $state<'middle' | 'range' | 'whole'>('middle');
	let from = $state(1);
	let to = $state(100);
	let newBible = $state(false);
	let mode = $state<'batch' | 'now'>('batch');
	let variants = $state<LabVariant[]>([]);
	let models = $state<AIModel[]>([]);
	let est = $state<LabEstimate | null>(null);
	let estimating = $state(false);
	let running = $state(false);
	let error = $state<string | null>(null);
	let runs = $state<LabRun[]>([]);
	let balance = $state<number | null>(null);

	const names = ['A', 'B', 'C', 'D'];
	const reasoningLevels = ['', 'none', 'low', 'medium', 'high'];

	// Variant A starts from Settings, as the job would resolve them: a step's
	// model, else the subtitle model, else the translation model; off = no model.
	function fromSettings(list: Setting[]): LabVariant {
		const v = (k: string) => list.find((s) => s.key === k)?.value ?? '';
		const steps: Partial<Record<AIStep, AIStepConfig>> = {};
		for (const st of aiSteps) {
			const m = v(`ai_model_subtitle_${st}`);
			const model = m === 'off' ? '' : m || v('ai_model_subtitle') || v('ai_model_translate');
			const r = v(`ai_reasoning_subtitle_${st}`);
			steps[st] = { model, reasoning: r === 'default' ? '' : r };
		}
		return { name: 'A', steps };
	}

	$effect(() => {
		(async () => {
			try {
				const [ov, set, ms, list, jobs] = await Promise.all([
					api<{ items: SubtitleOverviewRow[] }>('GET', '/api/subtitles'),
					api<{ settings: Setting[] }>('GET', '/api/settings'),
					api<{ models: AIModel[] | null }>('GET', '/api/ai/models?case=subtitle_translate').catch(() => ({ models: [] })),
					api<{ runs: LabRun[] }>('GET', '/api/lab/runs'),
					api<{ balance: number | null }>('GET', '/api/jobs?state=running').catch(() => ({ balance: null }))
				]);
				rows = ov.items;
				variants = [fromSettings(set.settings)];
				models = ms.models ?? [];
				runs = list.runs;
				balance = jobs.balance;
			} catch (e) {
				error = (e as Error).message;
			}
		})();
	});

	const matches = $derived.by(() => {
		const q = query.trim().toLowerCase();
		if (!rows || q.length < 2) return [];
		return rows.filter((r) => `${r.show_title ?? ''} ${r.title}`.toLowerCase().includes(q)).slice(0, 12);
	});
	const label = (r: SubtitleOverviewRow) =>
		r.show_title ? `${r.show_title} — S${String(r.season_index).padStart(2, '0')}E${String(r.episode_index).padStart(2, '0')} ${r.title}` : `${r.title}${r.year ? ` (${r.year})` : ''}`;

	async function pick(r: SubtitleOverviewRow) {
		item = r;
		query = '';
		lang = r.lang;
		info = null;
		est = null;
		error = null;
		try {
			info = await api<SubtitleInfo>('GET', `/api/items/${r.rating_key}/subtitles?lang=${r.lang}`);
			reference = info.reference_id;
			human = 0;
		} catch (e) {
			error = (e as Error).message;
		}
	}
	const refs = $derived(info?.streams.filter((s) => s.readable && s.language !== lang) ?? []);
	const humans = $derived(info?.streams.filter((s) => s.readable && s.language === lang) ?? []);
	const streamLabel = (s: SubtitleInfo['streams'][number]) =>
		`#${s.id} ${langName(s.language) || s.language}${s.title ? ` · ${s.title}` : ''} (${s.kind})${s.forced ? ' forced' : ''}`;

	function body() {
		return {
			lang,
			reference,
			human,
			new_bible: newBible,
			mode,
			whole: sample === 'whole',
			from: sample === 'range' ? from : 0,
			to: sample === 'range' ? to : 0,
			variants: variants.map((v) => ({ name: v.name, steps: v.steps }))
		};
	}
	async function estimate() {
		if (!item) return;
		estimating = true;
		error = null;
		try {
			est = await api<LabEstimate>('POST', `/api/items/${item.rating_key}/lab/estimate`, body());
			if (sample !== 'range') [from, to] = [est.from, est.to];
		} catch (e) {
			est = null;
			error = (e as Error).message;
		} finally {
			estimating = false;
		}
	}
	const total = $derived(est ? est.estimates.reduce((a, e) => a + (mode === 'batch' ? e.batch_cost : e.cost), 0) : 0);

	async function run() {
		if (!item || !est) return;
		if (!confirm(`Run ${variants.length} variant${variants.length > 1 ? 's' : ''} on cues ${est.from}–${est.to}? Estimated ${usd(total)} on OpenRouter (reasoning tokens not always counted).`)) return;
		running = true;
		error = null;
		try {
			const r = await api<{ run: LabRun }>('POST', `/api/items/${item.rating_key}/lab/runs`, body());
			await goto(`/settings/lab/${r.run.id}`);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			running = false;
		}
	}

	function addVariant() {
		const last = variants[variants.length - 1];
		const name = names.find((n) => !variants.some((v) => v.name === n)) ?? 'E';
		variants.push({ name, steps: JSON.parse(JSON.stringify(last.steps)) });
		est = null;
	}
	function setStep(v: LabVariant, st: AIStep, patch: Partial<AIStepConfig>) {
		v.steps[st] = { model: v.steps[st]?.model ?? '', reasoning: v.steps[st]?.reasoning ?? '', ...patch };
		est = null;
	}
	// Model suggestions under the focused model input (a <datalist> doesn't show in every browser).
	let batchOnly = $state(false);
	let open = $state(''); // "<variant>/<step>" of the focused model input
	let typed = $state('');
	const suggestions = $derived.by(() => {
		const q = typed.trim().toLowerCase();
		return models
			.filter((m) => (!batchOnly || m.batch) && (!q || m.id.toLowerCase().includes(q) || m.name.toLowerCase().includes(q)))
			.slice(0, 50);
	});
	const stateIcon: Record<string, string> = { running: '◐', ready: '✅', failed: '❌', cancelled: '⏹', gone: '—' };
</script>

<svelte:head><title>Translation lab · Metadatarr</title></svelte:head>

<div class="flex flex-wrap items-end gap-3">
	<h1 class="text-3xl font-bold"><a href="/settings" class="text-muted hover:underline">Settings</a> / Translation lab</h1>
	{#if balance !== null}<p class="ml-auto text-sm text-muted">OpenRouter balance <b class="text-ink">{usd(balance)}</b></p>{/if}
</div>
<p class="mt-2 max-w-3xl text-muted">
	Try up to 4 configurations of the AI subtitle translation (a model and reasoning per step) on the same sample of a
	subtitle, then compare their cost, tokens, retries, flags, corrections and, when the item already has a subtitle in the
	target language, how close each one is to it (chrF). Settings don't change until you pick a variant; nothing is written
	to Plex. Each variant runs as a job, listed on the Jobs page.
</p>

{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}

<section class="mt-6 max-w-4xl card-sticker p-5">
	<h2 class="text-lg font-semibold">1. What to test</h2>
	<label class="mt-3 block text-sm font-medium" for="lab-item">Item</label>
	{#if item}
		<p class="mt-1 text-sm"><b>{label(item)}</b> <button class="ml-2 text-xs underline" onclick={() => ((item = null), (info = null), (est = null))}>change</button></p>
	{:else}
		<input id="lab-item" type="search" class="mt-1 w-full input-sticker px-3 py-1.5 text-sm" bind:value={query}
			placeholder={rows ? 'Search a movie or an episode…' : 'Loading…'} disabled={!rows} autocomplete="off" />
		{#if matches.length}
			<ul class="mt-1 max-h-64 overflow-y-auto rounded-xl border-2 border-line/30 text-sm">
				{#each matches as r (r.rating_key)}
					<li><button class="w-full px-3 py-1.5 text-left hover:bg-paper" onclick={() => pick(r)}>{label(r)}
						<span class="text-xs text-muted">· subtitles {[...r.embedded, ...r.external].join(', ') || 'none'}</span></button></li>
				{/each}
			</ul>
		{/if}
	{/if}

	{#if item && info}
		<div class="mt-4 grid gap-3 text-sm sm:grid-cols-2">
			<label class="block">Reference (translated from)
				<select class="mt-1 w-full input-sticker px-2 py-1.5" bind:value={reference} onchange={() => (est = null)}>
					{#each refs as s (s.id)}<option value={s.id}>{streamLabel(s)}</option>{/each}
				</select>
			</label>
			<label class="block">Target language
				<input class="mt-1 w-full input-sticker px-2 py-1.5 font-mono" bind:value={lang} maxlength="2" onchange={() => pick({ ...item!, lang })} />
			</label>
			<label class="block">Human subtitle to score against (chrF)
				<select class="mt-1 w-full input-sticker px-2 py-1.5" bind:value={human} onchange={() => (est = null)}>
					<option value={0}>none</option>
					{#each humans as s (s.id)}<option value={s.id}>{streamLabel(s)}</option>{/each}
				</select>
				{#if !humans.length}<span class="text-xs text-muted">No readable {langName(lang) || lang} track in Plex: no score, only flags and corrections.</span>{/if}
				{#if est && est.human_lines >= 0}
					<span class="text-xs {est.human_lines < (est.to - est.from + 1) / 2 ? 'text-danger' : 'text-muted'}">
						Aligned with the reference: a human line for {est.human_lines} of the {est.to - est.from + 1} sample cues.</span>
				{/if}
			</label>
			<fieldset class="block">
				<legend>Sample</legend>
				<label class="mr-3"><input type="radio" bind:group={sample} value="middle" onchange={() => (est = null)} /> 100 cues from the middle</label>
				<label class="mr-3"><input type="radio" bind:group={sample} value="range" onchange={() => (est = null)} /> cues</label>
				{#if sample === 'range'}
					<input type="number" min="1" class="w-20 input-sticker px-2 py-0.5" bind:value={from} onchange={() => (est = null)} aria-label="First cue" />
					to <input type="number" min="1" class="w-20 input-sticker px-2 py-0.5" bind:value={to} onchange={() => (est = null)} aria-label="Last cue" />
				{/if}
				<label class="block"><input type="radio" bind:group={sample} value="whole" onchange={() => (est = null)} /> the whole subtitle</label>
				{#if est}<span class="text-xs text-muted">cues {est.from}–{est.to} of {est.total}</span>{/if}
			</fieldset>
			<fieldset>
				<legend>Bible</legend>
				<label class="mr-3"><input type="radio" bind:group={newBible} value={false} onchange={() => (est = null)} /> reuse the stored one</label>
				<label><input type="radio" bind:group={newBible} value={true} onchange={() => (est = null)} /> make a new one (of the sample)</label>
			</fieldset>
			<fieldset>
				<legend>Mode</legend>
				<label class="mr-3"><input type="radio" bind:group={mode} value="batch" /> batch (about −50 %, usually minutes)</label>
				<label><input type="radio" bind:group={mode} value="now" /> now</label>
			</fieldset>
		</div>
	{/if}
</section>

<section class="mt-6 card-sticker p-5">
	<div class="flex flex-wrap items-center gap-2">
		<h2 class="text-lg font-semibold">2. Variants</h2>
		<span class="text-xs text-muted">A starts from Settings. An empty model turns the step off (translate can't be).</span>
		{#if models.some((m) => m.batch)}
			<label class="ml-auto flex items-center gap-1 text-xs text-muted" title="Suggest only models that can run through OpenRouter's Batch API">
				<input type="checkbox" bind:checked={batchOnly} /> Batch only
			</label>
		{/if}
	</div>
	<div class="mt-3 overflow-x-auto">
		<table class="w-full text-left text-sm [&_td]:p-1.5 [&_th]:p-1.5">
			<thead class="text-xs text-muted">
				<tr>
					<th>Step</th>
					{#each variants as v, i (v.name)}
						<th class="min-w-[15rem]">
							<span class="text-base font-semibold text-ink">{v.name}{i === 0 ? ' (Settings)' : ''}</span>
							{#if variants.length > 1}<button class="ml-2 text-xs underline" onclick={() => (variants.splice(i, 1), (est = null))}>remove</button>{/if}
						</th>
					{/each}
				</tr>
			</thead>
			<tbody>
				{#each aiSteps as st (st)}
					<tr class="border-t border-line/20 align-top">
						<td class="font-semibold">{st}</td>
						{#each variants as v (v.name)}
							<td>
								<input class="w-full input-sticker px-2 py-1 font-mono text-xs" aria-label="{v.name} {st} model" autocomplete="off"
									value={v.steps[st]?.model ?? ''} placeholder={st === 'translate' ? 'required' : 'off'}
									onfocus={() => ((open = `${v.name}/${st}`), (typed = ''))} onblur={() => (open = '')}
									oninput={(e) => (typed = e.currentTarget.value)} onkeydown={(e) => e.key === 'Escape' && (open = '')}
									onchange={(e) => setStep(v, st, { model: e.currentTarget.value.trim() })} />
								{#if open === `${v.name}/${st}` && suggestions.length}
									<!-- mousedown would blur the input before the click lands -->
									<ul class="mt-1 max-h-48 overflow-y-auto rounded-xl border-2 border-line/30 bg-card text-xs" role="listbox"
										onmousedown={(e) => e.preventDefault()}>
										{#each suggestions as m (m.id)}
											<li><button class="w-full px-2 py-1 text-left hover:bg-paper" onclick={() => (setStep(v, st, { model: m.id }), (open = ''))}>
												{m.name}<span class="block font-mono text-muted">{m.id}{m.batch ? ' · batch' : ''}</span></button></li>
										{/each}
									</ul>
								{/if}
								<select class="mt-1 input-sticker px-2 py-0.5 text-xs" aria-label="{v.name} {st} reasoning"
									value={v.steps[st]?.reasoning ?? ''} onchange={(e) => setStep(v, st, { reasoning: e.currentTarget.value })}>
									{#each reasoningLevels as l (l)}<option value={l}>reasoning {l || 'default'}</option>{/each}
								</select>
							</td>
						{/each}
					</tr>
				{/each}
				{#if est}
					<tr class="border-t-2 border-line font-semibold">
						<td>estimate</td>
						{#each est.estimates as e, i (i)}
							<td>
								{usd(mode === 'batch' ? e.batch_cost : e.cost)}
								<span class="block text-xs font-normal text-muted">
									{#each e.steps as s (s.step)}{s.step} {s.reused ? 'reused' : usd(mode === 'batch' ? s.batch_cost : s.cost)}{s.calibrated ? ' ✓' : ''} · {/each}
								</span>
							</td>
						{/each}
					</tr>
				{/if}
			</tbody>
		</table>
	</div>
	<div class="mt-3 flex flex-wrap items-center gap-2">
		{#if variants.length < 4}<button class="btn-sticker bg-card px-3 py-1.5 text-sm text-ink" onclick={addVariant}>+ variant</button>{/if}
		<button class="btn-sticker bg-card px-3 py-1.5 text-sm text-ink" disabled={!item || !info || estimating} onclick={estimate}>
			{estimating ? 'Estimating…' : 'Estimate (free)'}</button>
		<button class="btn-sticker bg-sun px-3 py-1.5 text-sm font-semibold text-on-fill" disabled={!est || running} onclick={run}>
			{running ? 'Starting…' : `Run ${variants.length} variant${variants.length > 1 ? 's' : ''} ▶`}{est ? ` (${usd(total)})` : ''}</button>
		{#if est}<span class="text-xs text-muted">✓ = calibrated on past jobs; reasoning tokens are otherwise not counted.</span>{/if}
	</div>
</section>

<section class="mt-6 card-sticker p-5">
	<h2 class="text-lg font-semibold">Past runs</h2>
	{#if !runs.length}
		<p class="mt-2 text-sm text-muted">No lab run yet.</p>
	{:else}
		<div class="mt-2 overflow-x-auto">
		<table class="mt-2 w-full text-left text-sm [&_td]:px-2 [&_th]:px-2">
			<thead class="text-xs text-muted"><tr><th class="py-1">#</th><th>Item</th><th>Sample</th><th>Variants</th><th class="text-right">Cost</th><th>Date</th></tr></thead>
			<tbody>
				{#each runs as r (r.id)}
					<tr class="border-t border-line/20">
						<td class="py-1"><a class="font-mono underline" href="/settings/lab/{r.id}">{r.id}</a></td>
						<td class="max-w-[20rem] truncate"><a class="font-semibold hover:underline" href="/settings/lab/{r.id}" title={r.title}>{r.title}</a></td>
						<td class="whitespace-nowrap">{r.lang} · cues {r.from}–{r.to}{r.human_id ? ' · scored' : ''}</td>
						<td class="whitespace-nowrap">{#each r.variants as v, i (v.name)}<span title={r.states?.[i]}>{v.name} {stateIcon[r.states?.[i] ?? 'gone']} </span>{/each}</td>
						<td class="text-right font-mono">{usd((r.costs ?? []).reduce((a, c) => a + c, 0))}</td>
						<td class="whitespace-nowrap text-xs text-muted">{new Date(r.created_at).toLocaleString()}</td>
					</tr>
				{/each}
			</tbody>
		</table>
		</div>
	{/if}
</section>
