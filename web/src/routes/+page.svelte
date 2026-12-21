<script lang="ts">
	import Screen from '#lib/components/Screen.svelte';
	import { api, type ListItem, type LogoBucket } from '#lib/api.ts';
	import Libraries from '#lib/components/Libraries.svelte';
	import { session } from '#lib/session.svelte.ts';

	const server = $derived(session.me?.server);

	let logos = $state<LogoBucket[]>([]);
	const missing = $derived(logos.length);
	const inLanguage = $derived(logos.filter((l) => l === 'in_language').length);
	const fixable = $derived(inLanguage + logos.filter((l) => l === 'other_language').length);

	function loadLogos() {
		api<{ items: ListItem[] }>('GET', '/api/items')
			.then((r) => (logos = r.items.flatMap((it) => it.logo ?? [])))
			.catch(() => (logos = []));
	}
</script>

<svelte:head><title>Overview · Metadatarr</title></svelte:head>

<Screen title="Overview" sub={server ? `Plex · ${server.name}` : ''}>
{#if missing > 0}
	<a href="/library?view=logos" class="mt-4 block card-sticker bg-sun p-4 text-on-fill hover:brightness-105">
		<div class="font-semibold">{missing} item{missing === 1 ? '' : 's'} without a logo</div>
		<div class="mt-1 text-sm">
			{fixable} can be fixed from TMDB ({inLanguage} in your language) →
		</div>
	</a>
{/if}

<Libraries onscanned={loadLogos} />
</Screen>
