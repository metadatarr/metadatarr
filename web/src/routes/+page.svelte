<script lang="ts">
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

<h1 class="text-3xl font-bold">Plex metadata audit</h1>
<p class="mt-3 text-slate-400">
	Link your media to TMDB and find what's missing: logos, posters, languages and more.
</p>

{#if server}
	<div class="mt-8 rounded-lg border border-slate-800 p-4 text-sm">
		<span class="text-emerald-400">●</span> Connected to
		<span class="font-semibold">{server.name}</span>
		<span class="text-slate-400">(Plex {server.version})</span>
		<div class="mt-1 text-xs text-slate-500">{server.url}</div>
	</div>
{/if}

{#if missing > 0}
	<a href="/logos" class="mt-4 block rounded-lg border border-amber-700/50 bg-amber-500/5 p-4 hover:bg-amber-500/10">
		<div class="font-semibold">{missing} item{missing === 1 ? '' : 's'} without a logo</div>
		<div class="mt-1 text-sm text-slate-300">
			{fixable} can be fixed from TMDB ({logos?.in_language} in your language) →
		</div>
	</a>
{/if}

<Libraries onscanned={loadLogos} />
