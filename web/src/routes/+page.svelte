<script lang="ts">
	type VersionInfo = { version: string; commit: string; date: string };

	let info = $state<VersionInfo | null>(null);
	let error = $state<string | null>(null);

	$effect(() => {
		fetch('/api/version')
			.then((r) => (r.ok ? r.json() : Promise.reject(new Error(`HTTP ${r.status}`))))
			.then((v: VersionInfo) => (info = v))
			.catch((e: Error) => (error = e.message));
	});
</script>

<h1 class="text-3xl font-bold">Plex metadata audit</h1>
<p class="mt-3 text-slate-400">
	Connect your Plex server, link your media to TMDB, and find what's missing:
	logos, posters, languages and more.
</p>

<div class="mt-8 rounded-lg border border-slate-800 p-4 text-sm">
	{#if info}
		<span class="text-emerald-400">●</span> Backend online — version
		<code class="text-slate-300">{info.version}</code>
	{:else if error}
		<span class="text-rose-400">●</span> Backend unreachable ({error})
	{:else}
		Checking backend…
	{/if}
</div>
