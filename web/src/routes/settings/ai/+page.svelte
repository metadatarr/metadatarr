<script lang="ts">
	import { api, usd, type AICase, type AIModel, type AIPreset, type AIStatus } from '#lib/api.ts';
	import ModelPicker from '#lib/components/ModelPicker.svelte';
	import SettingRow from '#lib/components/SettingRow.svelte';
	import SettingsScreen from '#lib/components/SettingsScreen.svelte';
	import { ago } from '#lib/time.ts';
	import { episodeCost } from '#lib/presets.ts';
	import { settings } from '#lib/settings.svelte.ts';

	// What AI is used for, each with its model. Subtitle translations have their own, in presets.
	const uses: { use: AICase; label: string; help: string; none?: { value: string; label: string } }[] = [
		{ use: 'translate', label: 'Translate a title or a summary', help: 'Used most often. A cheap, fast model is enough.' },
		{ use: 'web', label: 'Write a summary from the web', help: 'When TMDB has no text in any language. A stronger model writes better.' },
		{ use: 'draft', label: 'Write a summary without a source', help: 'From the title, year and genres only, when web search is off.', none: { value: '', label: 'Same as for translating' } },
		{ use: 'logo', label: 'Make a logo', help: 'Redraws a logo sharper or in your language, or makes one from the poster. About $0.04 each with Gemini 2.5 Flash Image.', none: { value: 'off', label: 'Off' } },
		{ use: 'image_text', label: 'Read picture subtitles', help: 'Turns subtitles made of pictures into text, so that they can be translated. About $0.10 a film.', none: { value: 'off', label: 'Off' } },
		{ use: 'subtitle', label: 'Check a subtitle', help: 'Compares its lines with the film and gives the score.', none: { value: '', label: 'Same as for translating' } }
	];
	const steps: Partial<Record<AICase, string>> = { subtitle_prepare: 'Subtitle translation, names and tone', subtitle_translate: 'Subtitle translation', subtitle_review: 'Subtitle translation, doubtful lines', subtitle_escalate: 'Subtitle translation, hardest lines' };

	// undefined = loading, null = the service has no list.
	let models = $state.raw<Partial<Record<AICase, AIModel[] | null>>>({});
	let readAt = $state('');
	let reading = $state(false);
	let error = $state('');
	let status = $state.raw<AIStatus | null>(null);
	let presets = $state.raw<AIPreset[]>([]);

	async function loadModels(again = false) {
		reading = true;
		error = '';
		const list = (use: AICase, q = '') => api<{ models: AIModel[] | null; fetched_at: string }>('GET', `/api/ai/models?case=${use}${q}`);
		try {
			// The first read refreshes the server's copy; the others use it.
			const first = await list(uses[0].use, again ? '&refresh=1' : '');
			const rest = await Promise.all(uses.slice(1).map((u) => list(u.use)));
			models = Object.fromEntries(uses.map((u, i) => [u.use, (i ? rest[i - 1] : first).models]));
			readAt = first.fetched_at;
		} catch (e) {
			error = (e as Error).message;
			models = Object.fromEntries(uses.map((u) => [u.use, null]));
		} finally {
			reading = false;
		}
	}
	const loadStatus = () => api<AIStatus>('GET', '/api/ai/status').then((s) => (status = s)).catch(() => {});
	const ready = $derived(!!settings.get('openrouter_api_key')?.is_set);
	$effect(() => {
		if (!ready) return;
		loadModels();
		loadStatus();
		api<{ presets: AIPreset[] }>('GET', '/api/ai/presets').then((r) => (presets = r.presets)).catch(() => {});
	});

	const replaced = $derived(Object.entries(status?.replaced ?? {}).map(([use, from]) => ({ label: uses.find((u) => u.use === use)?.label ?? steps[use as AICase] ?? use, from, to: status?.models?.[use as AICase] })));
	const preset = $derived(presets.find((p) => p.is_default));
	const web = $derived(settings.get('ai_web_search'));
	const results = $derived(settings.get('ai_web_max_results'));
</script>

