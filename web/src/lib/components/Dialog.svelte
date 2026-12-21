<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon from '#lib/components/Icon.svelte';

	// A dialog: centered on a computer, a bottom sheet on a phone. It opens when
	// it is mounted; onclose unmounts it.
	let { title, width = 'md:w-[34rem]', onclose, extra, children, foot }: {
		title: string;
		width?: string;
		onclose: () => void;
		extra?: Snippet; // beside the title
		children: Snippet;
		foot?: Snippet;
	} = $props();

	const id = $props.id();
	let dialog = $state<HTMLDialogElement>();
	$effect(() => dialog?.showModal());
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog bind:this={dialog} {onclose} aria-labelledby={id} onclick={(e) => e.target === dialog && dialog?.close()}
	class="panel mt-auto mb-0 w-full max-w-none overflow-hidden rounded-b-none text-ink backdrop:bg-black/60 open:flex max-md:max-h-[85dvh] md:m-auto md:max-h-[85dvh] md:rounded-b-[10px] {width} md:max-w-[94vw] flex-col">
	<div class="flex shrink-0 items-center gap-3 border-b border-line px-4 py-3">
		<h2 {id} class="min-w-0 flex-1 text-lg">{title}</h2>
		{@render extra?.()}
		<button type="button" class="-mr-1 grid size-9 place-items-center rounded-lg text-muted hover:text-ink max-md:size-11" aria-label="Close" onclick={() => dialog?.close()}><Icon name="close" /></button>
	</div>
	<div class="min-h-0 flex-1 overflow-y-auto px-4 py-3">{@render children()}</div>
	{#if foot}<div class="flex shrink-0 flex-wrap justify-end gap-2 border-t border-line px-4 py-3 max-md:pb-[calc(12px+env(safe-area-inset-bottom))] max-md:*:flex-1">{@render foot()}</div>{/if}
</dialog>
