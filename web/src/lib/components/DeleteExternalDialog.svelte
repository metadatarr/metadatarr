<script lang="ts">
	import { api } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import { langName } from '#lib/flags.ts';

	// "Delete external subtitles…" (#115, storyboard 03b): counts first (a dry run,
	// read-only), then deletes the external tracks from Plex after the red button.
	// Subtitles inside the video files are never touched.
	type Result = { tracks: number; items: number; deleted: number; failed: { key: string; error: string }[] };

	let { keys, lang, unit = 'item', ondone, onclose }: {
		keys: string[];
		lang: string;
		unit?: string;
		ondone?: () => void;
		onclose: () => void;
	} = $props();


	let counts = $state<{ one: Result; all: Result } | null>(null);
	let every = $state(false);
	let busy = $state(false);
	let error = $state('');
	let done = $state<Result | null>(null);
	const name = $derived(langName(lang));
	const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`;

	async function count() {
		try {
			const [one, all] = await Promise.all([
				api<Result>('POST', '/api/subtitles/delete-external', { keys, lang, dry_run: true }),
				api<Result>('POST', '/api/subtitles/delete-external', { keys, lang: '', dry_run: true })
			]);
			counts = { one, all };
		} catch (e) {
			error = (e as Error).message;
		}
	}
	count();
	const chosen = $derived(counts ? (every ? counts.all : counts.one) : null);

	async function remove() {
		busy = true;
		error = '';
		try {
			done = await api<Result>('POST', '/api/subtitles/delete-external', { keys, lang: every ? '' : lang });
			ondone?.();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
</script>

<Dialog title={done ? 'External subtitles deleted' : 'Delete external subtitles?'} {onclose}>
	{#if done}
		<p>{plural(done.deleted, 'track')} deleted from Plex.</p>
		{#if done.failed.length}
			<p class="mt-2 text-danger" role="alert">Not deleted:</p>
			<ul class="list-disc pl-5 text-sm text-muted">{#each done.failed as f (f.key)}<li>{f.error}</li>{/each}</ul>
		{/if}
	{:else}
		{#if !counts && !error}<p class="text-muted" role="status">Counting the external tracks…</p>
		{:else if counts && chosen}
			<p>It removes {plural(chosen.tracks, 'external' + (every ? '' : ` ${name}`) + ' track')} from {chosen.items} of {plural(keys.length, unit)} in Plex. Subtitles inside the video files are never touched.</p>
			<fieldset class="mt-3"><legend class="sr-only">Which languages</legend>
				<label class="flex min-h-10 items-center gap-3 max-md:min-h-11"><input type="radio" name="del-lang" class="size-4" value={false} bind:group={every} />{name} only ({plural(counts.one.tracks, 'track')})</label>
				<label class="flex min-h-10 items-center gap-3 max-md:min-h-11"><input type="radio" name="del-lang" class="size-4" value={true} bind:group={every} />Every language ({plural(counts.all.tracks, 'track')})</label></fieldset>
			<p class="mt-2 text-muted">This cannot be undone. It needs “Allow media deletion” in Plex.</p>
			{#each counts.one.failed as f (f.key)}<p class="text-sm text-muted">Left out: {f.error}</p>{/each}
		{/if}
		{#if error}<p class="mt-3 text-danger" role="alert">{error}</p>{/if}
	{/if}
	{#snippet foot()}
		{#if done}<button type="button" class="btn btn-main" onclick={onclose}>Done</button>
		{:else}<button type="button" class="btn" onclick={onclose}>Cancel</button>
			<button type="button" class="btn btn-danger" disabled={busy || !chosen?.tracks} onclick={remove}>{busy ? 'Deleting…' : `Delete ${plural(chosen?.tracks ?? 0, 'track')}`}</button>{/if}
	{/snippet}
</Dialog>
