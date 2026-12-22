<script lang="ts">
	import { page } from '$app/state';
	import { api, usd } from '#lib/api.ts';
	import MediaFiles from '#lib/components/MediaFiles.svelte';
	import PlexWebhook from '#lib/components/PlexWebhook.svelte';
	import ServerList from '#lib/components/ServerList.svelte';
	import ServiceRow, { type Check } from '#lib/components/ServiceRow.svelte';
	import SettingsScreen from '#lib/components/SettingsScreen.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { frame, refreshStatus } from '#lib/frame.svelte.ts';
	import { session } from '#lib/session.svelte.ts';

	let open = $state(page.url.hash.slice(1));
	const server = $derived(session.me?.server);
	let changed = $state(false);

	const balance = $derived(frame.status?.balance);
	async function testOpenSubtitles(): Promise<Check> {
		const r = await api<Check & { logged_in?: boolean; quota?: { allowed: number; remaining: number } | null }>('POST', '/api/opensubtitles/test');
		return { ...r, note: r.logged_in && r.quota ? `It works: ${r.quota.remaining} of ${r.quota.allowed} downloads left today.` : 'The key works. Without a username, few downloads a day are allowed.' };
	}
</script>

{#snippet out(href: string, label: string)}<a class="text-link underline underline-offset-2" {href} target="_blank" rel="noopener">{label}</a>{/snippet}

<SettingsScreen title="Connections">
	<p class="mb-3 text-sm text-muted">Keys are stored on this server and never shown again.</p>
	<div class="panel divide-y divide-line overflow-hidden">
		<div id="plex" class="px-4 py-3 {open === 'plex' ? 'bg-select' : ''}">
			<div class="flex flex-wrap items-center gap-x-4 gap-y-2">
				<div class="min-w-0 flex-1 basis-28"><b class="font-semibold">Plex</b><p class="text-sm text-muted">{server ? `Server “${server.name}”, version ${server.version.split('-')[0]}` : 'No server chosen'}</p></div>
				{#if server}<StatusChip tone="ok" label="In use" />{/if}
				<button type="button" class="btn" aria-expanded={open === 'plex'} onclick={() => (open = open === 'plex' ? '' : 'plex')}>{open === 'plex' ? 'Close' : 'Change server'}</button>
			</div>
			{#if changed}<p class="mt-2 text-sm" role="status">The server is changed. <a href="/" class="text-link underline underline-offset-2">Scan its libraries</a>: until then the lists show the former one.</p>{/if}
			{#if open === 'plex'}<div class="mt-3"><ServerList current={server?.id} onchosen={() => ((open = ''), (changed = true))} /></div>{/if}
		</div>
		<ServiceRow id="tmdb" name="TMDB" about="Links items, supplies artwork and text" bind:open fields={[{ key: 'tmdb_token', label: 'API Read Access Token' }]}
			test={(token) => api('POST', '/api/tmdb/test', token ? { token } : {})}>
			{#snippet help()}Copy the long “API Read Access Token” from {@render out('https://www.themoviedb.org/settings/api', 'themoviedb.org, Settings, API')}. It is free.{/snippet}
		</ServiceRow>
		<ServiceRow id="fanart" name="fanart.tv" about="A second source of logos" bind:open fields={[{ key: 'fanart_api_key', label: 'API key' }, { key: 'fanart_client_key', label: 'Personal key (optional)', optional: true }]}
			test={(api_key) => api('POST', '/api/fanart/test', api_key ? { api_key } : {})}>
			{#snippet help()}Get a free project key from {@render out('https://fanart.tv/get-an-api-key/', 'fanart.tv')}. With a personal key, new artwork reaches you after about 2 days instead of 7. The next scan looks for logos, for items without one.{/snippet}
		</ServiceRow>
		<ServiceRow id="opensubtitles" name="OpenSubtitles.com" about="Finds subtitles when Plex has none" bind:open tests={false} fields={[{ key: 'opensubtitles_api_key', label: 'API key' }, { key: 'opensubtitles_username', label: 'Username', optional: true }, { key: 'opensubtitles_password', label: 'Password', optional: true }]}
			test={testOpenSubtitles}>
			{#snippet help()}Create an “API consumer” on {@render out('https://www.opensubtitles.com/en/consumers', 'opensubtitles.com')}. With your username and password, downloads count on your own daily allowance, which is larger.{/snippet}
		</ServiceRow>
		<ServiceRow id="openrouter" name="OpenRouter" about="Pays for every AI action, on your click only" bind:open onsaved={refreshStatus} good={typeof balance === 'number' ? `${usd(balance)} left` : 'Connected'}
			fields={[{ key: 'openrouter_api_key', label: 'API key' }, { key: 'openrouter_base_url', label: 'Address of the service', plain: true, optional: true, restore: "Use OpenRouter's" }]}
			test={(api_key) => api('POST', '/api/ai/test', api_key ? { api_key } : {})}>
			{#snippet help()}Create a key on {@render out('https://openrouter.ai/settings/keys', 'openrouter.ai')}. AI is optional: it writes missing texts, makes logos and translates subtitles, and each use is billed to your account there. Scans never use it. It is sent only what the task needs: titles, texts, the image or the subtitle.{/snippet}
		</ServiceRow>
		<MediaFiles bind:open />
	</div>
	<PlexWebhook />
</SettingsScreen>
