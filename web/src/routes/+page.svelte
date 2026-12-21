<script lang="ts">
	import Screen from '#lib/components/Screen.svelte';
	import { api, type LogoReport } from '#lib/api.ts';
	import Libraries from '#lib/components/Libraries.svelte';
	import { session } from '#lib/session.svelte.ts';

	const server = $derived(session.me?.server);

	let logos = $state<LogoReport['counts'] | null>(null);
	const missing = $derived(
		logos ? logos.in_language + logos.other_language + logos.none_on_tmdb + logos.not_linked : 0
	);
	const fixable = $derived(logos ? logos.in_language + logos.other_language : 0);

	function loadLogos() {
		api<LogoReport>('GET', '/api/logos?limit=1')
			.then((r) => (logos = r.counts))
			.catch(() => (logos = null));
	}
</script>

<svelte:head><title>Overview · Metadatarr</title></svelte:head>

<Screen title="Overview" sub={server ? `Plex · ${server.name}` : ''}>
{#if missing > 0}
	<a href="/logos" class="mt-4 block card-sticker bg-sun p-4 text-on-fill hover:brightness-105">
		<div class="font-semibold">{missing} item{missing === 1 ? '' : 's'} without a logo</div>
		<div class="mt-1 text-sm">
			{fixable} can be fixed from TMDB ({logos?.in_language} in your language) →
		</div>
	</a>
{/if}

<Libraries onscanned={loadLogos} />
</Screen>
