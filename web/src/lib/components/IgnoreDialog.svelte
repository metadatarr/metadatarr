<script lang="ts">
	import { api } from '#lib/api.ts';

	// "Ignore…" (#195, storyboard 15a/15d): asks first, then ignores the shows and
	// movies for subtitles. Nothing is written to Plex; it can be undone.
	let { keys, title, shows, movies, episodes, ondone, onclose }: {
		keys: string[]; // rating keys of the rows (an episode stands for its show)
		title: string; // the one title, or "" for several
		shows: number;
		movies: number;
		episodes: number; // episodes of the shows, as listed
		ondone: () => void;
		onclose: () => void;
	} = $props();

	let dialog = $state<HTMLDialogElement>();
	$effect(() => dialog?.showModal());
	let busy = $state(false);
	let error = $state<string | null>(null);

	const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`;
	const what = $derived([shows ? plural(shows, 'show') : '', movies ? plural(movies, 'movie') : ''].filter(Boolean).join(' and '));

	async function ignore() {
		busy = true;
		error = null;
		try {
			await api('POST', '/api/subtitles/ignore', { keys, ignore: true });
			dialog?.close();
			ondone();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
	function close() {
		dialog?.close();
		onclose();
	}
</script>

<!-- A centered card on a computer, a bottom sheet on a phone. -->
<dialog bind:this={dialog} onclose={onclose} aria-labelledby="ignore-title"
	class="card-sticker mx-auto mt-auto mb-0 w-full max-w-none rounded-b-none p-5 text-ink backdrop:bg-night/60 sm:m-auto sm:w-[min(34rem,94vw)] sm:rounded-b-[inherit] sm:p-6">
	<h2 id="ignore-title" class="text-2xl font-semibold">Ignore {title || what}?</h2>
	<ul class="mt-3 list-disc space-y-1 pl-5">
		<li>
			{#if shows}{shows === 1 && !movies ? 'Its' : 'Their'} {#if episodes}<b>{plural(episodes, 'episode')}</b>{:else}episodes{/if}{#if movies} and the {plural(movies, 'movie')}{/if} leave
			{:else}{movies === 1 ? 'It leaves' : 'They leave'}{/if} Needs attention and the counts.
		</li>
		{#if shows}<li>New episodes Plex adds later are ignored too.</li>{/if}
		<li>Find subtitles, AI translation and AI checks leave {shows + movies === 1 ? 'it' : 'them'} out.</li>
		<li>Nothing is written to Plex, and {shows + movies === 1 ? 'its' : 'their'} subtitles stay as they are.</li>
	</ul>
	<p class="mt-3 text-sm text-muted">You'll find {shows + movies === 1 ? 'it' : 'them'} under the <b>Ignored</b> filter, with Stop ignoring.</p>
	{#if error}<p class="mt-3 text-sm text-danger" role="alert">{error}</p>{/if}
	<div class="mt-4 flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
		<button type="button" class="btn-sticker bg-card px-4 py-2 text-ink sm:py-1.5" onclick={close}>Cancel</button>
		<button type="button" class="btn-sticker px-4 py-2 font-semibold sm:py-1.5" disabled={busy} onclick={ignore}>{busy ? 'Ignoring…' : `Ignore ${what}`}</button>
	</div>
</dialog>
