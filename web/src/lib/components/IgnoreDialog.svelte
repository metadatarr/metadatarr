<script lang="ts">
	import { api } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';

	// "No subtitle needed…" (#195): asks first, then ignores the shows and films
	// for subtitles. Nothing is written to Plex; it can be undone.
	let { keys, title, shows, movies, ondone, onclose }: {
		keys: string[]; // rating keys of the rows (an episode stands for its show)
		title: string; // the one title, or "" for several
		shows: number;
		movies: number;
		ondone: () => void;
		onclose: () => void;
	} = $props();

	let busy = $state(false);
	let error = $state('');

	const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`;
	const what = $derived([shows ? plural(shows, 'show') : '', movies ? plural(movies, 'film') : ''].filter(Boolean).join(' and '));

	const one = $derived(shows + movies === 1);

	async function ignore() {
		busy = true;
		error = '';
		try {
			await api('POST', '/api/subtitles/ignore', { keys, ignore: true });
			ondone();
			onclose();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
</script>

<Dialog title="No subtitle needed for {title || what}?" {onclose}>
	<ul class="list-disc space-y-1 pl-5">
		<li>{one ? 'It leaves' : 'They leave'} Subtitles to fix and its count{shows ? ', with every episode' : ''}.</li>
		{#if shows}<li>New episodes Plex adds later are left out too.</li>{/if}
		<li>Searches, translations and AI checks skip {one ? 'it' : 'them'}.</li>
		<li>Nothing is written to Plex, and {one ? 'its' : 'their'} subtitles stay as they are.</li>
	</ul>
	<p class="mt-3 text-muted">To undo it later, filter the Library on the state “Not needed”.</p>
	{#if error}<p class="mt-3 text-danger" role="alert">{error}</p>{/if}
	{#snippet foot()}
		<button type="button" class="btn" onclick={onclose}>Cancel</button>
		<button type="button" class="btn btn-main" disabled={busy} onclick={ignore}>{busy ? 'Saving…' : 'No subtitle needed'}</button>
	{/snippet}
</Dialog>
