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
	<section class="panel mt-6 p-4" aria-labelledby="library-languages">
		<h2 id="library-languages" class="text-lg">Language of each library</h2>
		<p class="mt-1 text-sm text-muted">The language texts, images and subtitles are checked in. A code such as fr, en or de.</p>
		<ul class="mt-3 divide-y divide-line">
			{#each libraries as l (l.key)}
				<li class="flex flex-wrap items-center gap-2 py-2">
					<span class="min-w-32 flex-1"><b class="font-semibold">{l.title}</b> <span class="text-muted">{l.effective_language ? langName(l.effective_language) : 'No language'}{l.target_language ? '' : ', from Plex'}</span></span>
					<input class="field w-20" aria-label="Language of {l.title}" placeholder={l.effective_language} bind:value={input[l.key]} />
					<button type="button" class="btn" disabled={busy === l.key || !input[l.key]?.trim() || input[l.key].trim() === l.target_language} onclick={() => save(l, input[l.key].trim())}>{busy === l.key ? 'Checking…' : 'Save'}</button>
					{#if l.target_language}<button type="button" class="btn" disabled={busy === l.key} onclick={() => save(l, '')}>Use Plex's</button>{/if}
				</li>
			{/each}
		</ul>
		{#if error}<p class="mt-2 text-sm text-danger" role="alert">{error}</p>{/if}
	</section>
{/if}
