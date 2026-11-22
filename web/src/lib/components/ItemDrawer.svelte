<script lang="ts">
	import { api, ApiError, type ItemDetail, type ItemView } from '#lib/api.ts';
	import ItemDetailView from '#lib/components/ItemDetailView.svelte';

	// Side drawer with one item's details. A modal <dialog> gives focus trapping,
	// Esc to close and focus return for free.
	let { itemKey, onclose, onchanged }: { itemKey: string; onclose: () => void; onchanged: (u?: ItemView) => void } =
		$props();

	let dialog: HTMLDialogElement;
	let item = $state<ItemDetail | null>(null);
	let error = $state<string | null>(null);

	async function load(k: string) {
		error = null;
		try {
			item = (await api<{ item: ItemDetail }>('GET', `/api/items/${k}`)).item;
		} catch (e) {
			item = null;
			error = e instanceof ApiError && e.status === 404 ? 'This item no longer exists in Plex.' : (e as Error).message;
		}
	}

	$effect(() => {
		load(itemKey);
	});
	$effect(() => {
		dialog.showModal();
	});

	async function changed(u?: ItemView) {
		await load(itemKey);
		onchanged(u);
	}
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog bind:this={dialog} onclose={onclose} aria-label={item?.title ?? 'Item'}
	onclick={(e) => e.target === dialog && dialog.close()}
	class="m-0 ml-auto h-dvh max-h-none w-full max-w-none overflow-y-auto border-l-3 border-line bg-paper p-0 text-ink backdrop:bg-night/60 md:max-w-2xl">
	<div class="sticky top-0 z-10 flex items-center gap-3 border-b-2 border-line bg-paper px-4 py-2">
		<a href="/items/{itemKey}" class="text-sm text-link hover:underline">Open full page →</a>
		<button class="ml-auto btn-sticker bg-card px-2.5 py-0.5 text-ink" aria-label="Close" onclick={() => dialog.close()}>✕</button>
	</div>
	<div class="p-4">
		{#if error}
			<p class="text-danger">{error}</p>
		{:else if !item}
			<p class="text-muted">Loading…</p>
		{:else}
			<ItemDetailView {item} onchanged={changed} />
		{/if}
	</div>
</dialog>
