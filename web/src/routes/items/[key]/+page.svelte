<script lang="ts">
	import { page } from '$app/state';
	import { afterNavigate } from '$app/navigation';
	import { api, ApiError, type ItemDetail } from '#lib/api.ts';
	import ItemDetailView from '#lib/components/ItemDetailView.svelte';

	const key = $derived(page.params.key ?? '');

	let item = $state<ItemDetail | null>(null);
	let error = $state<string | null>(null);
	let notFound = $state(false);

	async function load(k: string) {
		error = null;
		notFound = false;
		try {
			item = (await api<{ item: ItemDetail }>('GET', `/api/items/${k}`)).item;
		} catch (e) {
			item = null;
			if (e instanceof ApiError && e.status === 404) notFound = true;
			else error = (e as Error).message;
		}
	}

	$effect(() => {
		if (key) load(key);
	});

	// Opened from inside the app: Back returns to that page as it was (filters,
	// page, scroll). Opened directly (new tab, bookmark): fall back to the library.
	let cameFromApp = $state(false);
	afterNavigate(({ from }) => {
		if (from) cameFromApp = true;
	});
	function back(e: MouseEvent) {
		if (cameFromApp && !(e.ctrlKey || e.metaKey || e.shiftKey)) {
			e.preventDefault();
			history.back();
		}
	}
</script>


{#if notFound}
	<p class="text-muted">This item doesn't exist (any more). It may have been removed from Plex since the last scan.</p>
	<a href="/" class="mt-2 inline-block text-link hover:underline">← Libraries</a>
{:else if error}
	<p class="text-danger">{error}</p>
{:else if !item}
	<p class="text-muted">Loading…</p>
{:else}
	<nav class="flex flex-wrap items-center gap-x-3 text-sm text-muted" aria-label="Breadcrumb">
		<a href="/libraries/{item.library_key}" onclick={back} class="btn-sticker bg-card px-2.5 py-0.5 text-ink">← Back</a>
		<span>
			<a href="/libraries/{item.library_key}" class="hover:text-ink">{item.library_title}</a>
			{#if item.parent}
				<span class="mx-1">/</span>
				<a href="/items/{item.parent.rating_key}" class="hover:text-ink">{item.parent.title}</a>
			{/if}
		</span>
	</nav>

	<ItemDetailView {item} onchanged={() => load(key)} />
{/if}
