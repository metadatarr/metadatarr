<script lang="ts">
	import ChecksSettings from '#lib/components/ChecksSettings.svelte';
	import LibraryLanguages from '#lib/components/LibraryLanguages.svelte';
	import SettingRow from '#lib/components/SettingRow.svelte';
	import SettingsScreen from '#lib/components/SettingsScreen.svelte';
	import { settings } from '#lib/settings.svelte.ts';

	const kinds = [
		{ key: 'art_langs_poster', label: 'Posters' },
		{ key: 'art_langs_background', label: 'Backgrounds' },
		{ key: 'art_langs_logo', label: 'Logos' },
		{ key: 'art_langs_square', label: 'Square art' }
	];
	// "FR, en ,none" -> "fr,en,none"
	const tidy = (v: string) => v.split(',').map((l) => l.trim().toLowerCase()).filter(Boolean).join(',') || null;
</script>

<SettingsScreen title="Checks and artwork">
	<LibraryLanguages />
	<section id="artwork" class="panel mt-4 divide-y divide-line" aria-labelledby="artwork-title">
		<div class="px-4 py-2.5"><h2 id="artwork-title" class="text-base">Artwork languages</h2>
			<p class="text-sm text-muted">The images offered for an item. Codes such as fr,en, with none for images without text. Leave it empty for every language.</p></div>
		{#each kinds as k (k.key)}
			<SettingRow label={k.label} st={settings.get(k.key)}>
				{#snippet children(save, off)}<input class="field w-48" aria-label="Languages of {k.label.toLowerCase()}" placeholder="Every language" value={settings.get(k.key)?.value ?? ''} disabled={off} onchange={(e) => save({ [k.key]: tidy(e.currentTarget.value) })} />{/snippet}
			</SettingRow>
		{/each}
	</section>
	<ChecksSettings />
</SettingsScreen>
