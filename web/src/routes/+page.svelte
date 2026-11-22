<script lang="ts">
	import Libraries from '#lib/components/Libraries.svelte';
	import { session } from '#lib/session.svelte.ts';

	const server = $derived(session.me?.server);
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

<Libraries />
