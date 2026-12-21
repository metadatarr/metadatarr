<script lang="ts">
	import { loadChecksMin } from '#lib/checksMin.svelte.ts';
	import SettingRow from '#lib/components/SettingRow.svelte';
	import SettingsScreen from '#lib/components/SettingsScreen.svelte';
	import { settings } from '#lib/settings.svelte.ts';

	const links = [
		{ label: 'Where subtitles are searched', about: 'In Plex first, then on OpenSubtitles.com when it is set up.', href: '/settings/connections#opensubtitles', open: 'Open Connections' },
		{ label: 'How AI translates', about: 'The models and the care taken, for every show or for one.', href: '/settings/presets', open: 'Open the presets' },
		{ label: 'The language wanted', about: 'Follows the language of each library.', href: '/settings/checks#languages', open: 'Open the languages' }
	];
</script>

{#snippet number(key: string, label: string, min: number, max: number, save: (c: Record<string, string>) => void, off: boolean)}
	<input type="number" {min} {max} class="field w-20" aria-label={label} value={settings.get(key)?.value} disabled={off} onchange={(e) => save({ [key]: e.currentTarget.value })} />
{/snippet}

<SettingsScreen title="Subtitles">
	<section class="panel divide-y divide-line" aria-label="Subtitles">
		<SettingRow label="Write to Plex for me from a score of" st={settings.get('subtitle_ai_checks_min')} onsaved={() => loadChecksMin(true)}>
			{#snippet help()}70 to 100. The score says how well a subtitle fits: its timing, and how sure AI is that the lines are the same. Under it, the file waits for you in Review. It only counts when you chose to have good ones written.{/snippet}
			{#snippet children(save, off)}{@render number('subtitle_ai_checks_min', 'Score to write to Plex', 70, 100, save, off)}{/snippet}
		</SettingRow>
		<SettingRow label="Skip videos whose audio is already in your language" st={settings.get('subtitle_skip_audio')}>
			{#snippet help()}They show as Not needed, and searches leave them out. One audio track in the language is enough. A subtitle that is already in sync stays as it is.{/snippet}
			{#snippet children(save, off)}<select class="field" aria-label="Skip videos whose audio is already in your language" value={settings.get('subtitle_skip_audio')?.value} disabled={off} onchange={(e) => save({ subtitle_skip_audio: e.currentTarget.value })}><option value="on">Skip them</option><option value="off">Look for subtitles anyway</option></select>{/snippet}
		</SettingRow>
		<SettingRow label="In sync from a timing score of" st={settings.get('subtitle_sync_threshold')}>
			{#snippet help()}0 to 100. Under it, a subtitle shows as Out of sync.{/snippet}
			{#snippet children(save, off)}{@render number('subtitle_sync_threshold', 'In sync from', 0, 100, save, off)}{/snippet}
		</SettingRow>
		<SettingRow label="Languages the timing comes from" st={settings.get('subtitle_reference_langs')}>
			{#snippet help()}A subtitle is compared with, and translated from, the video's own subtitle in one of these languages. The first one found is used. Codes such as en,es.{/snippet}
			{#snippet children(save, off)}<input class="field w-32" aria-label="Languages the timing comes from" value={settings.get('subtitle_reference_langs')?.value} disabled={off} onchange={(e) => save({ subtitle_reference_langs: e.currentTarget.value.trim() || null })} />{/snippet}
		</SettingRow>
	</section>
	<section class="panel mt-4 divide-y divide-line" aria-label="Set elsewhere">
		{#each links as l (l.href)}
			<div class="flex flex-wrap items-center gap-x-6 gap-y-2 px-4 py-3"><div class="min-w-0 flex-1 basis-60"><b class="font-semibold">{l.label}</b><p class="text-sm text-muted">{l.about}</p></div><a href={l.href} class="btn">{l.open}</a></div>
		{/each}
	</section>
</SettingsScreen>