<SettingsScreen title="AI">
	{#if !ready}
		<div class="panel px-4 py-4"><h2 class="text-lg">AI is not set up</h2>
			<p class="mt-1 max-w-2xl text-muted">With an OpenRouter key, AI can write missing texts, make logos, translate and check subtitles. Each use costs a little, and only happens when you ask for it.</p>
			<a href="/settings/connections#openrouter" class="btn btn-main mt-3">Set up OpenRouter</a></div>
	{:else}
		{#if replaced.length}
			<div class="mb-4 rounded-lg bg-warn-soft px-4 py-3 text-warn" role="status"><b class="font-semibold">OpenRouter no longer has {replaced.length === 1 ? 'a model you chose' : 'some models you chose'}.</b> Another one is used until you choose again:
				<ul class="mt-1 list-disc pl-5">{#each replaced as r (r.label)}<li class="[overflow-wrap:anywhere]">{r.label}: {r.from} is replaced by {r.to || 'the one for translating'}</li>{/each}</ul></div>
		{/if}
		<section class="panel" aria-labelledby="models-title">
			<div class="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-line px-4 py-2.5"><h2 id="models-title" class="text-base">Which model does what</h2>
				<span class="ml-auto text-sm text-muted">{readAt ? `Prices read ${ago(readAt)}` : ''}</span>
				<button type="button" class="text-sm text-link underline underline-offset-2" disabled={reading} onclick={() => loadModels(true)}>{reading ? 'Reading…' : 'Read them again'}</button></div>
			{#if error}<p class="border-b border-line px-4 py-2.5 text-sm text-danger" role="alert">The models could not be read: {error}. You can still type one.</p>{/if}
			<div class="divide-y divide-line">
				{#each uses as u (u.use)}
					{@const st = settings.get(`ai_model_${u.use}`)}
					{#if st}
						<SettingRow label={u.label} {st} onsaved={loadStatus}>
							{#snippet help()}{u.help}{/snippet}
							{#snippet children(save, off)}
								{#if st.source === 'db' && !off && st.default}<button type="button" class="text-sm text-link underline underline-offset-2" title={st.default} onclick={() => save({ [st.key]: null })}>Back to the usual one</button>{/if}
								<ModelPicker class="w-64 max-md:w-full" value={st.value ?? ''} models={models[u.use]} label={u.label} none={u.none} disabled={off} onpick={(v) => save({ [st.key]: v })} />
							{/snippet}
						</SettingRow>
					{/if}
				{/each}
			</div>
		</section>

		{#if web && results}
			<section class="panel mt-4 divide-y divide-line" aria-labelledby="web-title">
				<h2 id="web-title" class="px-4 py-2.5 text-base">When TMDB has no text</h2>
				<SettingRow label="Search the web" st={web}>
					{#snippet help()}OpenRouter bills each search on top of the model.{/snippet}
					{#snippet children(save, off)}<select class="field" aria-label="Search the web" value={web.value} disabled={off} onchange={(e) => save({ ai_web_search: e.currentTarget.value })}><option value="on">Yes</option><option value="off">No, write without a source</option></select>{/snippet}
				</SettingRow>
				<SettingRow label="Pages read for each search" st={results}>
					{#snippet help()}1 to 10. More pages cost more.{/snippet}
					{#snippet children(save, off)}<input type="number" min="1" max="10" class="field w-20" aria-label="Pages read for each search" value={results.value} disabled={off} onchange={(e) => save({ ai_web_max_results: e.currentTarget.value })} />{/snippet}
				</SettingRow>
			</section>
		{/if}

		<section class="panel mt-4 divide-y divide-line" aria-labelledby="translation-title">
			<h2 id="translation-title" class="px-4 py-2.5 text-base">Subtitle translation</h2>
			<div class="flex flex-wrap items-center gap-x-6 gap-y-2 px-4 py-3"><div class="min-w-0 flex-1 basis-60"><b class="font-semibold">Translation presets</b>
				<p class="text-sm text-muted">Which models translate, and how carefully. {preset ? `${preset.name} is used unless a show has its own${episodeCost(preset) === undefined ? '' : `: about ${usd(episodeCost(preset)!)} an episode`}.` : ''}</p></div><a href="/settings/presets" class="btn">Open the presets</a></div>
			<div class="flex flex-wrap items-center gap-x-6 gap-y-2 px-4 py-3"><div class="min-w-0 flex-1 basis-60"><b class="font-semibold">Translation lab</b>
				<p class="text-sm text-muted">Tries up to 4 mixes of models on the same lines, to compare quality and price. Nothing goes to Plex.</p></div><a href="/settings/lab" class="btn">Open the lab</a></div>
		</section>
	{/if}
</SettingsScreen>
