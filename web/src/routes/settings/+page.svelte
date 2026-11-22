<script lang="ts">
	import { api, type Setting } from '#lib/api.ts';
	import ChecksSettings from '#lib/components/ChecksSettings.svelte';

	let settings = $state<Setting[] | null>(null);
	let error = $state<string | null>(null);
	let saved = $state<string | null>(null);

	let token = $state('');
	let logLevel = $state('info');
	let testing = $state(false);
	let testResult = $state<{ ok: boolean; error?: string } | null>(null);

	const tokenSetting = $derived(settings?.find((s) => s.key === 'tmdb_token'));
	const logSetting = $derived(settings?.find((s) => s.key === 'log_level'));

	async function load() {
		try {
			settings = (await api<{ settings: Setting[] }>('GET', '/api/settings')).settings;
			logLevel = settings.find((s) => s.key === 'log_level')?.value ?? 'info';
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
