<script lang="ts">
	import Screen from '#lib/components/Screen.svelte';
	import { page } from '$app/state';
	import { api, ApiError, episodeCode, type ItemDetail } from '#lib/api.ts';
	import { libraryHref } from '#lib/library.ts';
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

	const title = $derived(
		!item
			? 'Item'
			: item.type === 'episode'
				? `${item.show?.title ?? ''} ${episodeCode(item)}`.trim()
				: item.type === 'season'
					? `${item.parent?.title ?? ''} · ${item.title || `Season ${item.season_index}`}`
					: item.title
	);
</script>

<svelte:head><title>{title} · Metadatarr</title></svelte:head>

<Screen title={item?.library_title ?? 'Item'} listed={title} wide back={{ href: item?.parent ? `/items/${item.parent.rating_key}` : item ? libraryHref(item.library_key) : '/', label: item?.parent?.title ?? item?.library_title ?? 'Overview' }}>
{#if notFound}
	<p class="text-muted">This item doesn't exist (any more). It may have been removed from Plex since the last scan.</p>
	<a href="/" class="mt-2 inline-block text-link hover:underline">← Libraries</a>
{:else if error}
	<p class="text-danger">{error}</p>
{:else if !item}
	<p class="text-muted">Loading…</p>
{:else}
	<nav class="flex flex-wrap items-center gap-x-3 text-sm text-muted" aria-label="Breadcrumb">
		<span>
			<a href={libraryHref(item.library_key)} class="hover:text-ink">{item.library_title}</a>
			{#if item.parent}
				<span class="mx-1">/</span>
				<a href="/items/{item.parent.rating_key}" class="hover:text-ink">{item.parent.title}</a>
			{/if}
		</span>
	</nav>

	<ItemDetailView {item} onchanged={() => load(key)} />
{/if}
</Screen>
