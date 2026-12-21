<script lang="ts">
	import Dialog from '#lib/components/Dialog.svelte';
	import type { PlexWrite } from '#lib/plexWrite.svelte.ts';

	// The confirmation of a change to Plex, on the page (the browser can silence its own, #75).
	let { plex }: { plex: PlexWrite } = $props();
	const ask = $derived(plex.asked);
</script>

{#if ask}
	<Dialog title={ask.title} width="md:w-[28rem]" onclose={() => ask.answer(false)}>
		<p>{ask.text ?? ''} This changes Plex. Plex keeps it, even after it refreshes its metadata.</p>
		{#snippet foot()}
			<button type="button" class="btn" onclick={() => ask.answer(false)}>Cancel</button>
			<button type="button" class="btn btn-main" onclick={() => ask.answer(true)}>{ask.action}</button>
		{/snippet}
	</Dialog>
{/if}
