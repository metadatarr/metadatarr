<script lang="ts">
	import { api, type ItemDetail } from '#lib/api.ts';
	import ItemDetailView from '#lib/components/ItemDetailView.svelte';
	import SidePanel from '#lib/components/SidePanel.svelte';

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

<SidePanel {href} {onclose}>
	{#if error}<p class="p-4 text-danger" role="alert">{error}</p>
	{:else if !item}<p class="p-4 text-muted">Loading…</p>
	{:else}{#key item.rating_key}<ItemDetailView {item} onchanged={(updated) => { item = updated; onchanged(); }} />{/key}{/if}
</SidePanel>
