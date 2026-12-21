<script lang="ts">
	import SettingRow from '#lib/components/SettingRow.svelte';
	import SettingsScreen from '#lib/components/SettingsScreen.svelte';
	import { frame, setTheme } from '#lib/frame.svelte.ts';
	import { logout, session } from '#lib/session.svelte.ts';
	import { settings } from '#lib/settings.svelte.ts';

	const levels = [['error', 'Errors only'], ['warn', 'Errors and warnings'], ['info', 'Usual'], ['debug', 'Everything, to find a problem']];
</script>

<SettingsScreen title="Account and system">
	<section class="panel divide-y divide-line" aria-label="Account and system">
		<SettingRow id="account" label={session.me?.user ? `Signed in with Plex as ${session.me.user.username}` : 'Signed in with Plex'}>
			{#snippet children()}<button type="button" class="btn" onclick={logout}>Sign out</button>{/snippet}
		</SettingRow>
		<SettingRow id="theme" label="Theme">
			{#snippet help()}In this browser only.{/snippet}
			{#snippet children()}<select class="field" aria-label="Theme" value={frame.dark ? 'dark' : 'light'} onchange={(e) => setTheme(e.currentTarget.value === 'dark' ? 'dark' : 'light')}><option value="dark">Dark</option><option value="light">Light</option></select>{/snippet}
		</SettingRow>
		<SettingRow id="version" label="Metadatarr {frame.version ?? ''}">
			{#snippet help()}Free and open source.{/snippet}
			{#snippet children()}
				{#if frame.openNotes}<button type="button" class="btn" onclick={frame.openNotes}>What's new</button>{/if}
				<a class="btn" href="https://github.com/metadatarr/metadatarr" target="_blank" rel="noopener">GitHub ↗</a>
			{/snippet}
		</SettingRow>
		<SettingRow label="Log level" st={settings.get('log_level')}>
			{#snippet help()}What the server's log keeps. Used from the next restart.{/snippet}
			{#snippet children(save, off)}<select class="field" aria-label="Log level" value={settings.get('log_level')?.value ?? 'info'} disabled={off} onchange={(e) => save({ log_level: e.currentTarget.value })}>{#each levels as [v, l] (v)}<option value={v}>{l}</option>{/each}</select>{/snippet}
		</SettingRow>
	</section>
</SettingsScreen>
