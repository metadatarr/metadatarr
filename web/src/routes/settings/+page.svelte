<script lang="ts">
	import { api, usd, type AIPreset, type CheckView } from '#lib/api.ts';
	import Icon from '#lib/components/Icon.svelte';
	import SettingsScreen from '#lib/components/SettingsScreen.svelte';
	import { frame } from '#lib/frame.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { sections, settings } from '#lib/settings.svelte.ts';

	let preset = $state('');
	let checks = $state(0);
	api<{ presets: AIPreset[] }>('GET', '/api/ai/presets').then((r) => (preset = r.presets.find((p) => p.is_default)?.name ?? '')).catch(() => {});
	api<{ checks: CheckView[] }>('GET', '/api/checks').then((r) => (checks = r.checks.filter((c) => c.enabled).length)).catch(() => {});

	const isSet = (key: string) => !!settings.get(key)?.is_set;
	const balance = $derived(frame.status?.balance);
	const about = $derived<Record<string, string>>({
		'/settings/connections': `${1 + ['tmdb_token', 'fanart_api_key', 'opensubtitles_api_key', 'openrouter_api_key'].filter(isSet).length} of 5 set up`,
		'/settings/ai': !isSet('openrouter_api_key') ? 'Not set up' : [preset && `${preset} preset`, typeof balance === 'number' && `${usd(balance)} left`].filter(Boolean).join(' · '),
		'/settings/subtitles': `Written to Plex from a score of ${settings.get('subtitle_ai_checks_min')?.value || 85}`,
		'/settings/checks': checks ? `${checks} checks on` : '',
		'/settings/system': `${session.me?.user ? `Signed in as ${session.me.user.username} · ` : ''}${frame.dark ? 'dark' : 'light'} theme`
	});
</script>

<SettingsScreen title="Settings" root>
	<ul class="divide-y divide-line border-b border-line">
		{#each sections as s (s.href)}
			<li><a href={s.href} class="flex min-h-14 items-center gap-3 px-4 py-2.5 hover:bg-subtle"><span class="min-w-0 flex-1"><b class="font-semibold">{s.label}</b><span class="block text-sm text-muted">{about[s.href] || s.about}</span></span><Icon name="right" class="text-muted" /></a></li>
		{/each}
	</ul>
	{#if frame.version}<p class="px-4 py-3 text-sm text-muted">Version {frame.version}</p>{/if}
</SettingsScreen>
