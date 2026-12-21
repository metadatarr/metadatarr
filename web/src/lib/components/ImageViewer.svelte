<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon from '#lib/components/Icon.svelte';

	// An image over the whole screen; the arrows go to the ones beside it.
	let { children, many, onstep, onclose }: { children: Snippet; many: boolean; onstep: (d: number) => void; onclose: () => void } = $props();

	let dialog = $state<HTMLDialogElement>();
	$effect(() => dialog?.showModal());
	function onkeydown(e: KeyboardEvent) {
		const d = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0;
		if (!d || !many) return;
		e.preventDefault();
		onstep(d);
	}
	const round = 'fixed grid size-11 place-items-center rounded-full bg-black/60 text-white ring-1 ring-white/60 hover:bg-black/80';
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog bind:this={dialog} aria-label="Large image" {onclose} {onkeydown} onclick={(e) => !(e.target as Element).closest('button') && dialog?.close()}
	class="m-0 h-full max-h-none w-full max-w-none bg-transparent p-0 backdrop:bg-black/85">
	<div class="flex size-full items-center justify-center p-6 md:px-20">{@render children()}</div>
	<button type="button" class="{round} top-4 right-4" aria-label="Close" onclick={() => dialog?.close()}><Icon name="close" /></button>
	{#if many}
		<button type="button" class="{round} top-1/2 left-3 -translate-y-1/2" aria-label="Previous image" onclick={() => onstep(-1)}><Icon name="back" /></button>
		<button type="button" class="{round} top-1/2 right-3 -translate-y-1/2" aria-label="Next image" onclick={() => onstep(1)}><Icon name="right" /></button>
	{/if}
</dialog>
