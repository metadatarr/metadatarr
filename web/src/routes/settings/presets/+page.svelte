<script lang="ts">
	import { api, aiSteps, usd, type AIModel, type AIPreset, type AIPresetUse, type AIStep, type ItemView } from '#lib/api.ts';
	import BackLink from '#lib/components/BackLink.svelte';
	import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';
	import { episodeCost, modelShort, modelsLine, presetLine, presetTint, reasoningLine } from '#lib/presets.ts';

	// AI translation presets (#180, storyboard 14a, 14b): named recipes for the
	// translation steps, one of them the default; a show or a film can be given
	// another on its page or here. Nothing here calls the AI or writes to Plex.
	loadChecksMin();

	let presets = $state<AIPreset[] | null>(null);
	let models = $state<AIModel[] | null>(null);
	let error = $state<string | null>(null);
	let notice = $state<string | null>(null);

	async function load() {
		try {
			presets = (await api<{ presets: AIPreset[] }>('GET', '/api/ai/presets')).presets;
			error = null;
		} catch (e) {
			error = (e as Error).message;
		}
	}
	load();
	api<{ models: AIModel[] | null }>('GET', '/api/ai/models?case=subtitle_translate')
		.then((m) => (models = m.models))
		.catch(() => (models = null));

	const defaultPreset = $derived(presets?.find((p) => p.is_default));
	const uses = $derived<AIPresetUse[]>((presets ?? []).flatMap((p) => p.used_by).toSorted((a, b) => a.title.localeCompare(b.title)));

	// The editor (14b): a copy of the preset, saved on "Save preset".
	type Draft = { id: number; name: string; is_default: boolean; batch: boolean; review: 'off' | 'doubtful' | 'flagged' | 'all'; escalate: boolean;
		steps: Record<AIStep, { model: string; reasoning: string }>;
		// From the audio (#239): the speech-to-text model and the ✦ Correct step.
		listen: string; correct: { model: string; reasoning: string; scope: 'doubtful' | 'all' } };
	let draft = $state<Draft | null>(null);
	let saving = $state(false);
	const stepInfo: Record<AIStep, string> = {
		prepare: 'The season bible, written once',
		translate: 'Most of the cost',
		review: 'Corrections only',
		escalate: 'Lines that still break a rule'
	};
	type ListenModel = { id: string; name: string; per_hour: number };
	let listenModels = $state<ListenModel[]>([]);
	api<{ models: ListenModel[] }>('GET', '/api/ai/listen-models').then((r) => (listenModels = r.models ?? [])).catch(() => {});
	const reasoningLevels = ['', 'none', 'low', 'medium', 'high'];
	function edit(p: AIPreset | null, copy = false) {
		const src = p ?? defaultPreset;
		const steps = Object.fromEntries(aiSteps.map((s) => [s, { model: src?.steps[s]?.model ?? '', reasoning: src?.steps[s]?.reasoning ?? '' }])) as Draft['steps'];
		// An off step keeps a model to come back to.
		for (const s of ['review', 'escalate'] as AIStep[]) if (!steps[s].model) steps[s].model = src?.steps.translate?.model ?? '';
		const c = (src?.steps as Record<string, { model: string; reasoning: string; scope?: string } | undefined> | undefined)?.correct;
		draft = {
			listen: (src?.steps as Record<string, { model: string } | undefined> | undefined)?.listen?.model ?? '',
			correct: { model: c?.model ?? '', reasoning: c?.reasoning ?? '', scope: c?.scope === 'all' ? 'all' : 'doubtful' },
			id: p && !copy ? p.id : 0,
			name: p ? (copy ? `${p.name} (copy)` : p.name) : 'New preset',
			is_default: !!(p && !copy && p.is_default),
			batch: src?.batch ?? true,
			review: !src?.steps.review?.model ? 'off' : (src.steps.review.scope ?? 'flagged'),
			escalate: !!src?.steps.escalate?.model,
			steps
		};
		error = null;
		scrollTo({ top: 0 });
	}
	function body(d: Draft) {
		const steps = Object.fromEntries(aiSteps.map((s) => [s, { ...d.steps[s] }]));
		if (d.review === 'off') steps.review.model = '';
		else Object.assign(steps.review, { scope: d.review });
		if (!d.escalate) steps.escalate.model = '';
		// listen and correct only when set: an empty model falls back to the defaults (#239).
		if (d.listen) (steps as Record<string, unknown>).listen = { model: d.listen };
		if (d.correct.model) (steps as Record<string, unknown>).correct = { ...d.correct };
		return { name: d.name, is_default: d.is_default, batch: d.batch, steps };
	}
	async function save() {
		if (!draft) return;
		saving = true;
		try {
			if (draft.id) await api('PUT', `/api/ai/presets/${draft.id}`, body(draft));
			else await api('POST', '/api/ai/presets', body(draft));
			notice = `${draft.name} saved`;
			draft = null;
			await load();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			saving = false;
		}
	}
	async function makeDefault(p: AIPreset) {
		try {
			await api('PUT', `/api/ai/presets/${p.id}`, { ...p, is_default: true });
			notice = `${p.name} is the default`;
			await load();
		} catch (e) {
			error = (e as Error).message;
		}
	}
	async function remove(p: AIPreset) {
		const n = p.used_by.length;
		if (!confirm(`Delete ${p.name}?${n ? ` Its ${n} show${n === 1 ? '' : 's'} go back to ${defaultPreset?.name ?? 'the default'}.` : ''}`)) return;
		try {
			await api('DELETE', `/api/ai/presets/${p.id}`);
			notice = `${p.name} deleted`;
			draft = null;
			await load();
		} catch (e) {
			error = (e as Error).message;
		}
	}
	async function assign(key: string, presetID: number) {
		try {
			await api('PUT', `/api/items/${key}/ai-preset`, { preset_id: presetID });
			await load();
		} catch (e) {
			error = (e as Error).message;
		}
	}

	// "Give a show a preset…": a search of the libraries' shows and films.
	let adding = $state(false);
	let query = $state('');
	let found = $state<ItemView[]>([]);
	let addPreset = $state(0);
	let searchTimer: ReturnType<typeof setTimeout> | undefined;
	function search() {
		clearTimeout(searchTimer);
		searchTimer = setTimeout(async () => {
			const q = query.trim();
			if (q.length < 2) {
				found = [];
				return;
			}
			const r = await api<{ items: ItemView[] }>('GET', `/api/items?q=${encodeURIComponent(q)}&limit=8`).catch(() => ({ items: [] }));
			found = r.items.filter((x) => x.type === 'show' || x.type === 'movie');
		}, 250);
	}

	const cost = (p: AIPreset) => episodeCost(p);
	const listed = (id: string) => models?.find((m) => m.id === id || m.id === `${id}:batch`);
	const modelOptions = $derived((models ?? []).filter((m) => !draft?.batch || m.batch));
	const saved = $derived(presets?.find((p) => p.id === draft?.id));
	const pct = (a: number, b: number) => (b > 0 ? Math.round(a / b) : 0);
