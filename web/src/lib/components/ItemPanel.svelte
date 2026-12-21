<script lang="ts">
	import { api, type ItemDetail } from '#lib/api.ts';
	import Icon from '#lib/components/Icon.svelte';
	import ItemDetailView from '#lib/components/ItemDetailView.svelte';

	// An item beside the list, with the content of its page.
	let { itemKey, href, onclose, onchanged }: { itemKey: string; href: string; onclose: () => void; onchanged: () => void } = $props();

	let item = $state<ItemDetail | null>(null);
	let error = $state('');
	async function load(key: string) {
		error = '';
		try {
			const r = await api<{ item: ItemDetail }>('GET', `/api/items/${key}`);
			if (key === itemKey) item = r.item;
		} catch (e) {
			if (key !== itemKey) return;
			item = null;
			error = (e as Error).message;
		}
	}
	$effect(() => {
		load(itemKey);
	});
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && !e.defaultPrevented && !document.querySelector('dialog[open]') && onclose()} />
<aside aria-label="Details" class="absolute inset-y-0 right-0 z-20 flex w-[min(520px,100%)] flex-col border-l border-line bg-menu shadow-2xl xl:static xl:w-[clamp(470px,38vw,680px)] xl:shadow-none">
	<div class="flex shrink-0 items-center gap-2 border-b border-line py-1.5 pr-2 pl-4">
		<a {href} class="text-sm text-link underline underline-offset-2">Open full page ↗</a>
		<button type="button" class="ml-auto grid size-8 place-items-center rounded-lg text-muted hover:text-ink" aria-label="Close the details" title="Close (Esc)" onclick={onclose}><Icon name="close" /></button>
	</div>
	<div class="@container min-h-0 flex-1 overflow-y-auto px-4 pt-2 pb-8">
		{#if error}<p class="mt-2 text-danger" role="alert">{error}</p>
		{:else if !item}<p class="mt-2 text-muted">Loading…</p>
		{:else}{#key item.rating_key}<ItemDetailView {item} onchanged={() => { load(itemKey); onchanged(); }} />{/key}{/if}
	</div>
</aside>
