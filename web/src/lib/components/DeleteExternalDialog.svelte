<script lang="ts">
	import { api } from '#lib/api.ts';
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

	let dialog = $state<HTMLDialogElement>();
	$effect(() => dialog?.showModal());

	let counts = $state<{ one: Result; all: Result } | null>(null);
	let every = $state(false);
	let busy = $state(false);
	let error = $state<string | null>(null);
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
		error = null;
		try {
			done = await api<Result>('POST', '/api/subtitles/delete-external', { keys, lang: every ? '' : lang });
			ondone?.();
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

<dialog bind:this={dialog} onclose={onclose} class="m-auto w-[min(32rem,94vw)] card-sticker p-6 text-ink backdrop:bg-night/60" aria-labelledby="delete-ext-title">
	<h2 id="delete-ext-title" class="text-2xl font-semibold">{done ? 'External subtitles deleted' : 'Delete external subtitles?'}</h2>
	{#if done}
		<p class="mt-2">{plural(done.deleted, 'track')} deleted from Plex.</p>
		{#if done.failed.length}
			<p class="mt-2 text-sm text-danger" role="alert">Not deleted:</p>
			<ul class="list-disc pl-4 text-sm text-muted">{#each done.failed as f (f.key)}<li>{f.error}</li>{/each}</ul>
		{/if}
		<div class="mt-4 flex justify-end"><button type="button" class="btn-sticker px-4 py-1.5 font-semibold" onclick={close}>Done</button></div>
	{:else}
		{#if !counts && !error}
			<p class="mt-2 text-muted">Counting the external tracks…</p>
		{:else if counts && chosen}
			<p class="mt-2">Removes {plural(chosen.tracks, 'external' + (every ? '' : ` ${name}`) + ' track')} from {chosen.items} of the
				{plural(keys.length, unit)} in Plex. Subtitles inside the video files are never touched.</p>
			<div role="radiogroup" aria-label="Which languages" class="mt-3 flex flex-col gap-2">
				<label class="flex cursor-pointer items-center gap-2 rounded-xl border-2 border-line p-2 {!every ? 'bg-sun/30' : 'bg-card'}">
					<input type="radio" name="del-lang" value={false} bind:group={every} /> {name} only ({plural(counts.one.tracks, 'track')})</label>
				<label class="flex cursor-pointer items-center gap-2 rounded-xl border-2 border-line p-2 {every ? 'bg-sun/30' : 'bg-card'}">
					<input type="radio" name="del-lang" value={true} bind:group={every} /> Every language ({plural(counts.all.tracks, 'track')})</label>
			</div>
			<p class="mt-3 text-sm text-muted">This can't be undone from Metadatarr. Deleting needs "Allow media deletion" on in Plex.</p>
			{#each counts.one.failed as f (f.key)}<p class="text-xs text-muted">Left out: {f.error}</p>{/each}
		{/if}
		{#if error}<p class="mt-3 text-sm text-danger" role="alert">{error}</p>{/if}
		<div class="mt-4 flex justify-end gap-2">
			<button type="button" class="btn-sticker bg-card px-4 py-1.5 text-ink" onclick={close}>Cancel</button>
			<button type="button" class="btn-sticker bg-cherry px-4 py-1.5 font-semibold text-on-fill" disabled={busy || !chosen?.tracks}
				onclick={remove}>{busy ? 'Deleting…' : `Delete ${plural(chosen?.tracks ?? 0, 'track')}`}</button>
		</div>
	{/if}
</dialog>