</script>

<svelte:head><title>AI translation presets · Settings · Metadatarr</title></svelte:head>

<BackLink href="/settings" label="Settings" />
{#if !draft}
	<div class="mt-2 flex flex-wrap items-end gap-4">
		<div class="min-w-0 flex-1">
			<h1 class="text-3xl font-bold">AI translation presets</h1>
			<p class="mt-1 max-w-3xl text-sm text-muted">A preset is a whole recipe: the model and reasoning of each step, how much the review reads, and escalation.
				Give a show a preset to spend less or more on it; every other show uses the default.</p>
		</div>
		<button type="button" class="btn-sticker px-4 py-1.5 font-semibold" disabled={!presets} onclick={() => edit(null)}>+ New preset</button>
	</div>
	{#if notice}<p class="mt-3 text-sm text-ok" role="status">{notice}</p>{/if}
	{#if error}<p class="mt-3 text-sm text-danger" role="alert">{error}</p>{/if}
	{#if !presets}
		{#if !error}<p class="mt-6 text-muted">Loading…</p>{/if}
	{:else}
		<div class="mt-4 grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
			{#each presets as p (p.id)}
				{@const c = cost(p)}
				<article class="flex flex-col overflow-hidden card-sticker {p.is_default ? 'shadow-sticker' : ''}">
					<div class="flex items-center gap-2 border-b-[3px] border-line px-4 py-2.5 {presetTint(presets, p.id)}">
						<h2 class="text-xl font-semibold">{p.name}</h2>
						<span class="flex-1"></span>
						{#if p.is_default}<span class="badge-sticker rounded-full bg-sun px-2 py-0.5 text-xs font-semibold">★ Default</span>{/if}
					</div>
					<div class="flex flex-1 flex-col gap-1.5 px-4 py-3 text-sm">
						<p><b class="text-2xl">{c === undefined ? '…' : `~${usd(c)}`}</b> <span class="text-xs text-muted">an episode{p.batch ? ', batch' : ', at once'}</span></p>
						<p>{modelsLine(p.steps)}</p>
						<p class="text-muted">{reasoningLine(p.steps)}</p>
						<p>{presetLine(p)}</p>
						<p class="mt-auto border-t-2 border-dashed border-line/20 pt-2 text-xs text-muted">
							{#if p.used_by.length}Used by {p.used_by.length}: {p.used_by.slice(0, 3).map((u) => u.title).join(', ')}{p.used_by.length > 3 ? `, +${p.used_by.length - 3}` : ''}
							{:else if p.is_default}Used by every show without a preset{:else}Used by no show yet{/if}
						</p>
						<div class="flex flex-wrap gap-2 pt-1">
							<button type="button" class="btn-sticker bg-card px-3 py-1 text-sm text-ink" onclick={() => edit(p)}>Edit</button>
							<button type="button" class="btn-sticker bg-card px-3 py-1 text-sm text-ink" onclick={() => edit(p, true)}>Duplicate</button>
							{#if !p.is_default}<button type="button" class="btn-sticker bg-card px-3 py-1 text-sm text-ink" onclick={() => makeDefault(p)}>Make default</button>{/if}
						</div>
					</div>
				</article>
			{/each}
		</div>

		<section class="mt-5 card-sticker p-4">
			<div class="flex flex-wrap items-center gap-3">
				<h2 class="text-lg font-semibold">Shows with their own preset</h2>
				<span class="text-xs text-muted">{uses.length} · the rest use ★ {defaultPreset?.name}</span>
				<span class="flex-1"></span>
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-sm text-ink" onclick={() => { adding = !adding; addPreset ||= presets?.find((p) => !p.is_default)?.id ?? 0; }}>
					{adding ? 'Close' : 'Give a show a preset…'}</button>
			</div>
			{#if adding}
				<div class="mt-3 flex flex-wrap items-center gap-2 rounded-xl border-2 border-line bg-paper p-3 text-sm">
					<label for="preset-search" class="sr-only">Show or film</label>
					<input id="preset-search" type="search" class="min-w-0 flex-1 basis-48 input-sticker px-3 py-1.5" placeholder="A show or a film…" bind:value={query} oninput={search} />
					<label for="preset-add" class="sr-only">Preset</label>
					<select id="preset-add" class="input-sticker px-2 py-1.5" bind:value={addPreset}>
						{#each presets as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
					</select>
					{#if found.length}
						<ul class="w-full space-y-1">
							{#each found as x (x.rating_key)}
								<li class="flex items-center gap-2"><span class="flex-1">{x.title}{x.type === 'movie' ? ' (film)' : ''}</span>
									<button type="button" class="btn-sticker bg-card px-2 py-0.5 text-xs text-ink" onclick={() => { assign(x.rating_key, addPreset); query = ''; found = []; }}>Give it {presets.find((p) => p.id === addPreset)?.name}</button></li>
							{/each}
						</ul>
					{:else if query.trim().length >= 2}<p class="w-full text-xs text-muted">No show or film found.</p>{/if}
				</div>
			{/if}
			{#if uses.length}
				<ul class="mt-3 grid grid-cols-1 gap-x-6 gap-y-2 text-sm md:grid-cols-2">
					{#each uses as u (u.rating_key)}
						<li class="flex items-center gap-3">
							<a href="/items/{u.rating_key}" class="min-w-0 flex-1 truncate hover:underline">{u.title}{u.type === 'movie' ? ' (film)' : ''}</a>
							<label for="use-{u.rating_key}" class="sr-only">Preset of {u.title}</label>
							<select id="use-{u.rating_key}" class="w-48 input-sticker px-2 py-1 text-sm" value={u.preset_id}
								onchange={(e) => assign(u.rating_key, +e.currentTarget.value)}>
								<option value={0}>Default (★ {defaultPreset?.name})</option>
								{#each presets as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
							</select>
						</li>
					{/each}
				</ul>
			{:else}
				<p class="mt-2 text-sm text-muted">No show has its own preset yet: give one here or on the show's own page.</p>
			{/if}
		</section>

		<div class="mt-4 grid grid-cols-1 gap-3 text-sm md:grid-cols-2">
			<p class="rounded-xl border-2 border-line bg-sun/40 p-3">Balanced started as your settings as they were, so nothing changed until you gave a show another preset.</p>
			<p class="rounded-xl border-2 border-line bg-card p-3">Write to Plex from an AI checks score of <b>{checksMin.value}</b> (in <a href="/settings" class="underline">Settings</a>) stays one setting for every preset: a cheap translation must pass the same bar, or it waits in Review.</p>
		</div>
	{/if}
{:else}
	<!-- 14b: edit a preset -->
	<div class="mt-2 flex flex-col gap-6 lg:flex-row">
		<div class="flex min-w-0 flex-1 flex-col gap-3">
			<p class="text-sm text-muted">AI translation presets › {draft.id ? 'Edit' : 'New'}</p>
			<div class="flex flex-wrap items-end gap-4">
				<label class="flex flex-col gap-1 text-xs text-muted">Name
					<input class="w-72 max-w-full input-sticker px-3 py-1.5 text-xl font-semibold text-ink" maxlength="40" bind:value={draft.name} /></label>
				<label class="flex items-center gap-2 pb-2 text-sm"><input type="checkbox" bind:checked={draft.is_default} disabled={presets?.find((p) => p.id === draft?.id)?.is_default} /> Default for shows without a preset</label>
			</div>
			<section class="overflow-hidden card-sticker">
				{#each aiSteps as s (s)}
					{@const off = (s === 'review' && draft.review === 'off') || (s === 'escalate' && !draft.escalate)}
					<div class="grid grid-cols-1 items-center gap-2 border-b-2 border-line/10 px-4 py-2.5 text-sm sm:grid-cols-[5.5rem_minmax(0,1fr)_13rem_10.5rem] {off ? 'opacity-50' : ''}">
						<b class="capitalize">{s}</b>
						<span class="text-muted">{off ? 'off' : stepInfo[s]}</span>
						<label for="model-{s}" class="sr-only">{s} model</label>
						{#if models === null}
							<input id="model-{s}" class="input-sticker px-2 py-1 font-mono text-xs" bind:value={draft.steps[s].model} disabled={off} placeholder="vendor/model" />
						{:else}
							<select id="model-{s}" class="input-sticker px-2 py-1 text-sm" bind:value={draft.steps[s].model} disabled={off}>
								{#if s === 'prepare'}<option value="">Off</option>{/if}
								{#if draft.steps[s].model && !modelOptions.some((m) => m.id === draft?.steps[s].model)}<option value={draft.steps[s].model}>{listed(draft.steps[s].model)?.name ?? modelShort(draft.steps[s].model)}{listed(draft.steps[s].model) ? (draft.batch ? ' (no batch endpoint)' : '') : ' (not listed)'}</option>{/if}
								{#each modelOptions as m (m.id)}<option value={m.id}>{m.name}</option>{/each}
							</select>
						{/if}
						<label for="reasoning-{s}" class="sr-only">{s} reasoning</label>
						<select id="reasoning-{s}" class="input-sticker px-2 py-1 text-sm" bind:value={draft.steps[s].reasoning} disabled={off || !draft.steps[s].model}>
							{#each reasoningLevels as l (l)}<option value={l}>reasoning {l || 'default'}</option>{/each}
						</select>
					</div>
				{/each}
			</section>
			<section class="overflow-hidden card-sticker" aria-label="From the audio">
				<div class="grid grid-cols-1 items-center gap-2 border-b-2 border-line/10 px-4 py-2.5 text-sm sm:grid-cols-[5.5rem_minmax(0,1fr)_13rem_10.5rem]">
					<b>✦ Listen</b><span class="text-muted">Speech to text, for a subtitle made from the audio</span>
					<select class="input-sticker px-2 py-1 text-sm" bind:value={draft.listen} aria-label="Listen model">
						<option value="">Default (Whisper large v3)</option>
						{#each listenModels as m (m.id)}<option value={m.id}>{m.name}{m.per_hour >= 0 ? ` · $${m.per_hour.toFixed(3)} / h` : ''}</option>{/each}
						{#if draft.listen && !listenModels.some((m) => m.id === draft?.listen)}<option value={draft.listen}>{draft.listen}</option>{/if}
					</select>
					<span></span>
				</div>
				<div class="grid grid-cols-1 items-center gap-2 px-4 py-2.5 text-sm sm:grid-cols-[5.5rem_minmax(0,1fr)_13rem_10.5rem]">
					<b>✦ Correct</b><span class="text-muted">Names from the cast and context, then doubtful lines</span>
					<select class="input-sticker px-2 py-1 text-sm" bind:value={draft.correct.model} aria-label="Correct model">
						<option value="">Default</option>
						{#each modelOptions as m (m.id)}<option value={m.id}>{m.name}</option>{/each}
						{#if draft.correct.model && !modelOptions.some((m) => m.id === draft?.correct.model)}<option value={draft.correct.model}>{modelShort(draft.correct.model)}</option>{/if}
					</select>
					<span class="flex gap-1">
						<select class="input-sticker px-2 py-1 text-sm" bind:value={draft.correct.reasoning} aria-label="Correct reasoning" disabled={!draft.correct.model}>
							{#each reasoningLevels as l (l)}<option value={l}>reasoning {l || 'default'}</option>{/each}
						</select>
						<select class="input-sticker px-2 py-1 text-sm" bind:value={draft.correct.scope} aria-label="Correct reads" disabled={!draft.correct.model}>
							<option value="doubtful">doubtful lines</option><option value="all">every line</option>
						</select>
					</span>
				</div>
			</section>
			<p class="text-xs text-muted">Prepare can be off: no season bible. Reasoning tokens are billed as output.{draft.batch ? ' Only models with a batch endpoint are listed while Batch API is on.' : ''}</p>
			<fieldset class="flex flex-col gap-2">
				<legend class="pb-1.5 font-semibold">The review reads</legend>
				<div class="grid grid-cols-1 gap-2 sm:grid-cols-2 xl:grid-cols-4">
					{#each [
						{ v: 'off', t: 'Nothing', d: 'No review step. Cheapest.' },
						{ v: 'doubtful', t: 'Doubtful lines', d: 'Missing, untranslated, glossary, too fast to read. No rewording for style.' },
						{ v: 'flagged', t: 'Flagged lines', d: 'Every flagged line, and 1 in 20.' },
						{ v: 'all', t: 'Every line', d: 'With the script. Dearest, catches the most.' }
					] as o (o.v)}
						<label class="flex items-start gap-2 rounded-xl border-[3px] border-line bg-card p-2.5 text-sm {draft.review === o.v ? 'outline-3 outline-offset-2 outline-sun' : ''}">
							<input type="radio" name="review" class="mt-1" value={o.v} bind:group={draft.review} />
							<span><b>{o.t}</b><span class="block text-xs text-muted">{o.d}</span></span>
						</label>
					{/each}
				</div>
			</fieldset>
			<div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
				<label class="flex items-start gap-2 rounded-xl border-[3px] border-line bg-card p-2.5 text-sm"><input type="checkbox" class="mt-1" bind:checked={draft.escalate} />
					<span><b>Escalate</b><span class="block text-xs text-muted">Rewrite lines that still break a rule after the review.</span></span></label>
				<label class="flex items-start gap-2 rounded-xl border-[3px] border-line bg-card p-2.5 text-sm"><input type="checkbox" class="mt-1" bind:checked={draft.batch} />
					<span><b>Batch API</b><span class="block text-xs text-muted">Half price, usually minutes, up to 24 h.</span></span></label>
			</div>
			{#if error}<p class="text-sm text-danger" role="alert">{error}</p>{/if}
			<div class="flex flex-wrap gap-2">
				<button type="button" class="btn-sticker px-4 py-1.5 font-semibold" disabled={saving || !draft.name.trim() || !draft.steps.translate.model} onclick={save}>{saving ? 'Saving…' : 'Save preset'}</button>
				<button type="button" class="btn-sticker bg-card px-4 py-1.5 text-ink" onclick={() => { draft = null; error = null; }}>Cancel</button>
				<span class="flex-1"></span>
				{#if draft.id && !presets?.find((p) => p.id === draft?.id)?.is_default}
					<button type="button" class="btn-sticker bg-card px-4 py-1.5 text-ink" onclick={() => { const p = presets?.find((x) => x.id === draft?.id); if (p) remove(p); }}>Delete preset</button>
				{/if}
			</div>
		</div>
		<aside class="flex w-full flex-none flex-col gap-3 lg:w-80 lg:pt-7">
			<section class="card-sticker p-4 text-sm shadow-sticker">
				<h2 class="font-semibold">What it costs</h2>
				{#if saved?.estimate}
					<p class="mt-1"><b class="text-3xl">~{usd(saved.batch ? saved.estimate.batch_cost : saved.estimate.cost)}</b> <span class="text-muted">an episode</span></p>
					<p class="mt-1">{usd(saved.estimate.cost)} at once, {usd(saved.estimate.batch_cost)} in batch. +{usd(saved.batch ? saved.estimate.bible_batch : saved.estimate.bible)} for the first episode of a season (the bible).</p>
					{#if defaultPreset?.estimate && saved.id !== defaultPreset.id}
						{@const r = pct(saved.estimate.cost, defaultPreset.estimate.cost)}
						{#if r > 1}<p class="mt-1 text-xs text-muted">About ×{r} {defaultPreset.name}.</p>{/if}
					{/if}
					<p class="mt-1 text-xs text-muted">For an episode of about 600 lines, calibrated on your last jobs. Saved values: save to price a change.</p>
				{:else}
					<p class="mt-1 text-muted">Priced once saved.</p>
				{/if}
			</section>
			{#if saved}
				<section class="card-sticker p-4 text-sm">
					<h2 class="font-semibold">Used by {saved.is_default ? 'every show without a preset' : saved.used_by.length}</h2>
					{#if saved.used_by.length}<p class="mt-1">{saved.used_by.map((u) => u.title).join(' · ')}</p>{/if}
					<p class="mt-1 text-xs text-muted">A change applies to the next jobs. Jobs already started keep the preset as it was.</p>
				</section>
			{/if}
			<section class="card-sticker p-4 text-sm">
				<h2 class="font-semibold">Compare before you choose</h2>
				<p class="mt-1">The translation lab runs up to 4 mixes side by side on one episode: quality against price.</p>
				<a href="/settings/lab" class="mt-2 inline-block btn-sticker bg-card px-3 py-1 text-ink">Open the lab · ~$0.05</a>
			</section>
		</aside>
	</div>
{/if}
