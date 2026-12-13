<script lang="ts">
	import { api, type AICase, type AIModel, type AIStatus, type Setting } from '#lib/api.ts';
	import ChecksSettings from '#lib/components/ChecksSettings.svelte';
	import ModelPicker from '#lib/components/ModelPicker.svelte';
	import PlexWebhook from '#lib/components/PlexWebhook.svelte';

	let settings = $state<Setting[] | null>(null);
	let error = $state<string | null>(null);
	let saved = $state<string | null>(null);

	let token = $state('');
	let logLevel = $state('info');
	let testing = $state(false);
	let testResult = $state<{ ok: boolean; error?: string } | null>(null);

	const tokenSetting = $derived(settings?.find((s) => s.key === 'tmdb_token'));
	const fanartKey = $derived(settings?.find((s) => s.key === 'fanart_api_key'));
	const fanartClient = $derived(settings?.find((s) => s.key === 'fanart_client_key'));

	let apiKey = $state('');
	let clientKey = $state('');
	let fanartTesting = $state(false);
	let fanartResult = $state<{ ok: boolean; error?: string } | null>(null);

	async function testFanart() {
		fanartTesting = true;
		fanartResult = null;
		try {
			fanartResult = await api('POST', '/api/fanart/test', apiKey ? { api_key: apiKey } : {});
		} catch (e) {
			fanartResult = { ok: false, error: (e as Error).message };
		} finally {
			fanartTesting = false;
		}
	}

	async function saveFanart(changes: Record<string, string | null>, label: string) {
		await save(changes, label);
		apiKey = '';
		clientKey = '';
	}

	// OpenSubtitles.com (subtitle studio and Find subtitles).
	let osValues = $state<Record<string, string>>({});
	async function saveOS(changes: Record<string, string | null>, label: string) {
		await save(changes, label);
		osValues = {};
		osResult = null;
	}
	let osTesting = $state(false);
	let osResult = $state<{ ok: boolean; error?: string; logged_in?: boolean; quota?: { allowed: number; remaining: number } | null } | null>(null);
	async function testOS() {
		osTesting = true;
		osResult = null;
		try {
			osResult = await api('POST', '/api/opensubtitles/test');
		} catch (e) {
			osResult = { ok: false, error: (e as Error).message };
		} finally {
			osTesting = false;
		}
	}

	// AI assist (OpenRouter).
	const find = (key: string) => settings?.find((s) => s.key === key);
	const aiKey = $derived(find('openrouter_api_key'));
	const aiBaseURL = $derived(find('openrouter_base_url'));
	const aiWeb = $derived(find('ai_web_search'));
	const aiMax = $derived(find('ai_web_max_results'));
	let orKey = $state('');
	let baseURL = $state('');
	let webSearch = $state('on');
	let maxResults = $state('5');
	let aiTesting = $state(false);
	let aiResult = $state<{ ok: boolean; error?: string } | null>(null);
	// Models per case: undefined = loading, null = no model list (free text).
	let models = $state<Partial<Record<AICase, AIModel[] | null>>>({});
	let modelsError = $state<string | null>(null);
	let modelsAt = $state('');
	let refreshing = $state(false);

	const cases: { key: AICase; setting: string; reasoning?: string; label: string; help: string; empty?: string; emptyValue?: string }[] = [
		{ key: 'translate', setting: 'ai_model_translate', label: 'Translation',
			help: "Translates TMDB's text from another language. Called most often: a cheap, fast model is enough." },
		{ key: 'web', setting: 'ai_model_web', label: 'Description from the web',
			help: 'Searches the web and writes a summary when TMDB has no text at all. A stronger model helps.' },
		{ key: 'draft', setting: 'ai_model_draft', label: 'Draft without sources',
			help: 'Writes from the title, year and genres only, when web search is off. Labelled low confidence.',
			empty: 'Same as Translation' },
		{ key: 'logo', setting: 'ai_model_logo', label: 'Logos',
			help: 'Redraws a logo larger or in your language, or designs one from the poster, as a transparent PNG. Only models that take and return images are listed. About $0.04 per logo with Gemini 2.5 Flash Image.',
			empty: 'Off', emptyValue: 'off' },
		{ key: 'image_text', setting: 'ai_model_image_text', label: 'Image subtitles (PGS)',
			help: 'Reads the text of picture subtitles from the file, on a click, so they can be translated. Only models that take images are listed. About $0.10 a film (1,000 captions).',
			empty: 'Off', emptyValue: 'off' },
		{ key: 'subtitle', setting: 'ai_model_subtitle', label: 'Subtitles',
			help: 'Subtitle studio: checks that a subtitle matches the film, and is the default of the four translation steps below.',
			empty: 'Same as Translation' },
		// The subtitle translation steps (#40): output tokens cost most, so a strong model where the output is small.
		{ key: 'subtitle_prepare', setting: 'ai_model_subtitle_prepare', reasoning: 'ai_reasoning_subtitle_prepare', label: 'Subtitle translation: prepare',
			help: 'Reads the whole script once and writes the translation bible (characters, tu/vous, glossary), reused by every episode of a show. Small output: a strong model is affordable.',
			empty: 'Same as Subtitles' },
		{ key: 'subtitle_translate', setting: 'ai_model_subtitle_translate', reasoning: 'ai_reasoning_subtitle_translate', label: 'Subtitle translation: translate',
			help: 'Translates the script in chunks of 100 cues: almost all the output tokens, so most of the cost. A cheap model, reasoning off.',
			empty: 'Same as Subtitles' },
		{ key: 'subtitle_review', setting: 'ai_model_subtitle_review', reasoning: 'ai_reasoning_subtitle_review', label: 'Subtitle translation: review',
			help: 'Reads the draft against the script and returns corrections only (meaning, tu/vous, gender, names, the cues the checks flagged). A strong model.',
			empty: 'Same as Subtitles', emptyValue: '' },
		{ key: 'subtitle_escalate', setting: 'ai_model_subtitle_escalate', reasoning: 'ai_reasoning_subtitle_escalate', label: 'Subtitle translation: escalate',
			help: 'Rewrites the few cues that still break a subtitle rule after the review (line too long, missing, untranslated).',
			empty: 'Same as Subtitles' }
	];
	const generalCases = $derived(cases.filter((c) => !c.reasoning));
	const stepCases = $derived(cases.filter((c) => c.reasoning));
	const reasoningLevels = ['default', 'none', 'low', 'medium', 'high'];

	// Subtitle translation (#102, storyboard 01f): the mix, the Batch API, the
	// review scope and the AI checks score from which a download is written.
	const mixSetting = $derived(find('ai_subtitle_mix'));
	const batchSetting = $derived(find('ai_subtitle_batch'));
	const scopeSetting = $derived(find('ai_subtitle_review_scope'));
	const checksMinSetting = $derived(find('subtitle_ai_checks_min'));
	const skipAudioSetting = $derived(find('subtitle_skip_audio'));
	const saver = $derived((mixSetting?.value || 'saver') === 'saver');
	const batchOn = $derived((batchSetting?.value || 'on') === 'on');
	let checksMin = $state('85');
	let aiStatus = $state<AIStatus | null>(null);
	async function loadAIStatus() {
		aiStatus = await api<AIStatus>('GET', '/api/ai/status').catch(() => null);
	}
	const modelName = (c: AICase, id: string | undefined) =>
		(id && models[c]?.find((m) => m.id === id || m.id === `${id}:batch`)?.name) || id || '';
	const replacedList = $derived(Object.entries(aiStatus?.replaced ?? {}).map(([c, m]) => ({
		label: cases.find((x) => x.key === c)?.label ?? c, from: m as string, to: aiStatus?.models?.[c as AICase] ?? '' })));
	// Steps with a model of their own: it wins over the Saver mix.
	const ownSteps = $derived(stepCases.filter((c) => find(c.setting)?.value).map((c) => c.label.replace('Subtitle translation: ', '')));
	// Batch models among the subtitle step's list, for "Run through the Batch API".
	const batchCount = $derived.by(() => {
		const l = models.subtitle_translate;
		return l ? { batch: l.filter((m) => m.batch).length, all: l.length } : null;
	});
	let reasoning = $state<Record<string, string>>({});

	async function loadModels(refresh = false) {
		modelsError = null;
		refreshing = refresh;
		try {
			// The first request (re)loads the server's cache; the others read it.
			const first = await api<{ models: AIModel[] | null; fetched_at: string }>(
				'GET', `/api/ai/models?case=${cases[0].key}${refresh ? '&refresh=1' : ''}`);
			const rest = await Promise.all(cases.slice(1).map((c) =>
				api<{ models: AIModel[] | null }>('GET', `/api/ai/models?case=${c.key}`)));
			models = Object.fromEntries(cases.map((c, i) => [c.key, i === 0 ? first.models : rest[i - 1].models]));
			modelsAt = first.fetched_at;
		} catch (e) {
			modelsError = (e as Error).message;
			models = Object.fromEntries(cases.map((c) => [c.key, null])); // free text
		} finally {
			refreshing = false;
		}
	}

	async function testAI() {
		aiTesting = true;
		aiResult = null;
		try {
			aiResult = await api('POST', '/api/ai/test', orKey ? { api_key: orKey } : {});
		} catch (e) {
			aiResult = { ok: false, error: (e as Error).message };
		} finally {
			aiTesting = false;
		}
	}

	async function saveAI(changes: Record<string, string | null>, label: string) {
		const reload = 'openrouter_api_key' in changes || 'openrouter_base_url' in changes;
		await save(changes, label);
		orKey = '';
		syncAI();
		if (reload && find('openrouter_api_key')?.is_set) loadModels();
		loadAIStatus();
	}

	function syncAI() {
		baseURL = find('openrouter_base_url')?.value ?? '';
		webSearch = find('ai_web_search')?.value ?? 'on';
		maxResults = find('ai_web_max_results')?.value ?? '5';
		checksMin = find('subtitle_ai_checks_min')?.value || '85';
	}

	const status = (st: Setting | undefined) =>
		!st?.is_set ? 'not configured' : st.source === 'env' ? `configured (from ${st.env})` : 'configured';
	const logSetting = $derived(settings?.find((s) => s.key === 'log_level'));

	// Item page language filter, one per kind of provider artwork.
	const artKinds = [
		{ key: 'art_langs_poster', label: 'Posters' },
		{ key: 'art_langs_background', label: 'Backgrounds' },
		{ key: 'art_langs_logo', label: 'Logos' },
		{ key: 'art_langs_square', label: 'Square art' }
	];
	let artLangs = $state<Record<string, string>>({});
	// "FR, en ,none" -> "fr,en,none"
	const normLangs = (v: string) => v.split(',').map((l) => l.trim().toLowerCase()).filter(Boolean).join(',');
	function saveArtLangs() {
		const changes = Object.fromEntries(artKinds.filter((k) => !find(k.key)?.read_only)
			.map((k) => [k.key, normLangs(artLangs[k.key] ?? '') || null]));
		save(changes, 'Artwork languages saved');
	}

	async function load() {
		try {
			settings = (await api<{ settings: Setting[] }>('GET', '/api/settings')).settings;
			logLevel = settings.find((s) => s.key === 'log_level')?.value ?? 'info';
			artLangs = Object.fromEntries(artKinds.map((k) => [k.key, find(k.key)?.value ?? '']));
			syncAI();
			if (find('openrouter_api_key')?.is_set) {
				loadModels();
				loadAIStatus();
			}
		} catch (e) {
			error = (e as Error).message;
		}
	}

	async function test() {
		testing = true;
		testResult = null;
		try {
			testResult = await api('POST', '/api/tmdb/test', token ? { token } : {});
		} catch (e) {
			testResult = { ok: false, error: (e as Error).message };
		} finally {
			testing = false;
		}
	}

	async function save(changes: Record<string, string | null>, label: string) {
		error = null;
		saved = null;
		try {
			settings = (await api<{ settings: Setting[] }>('PUT', '/api/settings', changes)).settings;
			saved = label;
			token = '';
		} catch (e) {
			error = (e as Error).message;
		}
	}

	$effect(() => {
		load();
	});
