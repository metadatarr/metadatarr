<script lang="ts">
	import { api, type Library } from '#lib/api.ts';
	import { langName } from '#lib/flags.ts';

	// The language each library's checks use: Plex's, or the one chosen here.
	let libraries = $state<Library[]>([]);
	let input = $state<Record<string, string>>({});
	let error = $state('');
	let busy = $state('');

	function show(r: { libraries: Library[] }) {
		libraries = r.libraries;
		input = Object.fromEntries(libraries.map((l) => [l.key, l.target_language]));
	}
	api<{ libraries: Library[] }>('GET', '/api/libraries').then(show).catch((e) => (error = e.message));

	async function save(l: Library, language: string) {
		busy = l.key;
		error = '';
		try {
			show(await api('PUT', `/api/libraries/${l.key}/target-language`, { language }));
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
</script>

{#if libraries.length || error}
	<section id="languages" class="panel divide-y divide-line" aria-labelledby="library-languages">
		<div class="px-4 py-2.5"><h2 id="library-languages" class="text-base">Language of each library</h2>
			<p class="text-sm text-muted">The language its texts, images and subtitles should be in. A code such as fr, en or de.</p></div>
		{#each libraries as l (l.key)}
			<div class="flex flex-wrap items-center gap-2 px-4 py-3">
				<span class="min-w-32 flex-1"><b class="font-semibold">{l.title}</b> <span class="text-sm text-muted">{l.effective_language ? langName(l.effective_language) : 'No language'}{l.target_language ? '' : ', from Plex'}</span></span>
				{#if l.target_language}<button type="button" class="text-sm text-link underline underline-offset-2" disabled={busy === l.key} onclick={() => save(l, '')}>Use Plex's</button>{/if}
				<input class="field w-20" aria-label="Language of {l.title}" placeholder={l.effective_language} bind:value={input[l.key]} />
				<button type="button" class="btn" disabled={busy === l.key || !input[l.key]?.trim() || input[l.key].trim() === l.target_language} onclick={() => save(l, input[l.key].trim())}>{busy === l.key ? 'Checking…' : 'Save'}</button>
			</div>
		{/each}
		{#if error}<p class="px-4 py-2.5 text-sm text-danger" role="alert">{error}</p>{/if}
	</section>
{/if}
