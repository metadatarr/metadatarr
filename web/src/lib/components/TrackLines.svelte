<script lang="ts">
	import { api, type Cue } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import { clock } from '#lib/review.ts';

	// The lines of a subtitle in Plex, to read them.
	let { itemKey, stream, title, onclose }: { itemKey: string; stream: number; title: string; onclose: () => void } = $props();

	let cues = $state.raw<Cue[] | null>(null);
	let error = $state('');
	let find = $state('');
	$effect(() => {
		api<{ cues: Cue[] }>('GET', `/api/items/${itemKey}/subtitles/streams/${stream}`).then((r) => (cues = r.cues)).catch((e) => (error = (e as Error).message));
	});
	const plain = (t: string) => t.replace(/<[^>]+>|\{\\[^}]*\}/g, '');
	const shown = $derived((cues ?? []).filter((c) => c.text.toLowerCase().includes(find.trim().toLowerCase())));
</script>

<Dialog {title} {onclose}>
	{#if error}<p class="text-danger" role="alert">{error}</p>
	{:else if !cues}<p class="text-muted" role="status">Reading it from Plex…</p>
	{:else}
		<input type="search" class="field w-full" placeholder="Find a line" aria-label="Find a line" bind:value={find} />
		<ol class="mt-2 divide-y divide-line">
			{#each shown as c, i (i)}<li class="flex gap-4 py-2 [contain-intrinsic-size:auto_40px] [content-visibility:auto]"><span class="font-mono text-sm text-muted">{clock(c.start)}</span><span class="whitespace-pre-line">{plain(c.text)}</span></li>
			{:else}<li class="py-2 text-muted">No line says that.</li>{/each}
		</ol>
	{/if}
</Dialog>
