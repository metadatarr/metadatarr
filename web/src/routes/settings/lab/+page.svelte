<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, aiSteps, shortDate, usd, type AIModel, type AIPreset, type AIStep, type LabEstimate, type LabRun, type LabVariant, type SubtitleInfo, type SubtitleOverviewRow } from '#lib/api.ts';
	import { stepNames } from '#lib/calls.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import ModelPicker from '#lib/components/ModelPicker.svelte';
	import SettingsScreen from '#lib/components/SettingsScreen.svelte';
	import { langName } from '#lib/flags.ts';
	import { trackKind } from '#lib/subtitles.ts';

	// Translation lab (#42): 1 to 4 mixes of models tried on the same lines, then
	// compared on the run's own page. Nothing is written to Plex.
	let rows = $state.raw<SubtitleOverviewRow[] | null>(null);
	let query = $state('');
	let item = $state.raw<SubtitleOverviewRow | null>(null);
	let info = $state.raw<SubtitleInfo | null>(null);
	let lang = $state('');
	let reference = $state(0);
	let human = $state(0);
	let sample = $state<'middle' | 'range' | 'whole'>('middle');
	let from = $state(1);
	let to = $state(100);
	let fresh = $state(false);
	let mode = $state<'batch' | 'now'>('batch');
	let mixes = $state<LabVariant[]>([]);
	let models = $state.raw<AIModel[] | null | undefined>(undefined);
	let presets = $state.raw<AIPreset[]>([]);
	let runs = $state.raw<LabRun[]>([]);
	let est = $state.raw<LabEstimate | null>(null);
	let busy = $state<'' | 'price' | 'run'>('');
	let asking = $state(false);
	let error = $state('');

	const names = ['A', 'B', 'C', 'D'];
	const thinking = [['', 'Usual thinking'], ['none', 'No thinking'], ['low', 'Thinks a little'], ['medium', 'Thinks more'], ['high', 'Thinks the most']];
	const stepsOf = (p?: AIPreset) => Object.fromEntries(aiSteps.map((s) => [s, { ...(p?.steps[s] ?? { model: '', reasoning: '' }) }])) as LabVariant['steps'];

	$effect(() => {
		api<{ models: AIModel[] | null }>('GET', '/api/ai/models?case=subtitle_translate').then((r) => (models = r.models)).catch(() => (models = null));
		Promise.all([api<{ items: SubtitleOverviewRow[] }>('GET', '/api/subtitles'), api<{ presets: AIPreset[] }>('GET', '/api/ai/presets'), api<{ runs: LabRun[] }>('GET', '/api/lab/runs')])
			.then(([o, p, r]) => {
				rows = o.items;
				presets = p.presets;
				runs = r.runs;
				mixes = [{ name: 'A', steps: stepsOf(presets.find((x) => x.is_default)) }];
			})
			.catch((e) => (error = e.message));
	});

	const q = $derived(query.trim().toLowerCase());
	const matches = $derived(!rows || q.length < 2 ? [] : rows.filter((r) => `${r.show_title ?? ''} ${r.title}`.toLowerCase().includes(q)).slice(0, 12));
	const nameOf = (r: SubtitleOverviewRow) => (r.show_title ? `${r.show_title}, season ${r.season_index} episode ${r.episode_index}, ${r.title}` : `${r.title}${r.year ? ` (${r.year})` : ''}`);
	const stale = () => (est = null); // a change needs a new price

	async function pick(r: SubtitleOverviewRow, target = r.lang) {
		item = r;
		query = '';
		lang = target;
		info = null;
		stale();
		error = '';
		try {
			info = await api<SubtitleInfo>('GET', `/api/items/${r.rating_key}/subtitles?lang=${target}`);
			reference = info.reference_id;
			human = info.streams.find((s) => s.readable && s.language === target)?.id ?? 0;
		} catch (e) {
			error = (e as Error).message;
		}
	}
	const sources = $derived(info?.streams.filter((s) => s.readable && s.language !== lang) ?? []);
	const humans = $derived(info?.streams.filter((s) => s.readable && s.language === lang) ?? []);
	const body = () => ({ lang, reference, human, new_bible: fresh, mode, whole: sample === 'whole', from: sample === 'range' ? from : 0, to: sample === 'range' ? to : 0, variants: mixes.map((v) => ({ name: v.name, steps: v.steps })) });

	async function price() {
		if (!item) return;
		busy = 'price';
		error = '';
		try {
			est = await api<LabEstimate>('POST', `/api/items/${item.rating_key}/lab/estimate`, body());
			if (sample !== 'range') [from, to] = [est.from, est.to];
		} catch (e) {
			stale();
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	const costOf = (i: number) => (est?.estimates[i] ? (mode === 'batch' ? est.estimates[i].batch_cost : est.estimates[i].cost) : 0);
	const total = $derived(mixes.reduce((n, _, i) => n + costOf(i), 0));
	const count = $derived(`${mixes.length} mix${mixes.length > 1 ? 'es' : ''}`);

	async function run() {
		if (!item || !est) return;
		asking = false;
		busy = 'run';
		error = '';
		try {
			const r = await api<{ run: LabRun }>('POST', `/api/items/${item.rating_key}/lab/runs`, body());
			await goto(`/settings/lab/${r.run.id}`);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	function add() {
		const name = names.find((n) => !mixes.some((v) => v.name === n));
		if (name) mixes.push({ name, steps: $state.snapshot(mixes[mixes.length - 1].steps) });
		stale();
	}
	function set(v: LabVariant, s: AIStep, patch: { model?: string; reasoning?: string }) {
		v.steps[s] = { ...(v.steps[s] ?? { model: '', reasoning: '' }), ...patch };
		stale();
	}
	function stateOf(r: LabRun): string {
		const n = (s: string) => r.states?.filter((x) => x === s).length ?? 0;
		return n('running') ? `${n('running')} still running` : n('failed') ? `${n('failed')} failed` : '';
	}
</script>

<SettingsScreen title="Translation lab" parent={{ href: '/settings/ai', label: 'AI' }}>
	<p class="mb-4 max-w-3xl text-muted">Try up to 4 mixes of models on the same lines of one film or episode, then compare their price and their text. Nothing goes to Plex, and your presets stay as they are.</p>
	{#if error}<p class="mb-3 text-danger" role="alert">{error}</p>{/if}

	<section class="panel" aria-labelledby="what-title">
		<h2 id="what-title" class="border-b border-line px-4 py-2.5 text-base">1. What to translate</h2>
		<div class="px-4 py-3">
			{#if item}<p><b class="font-semibold">{nameOf(item)}</b> <button type="button" class="ml-2 text-link underline underline-offset-2" onclick={() => ((item = null), (info = null), stale())}>Change</button></p>
			{:else}
				<input type="search" class="field w-full" aria-label="Film or episode" placeholder={rows ? 'Name of a film or a show…' : 'Reading your libraries…'} disabled={!rows} bind:value={query} />
				{#if matches.length}<ul class="mt-2 max-h-72 overflow-y-auto">{#each matches as r (r.rating_key)}<li><button type="button" class="min-h-9 w-full rounded-lg px-3 py-1.5 text-left hover:bg-subtle max-md:min-h-11" onclick={() => pick(r)}>{nameOf(r)}</button></li>{/each}</ul>
				{:else if rows && q.length > 1}<p class="mt-2 text-sm text-muted">Nothing by that name.</p>{/if}
			{/if}
			{#if item && !info && !error}<p class="mt-3 text-muted">Reading its subtitles…</p>{/if}
			{#if item && info}
				<div class="mt-4 grid gap-x-6 gap-y-4 md:grid-cols-2">
					<label class="block text-sm text-muted">Translate from<select class="field mt-1 block w-full text-ink" bind:value={reference} onchange={stale}>{#each sources as s (s.id)}<option value={s.id}>{langName(s.language) || s.language}, {trackKind(s)}</option>{/each}</select></label>
					<label class="block text-sm text-muted">Into (language code)<input class="field mt-1 block w-24 text-ink" maxlength="2" value={lang} onchange={(e) => item && pick(item, e.currentTarget.value.trim().toLowerCase())} /></label>
					<fieldset><legend class="text-sm text-muted">How much</legend>
						{#each [['middle', '100 lines from the middle'], ['range', 'Some lines'], ['whole', 'The whole subtitle']] as [v, l] (v)}<label class="flex min-h-9 items-center gap-2.5 max-md:min-h-11"><input type="radio" name="sample" value={v} bind:group={sample} onchange={stale} />{l}</label>{/each}
						{#if sample === 'range'}<p class="flex items-center gap-2 pl-7">From <input type="number" min="1" class="field w-20" aria-label="First line" bind:value={from} onchange={stale} /> to <input type="number" min="1" class="field w-20" aria-label="Last line" bind:value={to} onchange={stale} /></p>{/if}
					</fieldset>
					<fieldset><legend class="text-sm text-muted">When</legend>
						<label class="flex min-h-9 items-center gap-2.5 max-md:min-h-11"><input type="radio" name="mode" value="batch" bind:group={mode} />At the batch price: half, usually minutes</label>
						<label class="flex min-h-9 items-center gap-2.5 max-md:min-h-11"><input type="radio" name="mode" value="now" bind:group={mode} />Now, at the full price</label>
						<label class="flex min-h-9 items-center gap-2.5 max-md:min-h-11"><input type="checkbox" bind:checked={fresh} onchange={stale} />Learn the names and tone again, from these lines</label>
					</fieldset>
					<label class="block text-sm text-muted md:col-span-2">Compare with a subtitle you trust<select class="field mt-1 block w-full max-w-md text-ink" bind:value={human} onchange={stale}><option value={0}>None</option>{#each humans as s (s.id)}<option value={s.id}>{langName(s.language) || s.language}, {trackKind(s)}</option>{/each}</select>
						<span class="mt-1 block {est && est.human_lines >= 0 && est.human_lines < (est.to - est.from + 1) / 2 ? 'text-warn' : ''}">{#if !humans.length}Plex has no {langName(lang) || lang} subtitle for it, so the mixes are not scored.{:else if est && est.human_lines >= 0}It has a line for {est.human_lines} of the {est.to - est.from + 1} lines.{:else}Each mix is scored on how close it comes.{/if}</span></label>
				</div>
			{/if}
		</div>
	</section>

	<h2 class="mt-6 text-lg">2. The mixes</h2>
	<div class="mt-2 grid gap-4 md:grid-cols-2">
		{#each mixes as v, i (v.name)}
			<section class="panel min-w-0" aria-label="Mix {v.name}">
				<div class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-2"><h3 class="text-lg">{v.name}</h3>
					{#if est}<span class="font-mono text-sm">{usd(costOf(i))}</span>{/if}
					<select class="field ml-auto" aria-label="Fill {v.name} from a preset" value="" onchange={(e) => { v.steps = stepsOf(presets.find((p) => p.id === +e.currentTarget.value)); e.currentTarget.value = ''; stale(); }}><option value="">Fill from…</option>{#each presets as p (p.id)}<option value={p.id}>{p.name}</option>{/each}</select>
					{#if mixes.length > 1}<button type="button" class="btn" aria-label="Remove {v.name}" onclick={() => (mixes.splice(i, 1), stale())}>Remove</button>{/if}</div>
				<div class="space-y-3 px-4 py-3">
					{#each aiSteps as s (s)}
						<div><p class="text-sm text-muted">{stepNames[s]}</p>
							<div class="mt-1 flex flex-wrap gap-2"><ModelPicker class="min-w-0 flex-1 basis-40" value={v.steps[s]?.model ?? ''} {models} label="{v.name}, {stepNames[s].toLowerCase()}" none={s === 'translate' ? undefined : { value: '', label: 'Off' }} onpick={(m) => set(v, s, { model: m })} />
								<select class="field" aria-label="{v.name}, {stepNames[s].toLowerCase()}, thinking" value={v.steps[s]?.reasoning ?? ''} disabled={!v.steps[s]?.model} onchange={(e) => set(v, s, { reasoning: e.currentTarget.value })}>{#each thinking as [k, l] (k)}<option value={k}>{l}</option>{/each}</select></div></div>
					{/each}
				</div>
			</section>
		{/each}
	</div>
	<div class="mt-4 flex flex-wrap items-center gap-2">
		{#if est}<button type="button" class="btn btn-main" disabled={!!busy} onclick={() => (asking = true)}>{busy === 'run' ? 'Starting…' : `Run ${count}, about ${usd(total)}`}</button>
		{:else}<button type="button" class="btn btn-main" disabled={!info || !!busy} onclick={price}>{busy === 'price' ? 'Counting…' : 'See the price'}</button>{/if}
		{#if mixes.length && mixes.length < 4}<button type="button" class="btn" onclick={add}>Add a mix</button>{/if}
		<span class="text-sm text-muted">{item ? (est ? `Lines ${est.from} to ${est.to} of ${est.total}.` : 'Seeing the price is free.') : 'Choose a film or an episode first.'}</span>
	</div>

	<section class="panel mt-6 divide-y divide-line" aria-labelledby="past-title">
		<h2 id="past-title" class="px-4 py-2.5 text-base">Past runs</h2>
		{#each runs as r (r.id)}
			<a href="/settings/lab/{r.id}" class="flex flex-wrap items-center gap-x-4 gap-y-0.5 px-4 py-2.5 hover:bg-subtle"><span class="min-w-0 flex-1 basis-60"><b class="font-semibold">{r.title}</b><span class="block text-sm text-muted">{r.variants.length} mix{r.variants.length > 1 ? 'es' : ''}, lines {r.from} to {r.to}, {langName(r.lang) || r.lang}</span></span>
				<span class="text-sm text-warn">{stateOf(r)}</span><span class="font-mono text-sm">{usd((r.costs ?? []).reduce((a, c) => a + c, 0))}</span><span class="text-sm text-muted">{shortDate(r.created_at)}</span></a>
		{:else}<p class="px-4 py-3 text-sm text-muted">None yet.</p>{/each}
	</section>
</SettingsScreen>

{#if asking && est}
	<Dialog title="Run {count}?" width="md:w-[28rem]" onclose={() => (asking = false)}>
		<p>Lines {est.from} to {est.to} are translated {mixes.length > 1 ? `${mixes.length} times` : 'once'}, for about <b class="font-semibold">{usd(total)}</b> on OpenRouter. Thinking can add to it.</p>
		{#snippet foot()}
			<button type="button" class="btn" onclick={() => (asking = false)}>Cancel</button>
			<button type="button" class="btn btn-main" onclick={run}>Run, about {usd(total)}</button>
		{/snippet}
	</Dialog>
{/if}