</script>

<svelte:head><title>Settings · Metadatarr</title></svelte:head>

<h1 class="text-3xl font-bold">Settings</h1>

{#if error}
	<p class="mt-4 text-sm text-danger">{error}</p>
{/if}

{#if settings}
	<section class="mt-8 max-w-2xl card-sticker p-5">
		<h2 class="text-lg font-semibold">TMDB</h2>
		<p class="mt-1 text-sm text-muted">
			Paste your TMDB <span class="font-medium text-ink">API Read Access Token</span> (the
			long "v4" token from
			<a class="text-link underline" href="https://www.themoviedb.org/settings/api"
				target="_blank" rel="noopener">themoviedb.org → Settings → API</a>). It is stored on this
			server and never shown again.
		</p>

		<div class="mt-3 text-sm">
			Status:
			{#if tokenSetting?.is_set}
				<span class="text-ok">configured</span>
				{#if tokenSetting.source === 'env'}
					<span class="text-muted">(from the {tokenSetting.env} environment variable)</span>
				{/if}
			{:else}
				<span class="text-link">not configured</span>
			{/if}
		</div>

		{#if tokenSetting?.read_only}
			<p class="mt-3 text-sm text-muted">
				Set by an environment variable: change it in your container configuration.
			</p>
			<button class="mt-3 btn-sticker bg-card text-ink px-3 py-1.5 text-sm"
				onclick={test} disabled={testing}>{testing ? 'Testing…' : 'Test token'}</button>
		{:else}
			<label class="mt-4 block text-sm" for="tmdb-token">
				{tokenSetting?.is_set ? 'Replace token' : 'Token'}
			</label>
			<input id="tmdb-token" type="password" autocomplete="off" bind:value={token}
				placeholder="eyJhbGciOi…"
				class="mt-1 w-full input-sticker px-3 py-2 font-mono text-sm" />
			<div class="mt-3 flex flex-wrap gap-2">
				<button class="btn-sticker bg-card text-ink px-3 py-1.5 text-sm"
					onclick={test} disabled={testing || (!token && !tokenSetting?.is_set)}>
					{testing ? 'Testing…' : token ? 'Test this token' : 'Test saved token'}
				</button>
				<button class="btn-sticker px-3 py-1.5 text-sm"
					onclick={() => save({ tmdb_token: token }, 'TMDB token saved')} disabled={!token}>
					Save token
				</button>
				{#if tokenSetting?.is_set && tokenSetting.source === 'db'}
					<button class="rounded-xl px-3 py-1.5 text-sm text-danger hover:bg-paper"
						onclick={() => save({ tmdb_token: null }, 'TMDB token removed')}>Remove</button>
				{/if}
			</div>
		{/if}

		{#if testResult}
			<p class="mt-3 text-sm {testResult.ok ? 'text-ok' : 'text-danger'}">
				{testResult.ok ? 'Token works.' : testResult.error}
			</p>
		{/if}
	</section>

	<section class="mt-6 max-w-2xl card-sticker p-5">
		<h2 class="text-lg font-semibold">fanart.tv <span class="text-sm font-normal text-muted">(optional)</span></h2>
		<p class="mt-1 text-sm text-muted">
			A second source of logos, often in more languages than TMDB. Get a project API key from
			<a class="text-link underline" href="https://fanart.tv/get-an-api-key/" target="_blank" rel="noopener">fanart.tv</a>.
			A personal key is optional: with it, new artwork reaches you after about 2 days instead of 7.
			Logos are looked up at the next scan, for items without a logo only. Keys are stored on this
			server and never shown again.
		</p>

		{#each [{ st: fanartKey, key: 'fanart_api_key', label: 'API key', get: () => apiKey, set: (v: string) => (apiKey = v) },
			{ st: fanartClient, key: 'fanart_client_key', label: 'Personal key', get: () => clientKey, set: (v: string) => (clientKey = v) }] as f (f.key)}
			<div class="mt-4 text-sm">
				<span class="font-medium">{f.label}:</span>
				<span class={f.st?.is_set ? 'text-ok' : 'text-muted'}>{status(f.st)}</span>
			</div>
			{#if !f.st?.read_only}
				<div class="mt-1 flex flex-wrap gap-2">
					<input id={f.key} type="password" autocomplete="off" aria-label={f.label}
						value={f.get()} oninput={(e) => f.set(e.currentTarget.value)}
						placeholder={f.st?.is_set ? 'Replace…' : ''}
						class="min-w-0 flex-1 input-sticker px-3 py-1.5 font-mono text-sm" />
					<button class="btn-sticker px-3 py-1.5 text-sm" disabled={!f.get()}
						onclick={() => saveFanart({ [f.key]: f.get() }, `fanart.tv ${f.label.toLowerCase()} saved`)}>Save</button>
					{#if f.st?.is_set && f.st.source === 'db'}
						<button class="rounded-xl px-3 py-1.5 text-sm text-danger hover:bg-paper"
							onclick={() => saveFanart({ [f.key]: null }, `fanart.tv ${f.label.toLowerCase()} removed`)}>Remove</button>
					{/if}
				</div>
			{/if}
		{/each}

		<button class="mt-4 btn-sticker bg-card text-ink px-3 py-1.5 text-sm"
			onclick={testFanart} disabled={fanartTesting || (!apiKey && !fanartKey?.is_set)}>
			{fanartTesting ? 'Testing…' : apiKey ? 'Test this API key' : 'Test saved API key'}
		</button>
		{#if fanartResult}
			<p class="mt-3 text-sm {fanartResult.ok ? 'text-ok' : 'text-danger'}">
				{fanartResult.ok ? 'API key works.' : fanartResult.error}
			</p>
		{/if}
	</section>

	<section class="mt-6 max-w-2xl card-sticker p-5">
		<h2 class="text-lg font-semibold">OpenSubtitles.com <span class="text-sm font-normal text-muted">(optional)</span></h2>
		<p class="mt-1 text-sm text-muted">
			A subtitle source for the subtitle studio, downloaded by Metadatarr itself (Find subtitles uses it when Plex's own search has nothing).
			Create an API consumer on
			<a class="text-link underline" href="https://www.opensubtitles.com/en/consumers" target="_blank" rel="noopener">opensubtitles.com</a>.
			With your username and password, downloads count against your account's daily quota instead of the small
			anonymous one. Stored on this server and never shown again.
		</p>

		{#each [{ key: 'opensubtitles_api_key', label: 'API key', type: 'password' },
			{ key: 'opensubtitles_username', label: 'Username', type: 'text' },
			{ key: 'opensubtitles_password', label: 'Password', type: 'password' }] as f (f.key)}
			{@const st = find(f.key)}
			<div class="mt-4 text-sm">
				<span class="font-medium">{f.label}:</span>
				<span class={st?.is_set ? 'text-ok' : 'text-muted'}>{status(st)}</span>
			</div>
			{#if st && !st.read_only}
				<div class="mt-1 flex flex-wrap gap-2">
					<input id={f.key} type={f.type} autocomplete="off" aria-label="OpenSubtitles.com {f.label.toLowerCase()}"
						value={osValues[f.key] ?? ''} oninput={(e) => (osValues[f.key] = e.currentTarget.value)}
						placeholder={st.is_set ? 'Replace…' : ''}
						class="min-w-0 flex-1 input-sticker px-3 py-1.5 font-mono text-sm" />
					<button class="btn-sticker px-3 py-1.5 text-sm" disabled={!osValues[f.key]}
						onclick={() => saveOS({ [f.key]: osValues[f.key] }, `OpenSubtitles.com ${f.label.toLowerCase()} saved`)}>Save</button>
					{#if st.is_set && st.source === 'db'}
						<button class="rounded-xl px-3 py-1.5 text-sm text-danger hover:bg-paper"
							onclick={() => saveOS({ [f.key]: null }, `OpenSubtitles.com ${f.label.toLowerCase()} removed`)}>Remove</button>
					{/if}
				</div>
			{/if}
		{/each}

		<button class="mt-4 btn-sticker bg-card text-ink px-3 py-1.5 text-sm"
			onclick={testOS} disabled={osTesting || !find('opensubtitles_api_key')?.is_set}>
			{osTesting ? 'Testing…' : 'Test saved settings'}
		</button>
		{#if osResult}
			<p class="mt-3 text-sm {osResult.ok ? 'text-ok' : 'text-danger'}">
				{#if !osResult.ok}{osResult.error}
				{:else if osResult.logged_in && osResult.quota}API key and login work: {osResult.quota.remaining} of {osResult.quota.allowed} downloads left today.
				{:else}API key works (no login: the small anonymous quota applies).{/if}
			</p>
		{/if}
	</section>

	<section class="mt-6 max-w-2xl card-sticker p-5">
		<h2 class="text-lg font-semibold">AI assist <span class="text-sm font-normal text-muted">(optional, OpenRouter)</span></h2>
		<p class="mt-1 text-sm text-muted">
			Drafts missing summaries, taglines and titles in the library's language from the item page: it translates
			TMDB's text from another language, or searches the web when TMDB has nothing. It can also make
			logos: a low-resolution one redrawn larger, one in your language from a logo in another, or one in the
			poster's style when there is none. Drafts fill the edit form and redrawn logos are listed next to the others;
			you review them and apply them to Plex yourself. Nothing is sent during scans: every call follows a click
			and is billed to your
			<a class="text-link underline" href="https://openrouter.ai/settings/keys" target="_blank" rel="noopener">OpenRouter</a>
			account. Only the title, year, genres, IDs, TMDB text and the logo being redrawn are sent. The key is stored on this server and never
			shown again.
		</p>

		<div class="mt-4 text-sm">
			<span class="font-medium">API key:</span>
			<span class={aiKey?.is_set ? 'text-ok' : 'text-muted'}>{status(aiKey)}</span>
		</div>
		{#if !aiKey?.read_only}
			<div class="mt-1 flex flex-wrap gap-2">
				<input id="openrouter-key" type="password" autocomplete="off" aria-label="OpenRouter API key"
					bind:value={orKey} placeholder={aiKey?.is_set ? 'Replace…' : 'sk-or-v1-…'}
					class="min-w-0 flex-1 input-sticker px-3 py-1.5 font-mono text-sm" />
				<button class="btn-sticker px-3 py-1.5 text-sm" disabled={!orKey}
					onclick={() => saveAI({ openrouter_api_key: orKey }, 'OpenRouter key saved')}>Save</button>
				{#if aiKey?.is_set && aiKey.source === 'db'}
					<button class="rounded-xl px-3 py-1.5 text-sm text-danger hover:bg-paper"
						onclick={() => saveAI({ openrouter_api_key: null }, 'OpenRouter key removed')}>Remove</button>
				{/if}
			</div>
		{/if}
		<button class="mt-3 btn-sticker bg-card text-ink px-3 py-1.5 text-sm"
			onclick={testAI} disabled={aiTesting || (!orKey && !aiKey?.is_set)}>
			{aiTesting ? 'Testing…' : orKey ? 'Test this key' : 'Test saved key'}
		</button>
		{#if aiResult}
			<p class="mt-3 text-sm {aiResult.ok ? 'text-ok' : 'text-danger'}">
				{aiResult.ok ? 'Key works.' : aiResult.error}
			</p>
		{/if}

		{#if aiKey?.is_set}
			<h3 class="mt-6 font-semibold">Web search</h3>
			<div class="mt-2 flex flex-wrap items-end gap-3 text-sm">
				<label class="block">
					<span class="block">When TMDB has no text</span>
					<select bind:value={webSearch} disabled={aiWeb?.read_only} class="mt-1 input-sticker px-3 py-1.5 text-sm">
						<option value="on">search the web</option>
						<option value="off">don't search (metadata only)</option>
					</select>
				</label>
				<label class="block">
					<span class="block">Results per search</span>
					<input type="number" min="1" max="10" bind:value={maxResults} disabled={aiMax?.read_only}
						class="mt-1 w-20 input-sticker px-3 py-1.5 text-sm" />
				</label>
				{#if !aiWeb?.read_only || !aiMax?.read_only}
					<button class="btn-sticker bg-card text-ink px-3 py-1.5 text-sm"
						disabled={webSearch === aiWeb?.value && String(maxResults) === aiMax?.value}
						onclick={() => saveAI({
							...(aiWeb?.read_only ? {} : { ai_web_search: webSearch }),
							...(aiMax?.read_only ? {} : { ai_web_max_results: String(maxResults) })
						}, 'Web search saved')}>Save</button>
				{/if}
			</div>
			<p class="mt-1 text-xs text-muted">OpenRouter charges each web search on top of the model; more results cost more.</p>

			<div class="mt-6 flex flex-wrap items-center gap-2">
				<h3 class="font-semibold">AI models</h3>
				<button class="ml-auto rounded-xl px-2 py-1 text-xs text-link hover:bg-paper" disabled={refreshing}
					onclick={() => loadModels(true)}>{refreshing ? 'Refreshing…' : 'Refresh list'}</button>
			</div>
			<p class="text-xs text-muted">
				Each case can use its own model. Only models that fit the case are listed, with their price.
				{#if modelsAt}List from {new Date(modelsAt).toLocaleString()}.{/if}
			</p>
			{#if modelsError}
				<p class="mt-2 text-sm text-danger">Could not load the model list: {modelsError}. Type a model ID instead.</p>
			{/if}
			{#each generalCases as c (c.key)}
				{@const st = find(c.setting)}
				{#if st}
					<ModelPicker setting={st} label={c.label} help={c.help} models={models[c.key]} emptyLabel={c.empty} emptyValue={c.emptyValue}
						onsave={(v) => saveAI({ [c.setting]: v }, `${c.label} model saved`)} />
					{@const rs = c.reasoning ? find(c.reasoning) : undefined}
					{#if c.reasoning && rs}
						<div class="mt-1 flex flex-wrap items-center gap-2 text-sm">
							<label for={rs.key} class="text-xs">Reasoning</label>
							<select id={rs.key} class="input-sticker px-2 py-1 text-sm" disabled={rs.read_only}
								value={reasoning[rs.key] ?? rs.value ?? ''} onchange={(e) => (reasoning[rs.key] = e.currentTarget.value)}>
								{#each reasoningLevels as l (l)}<option value={l}>{l === 'default' ? "the model's default" : l}</option>{/each}
							</select>
							{#if !rs.read_only}
								<button class="btn-sticker bg-card px-2 py-0.5 text-xs text-ink" disabled={!reasoning[rs.key] || reasoning[rs.key] === rs.value}
									onclick={() => saveAI({ [rs.key]: reasoning[rs.key] }, `${c.label} reasoning saved`)}>Save</button>
							{/if}
							<span class="text-xs text-muted">Reasoning tokens are billed as output.</span>
						</div>
					{/if}
				{/if}
			{/each}

			<h3 class="mt-8 font-semibold">Subtitle translation</h3>
			<fieldset class="mt-2 space-y-2 text-sm" disabled={mixSetting?.read_only}>
				<legend class="sr-only">Models for the subtitle translation</legend>
				<label class="flex gap-2 rounded-xl border-2 p-3 {saver ? 'border-line' : 'border-line/20'}">
					<input type="radio" name="mix" checked={saver} onchange={() => saveAI({ ai_subtitle_mix: 'saver' }, 'Saver mix saved')} />
					<span><b>Saver mix</b>
						<span class="block text-xs text-muted">A strong model where the answer is short, a cheap one for the translation. About $0.04 an episode (half in batch), more for the first of a season.</span></span>
				</label>
				<label class="flex gap-2 rounded-xl border-2 p-3 {!saver ? 'border-line' : 'border-line/20'}">
					<input type="radio" name="mix" checked={!saver} onchange={() => saveAI({ ai_subtitle_mix: 'custom' }, 'My own models saved')} />
					<span><b>My own models</b>
						<span class="block text-xs text-muted">Pick a model per step. An empty step uses the Subtitles model.</span></span>
				</label>
			</fieldset>
			{#if mixSetting?.read_only}<p class="mt-1 text-xs text-muted">Set by {mixSetting.env}.</p>{/if}

			<label class="mt-3 flex gap-2 text-sm">
				<input type="checkbox" checked={batchOn} disabled={batchSetting?.read_only}
					onchange={(e) => saveAI({ ai_subtitle_batch: e.currentTarget.checked ? 'on' : 'off' }, 'Batch API saved')} />
				<span><b>Run through the Batch API</b>
					<span class="block text-xs text-muted">Half price, usually done within minutes, at most 24 h. The studio can still run one translation at once.
						{#if batchOn}Only models that have a batch endpoint are listed below{batchCount ? ` (${batchCount.batch} of ${batchCount.all})` : ''}.{/if}</span></span>
			</label>

			{#if saver}
				<p class="mt-3 text-xs text-muted">With the Saver mix the step models are shown greyed; pick “My own models” to change them.
					{#if ownSteps.length}{ownSteps.join(', ')} {ownSteps.length === 1 ? 'keeps its' : 'keep their'} own model, which wins over the mix.{/if}</p>
			{/if}
			{#each stepCases as c (c.key)}
				{@const st = find(c.setting)}
				{#if st}
					<ModelPicker setting={st} label={c.label} help={c.help} models={models[c.key]} emptyValue={c.emptyValue}
						emptyLabel={saver ? `Saver mix: ${modelName(c.key, aiStatus?.models?.[c.key]) || '…'}` : c.empty}
						batch={batchOn ? true : undefined} disabled={saver}
						onsave={(v) => saveAI({ [c.setting]: v }, `${c.label} model saved`)} />
					{@const rs = c.reasoning ? find(c.reasoning) : undefined}
					{#if c.reasoning && rs}
						<div class="mt-1 flex flex-wrap items-center gap-2 text-sm" class:opacity-50={saver}>
							<label for={rs.key} class="text-xs">Reasoning</label>
							<select id={rs.key} class="input-sticker px-2 py-1 text-sm" disabled={rs.read_only || saver}
								value={reasoning[rs.key] ?? rs.value ?? ''} onchange={(e) => (reasoning[rs.key] = e.currentTarget.value)}>
								{#each reasoningLevels as l (l)}<option value={l}>{l === 'default' ? "the model's default" : l}</option>{/each}
							</select>
							{#if !rs.read_only}
								<button class="btn-sticker bg-card px-2 py-0.5 text-xs text-ink" disabled={saver || !reasoning[rs.key] || reasoning[rs.key] === rs.value}
									onclick={() => saveAI({ [rs.key]: reasoning[rs.key] }, `${c.label} reasoning saved`)}>Save</button>
							{/if}
							<span class="text-xs text-muted">Reasoning tokens are billed as output.</span>
						</div>
					{/if}
				{/if}
			{/each}

			{#if scopeSetting}
				<fieldset class="mt-6 text-sm" disabled={scopeSetting.read_only}>
					<legend class="font-medium">Review reads</legend>
					<label class="mt-1 flex items-center gap-2"><input type="radio" name="scope" checked={(scopeSetting.value || 'flagged') === 'flagged'}
						onchange={() => saveAI({ ai_subtitle_review_scope: 'flagged' }, 'Review scope saved')} /> Flagged lines and 1 in 20 <span class="text-xs text-muted">(cheaper)</span></label>
					<label class="mt-1 flex items-center gap-2"><input type="radio" name="scope" checked={scopeSetting.value === 'all'}
						onchange={() => saveAI({ ai_subtitle_review_scope: 'all' }, 'Review scope saved')} /> Every line</label>
				</fieldset>
			{/if}

			{#if checksMinSetting}
				<h3 class="mt-6 font-semibold">Find subtitles: AI checks score</h3>
				<div class="mt-1 flex flex-wrap items-center gap-2 text-sm">
					<label for="checks-min">Write to Plex without a review from a score of</label>
					<input id="checks-min" type="number" min="70" max="100" bind:value={checksMin} disabled={checksMinSetting.read_only}
						class="w-20 input-sticker px-2 py-1 text-sm" />
					{#if !checksMinSetting.read_only}
						<button class="btn-sticker bg-card px-2 py-0.5 text-xs text-ink"
							disabled={String(checksMin) === (checksMinSetting.value || '85') || +checksMin < 70 || +checksMin > 100}
							onclick={() => saveAI({ subtitle_ai_checks_min: String(checksMin) }, 'AI checks score saved')}>Save</button>
					{/if}
				</div>
				<p class="mt-1 text-xs text-muted">Score = sync and the AI's confidence that the lines are the same (70 to 100). Below it, the file waits in Review.</p>
			{/if}

			<p class="mt-6 rounded-xl border-2 border-line/30 p-3 text-sm">
				<b>Not sure which mix?</b>
				<span class="block text-xs text-muted">The translation lab runs up to 4 mixes on the same lines of one episode and compares quality against price, without changing these settings.</span>
				<a href="/settings/lab" class="mt-1 inline-block font-semibold underline">Open the lab →</a>
			</p>
			{#if replacedList.length}
				<div class="mt-3 rounded-xl border-2 border-warn/40 p-3 text-xs">
					<p>OpenRouter no longer lists these models, so a working one is used instead:</p>
					<ul class="mt-1 list-disc pl-5">
						{#each replacedList as r (r.label)}<li>{r.label}: <span class="font-mono">{r.from}</span> → <span class="font-mono">{r.to || 'the model it inherits'}</span></li>{/each}
					</ul>
				</div>
			{:else}
				<p class="mt-3 text-xs text-muted">A model OpenRouter no longer lists is replaced by a working one; this page says which.</p>
			{/if}


			<details class="mt-6 text-sm">
				<summary class="cursor-pointer text-muted">Endpoint</summary>
				<label class="mt-2 block" for="openrouter-url">API root (any OpenAI-compatible gateway works)</label>
				<div class="mt-1 flex flex-wrap gap-2">
					<input id="openrouter-url" bind:value={baseURL} disabled={aiBaseURL?.read_only}
						class="min-w-0 flex-1 input-sticker px-3 py-1.5 font-mono text-sm" />
					{#if !aiBaseURL?.read_only}
						<button class="btn-sticker bg-card text-ink px-3 py-1.5 text-sm" disabled={baseURL === aiBaseURL?.value}
							onclick={() => saveAI({ openrouter_base_url: baseURL || null }, 'Endpoint saved')}>Save</button>
					{/if}
				</div>
			</details>
		{/if}
	</section>

	{#if skipAudioSetting}
		<section class="mt-6 max-w-2xl card-sticker p-5">
			<h2 class="text-lg font-semibold">Subtitle studio</h2>
			<label class="mt-3 flex gap-2 text-sm">
				<input type="checkbox" checked={skipAudioSetting.value === 'on'} disabled={skipAudioSetting.read_only}
					onchange={(e) => save({ subtitle_skip_audio: e.currentTarget.checked ? 'on' : 'off' }, 'Setting saved')} />
				<span><b>Skip videos whose audio is already in the library language</b>
					<span class="block text-xs text-muted">No need to look for subtitles when you can already hear the language. These videos leave the To do list, its counts and Find subtitles. They stay in All tracks, marked skipped. Only videos that would be on the To do list are skipped; a subtitle already in sync stays as it is. A video with several audio tracks counts if one of them is in that language.</span>
					{#if skipAudioSetting.read_only}<span class="block text-xs text-muted">Set by {skipAudioSetting.env}.</span>{/if}</span>
			</label>
		</section>
	{/if}

	<section class="mt-6 max-w-2xl card-sticker p-5">
		<h2 class="text-lg font-semibold">Artwork languages</h2>
		<p class="mt-1 text-sm text-muted">
			The TMDB and fanart.tv images the item page offers, per kind: language codes separated by commas,
			<code>none</code> for images without text. Empty shows every language.
		</p>
		<div class="mt-3 grid grid-cols-[8rem_minmax(0,1fr)] items-center gap-2 text-sm">
			{#each artKinds as k (k.key)}
				<label for={k.key}>{k.label}</label>
				<input id={k.key} class="input-sticker px-3 py-1.5" placeholder="all languages"
					disabled={find(k.key)?.read_only} bind:value={artLangs[k.key]} />
			{/each}
		</div>
		<button class="mt-3 btn-sticker bg-card text-ink px-3 py-1.5 text-sm" onclick={saveArtLangs}>Save</button>
	</section>

	<PlexWebhook />

	<section class="mt-6 max-w-2xl card-sticker p-5">
		<h2 class="text-lg font-semibold">Logging</h2>
		<label class="mt-3 block text-sm" for="log-level">Log level (applied at next restart)</label>
		<div class="mt-1 flex gap-2">
			<select id="log-level" bind:value={logLevel} disabled={logSetting?.read_only}
				class="input-sticker px-3 py-2 text-sm">
				{#each ['debug', 'info', 'warn', 'error'] as lvl (lvl)}
					<option value={lvl}>{lvl}</option>
				{/each}
			</select>
			{#if !logSetting?.read_only}
				<button class="btn-sticker bg-card text-ink px-3 py-1.5 text-sm"
					onclick={() => save({ log_level: logLevel }, 'Log level saved')}>Save</button>
			{/if}
		</div>
	</section>

	{#if saved}
		<p class="mt-4 text-sm text-ok">{saved}.</p>
	{/if}

	<ChecksSettings />
{:else if !error}
	<p class="mt-6 text-muted">Loading…</p>
{/if}
