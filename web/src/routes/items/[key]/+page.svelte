<script lang="ts">
	import { page } from '$app/state';
	import { api, ApiError, type ItemDetail } from '#lib/api.ts';
	import { catalog, loadCatalog } from '#lib/catalog.svelte.ts';
	import Icon from '#lib/components/Icon.svelte';
	import ItemDetailView from '#lib/components/ItemDetailView.svelte';
	import Menu from '#lib/components/Menu.svelte';
	import PlexLink from '#lib/components/PlexLink.svelte';
	import Screen from '#lib/components/Screen.svelte';
	import { fullTitle } from '#lib/item.ts';
	import { libraryHref } from '#lib/library.ts';
	import { replace, trailAt } from '#lib/nav.svelte.ts';

	const key = $derived(page.params.key ?? '');

	let item = $state.raw<ItemDetail | null>(null);
	let error = $state('');
	let notFound = $state(false);

	async function load(k: string) {
		error = '';
		notFound = false;
		try {
			const got = (await api<{ item: ItemDetail }>('GET', `/api/items/${k}`)).item;
			if (k === key) item = got;
		} catch (e) {
			if (k !== key) return;
			item = null;
			if (e instanceof ApiError && e.status === 404) notFound = true;
			else error = (e as Error).message;
		}
	}
	$effect(() => {
		if (key) load(key);
	});
	// The lists show the change once they are opened again.
	function changed(updated: ItemDetail) {
		item = updated;
		if (catalog.loaded) loadCatalog().catch(() => {});
	}

	let scanning = $state(false);
	async function rescan() {
		const k = key;
		scanning = true;
		error = '';
		try {
			const updated = (await api<{ item: ItemDetail }>('POST', `/api/items/${k}/rescan`)).item;
			if (k === key) changed(updated);
		} catch (e) {
			if (k === key) error = (e as Error).message;
		} finally {
			scanning = false;
		}
	}

	const trail = $derived(trailAt(key));
	const title = $derived(item ? fullTitle(item) : notFound ? 'Not found' : 'Loading');
	const place = $derived(trail?.name ?? item?.library_title ?? 'Library');
	// The neighbour opens on the same tab, in this page's place: Back returns to the list.
	function walk(k: string) {
		const tab = new URLSearchParams(location.search).get('tab');
		replace(`/items/${k}${tab ? `?tab=${tab}` : ''}`);
	}
	const back = $derived(item?.parent ? { href: `/items/${item.parent.rating_key}`, label: item.parent.title } : { href: item ? libraryHref(item.library_key) : '/library', label: place });
</script>

<svelte:head><title>{title} · Metadatarr</title></svelte:head>

{#snippet actions()}
	<div class="flex gap-2 max-md:hidden">
		{#if trail}
			<button type="button" class="btn" disabled={!trail.prev} onclick={() => walk(trail.prev!)}>Previous</button>
			<button type="button" class="btn" disabled={!trail.next} onclick={() => walk(trail.next!)}>Next</button>
		{/if}
		<button type="button" class="btn" disabled={scanning || !item} title="Read it from Plex again" onclick={rescan}><Icon name="scan" size={16} />{scanning ? 'Reading…' : 'Rescan'}</button>
		{#if item}<PlexLink ratingKey={item.rating_key} type={item.type} class="btn">Open in Plex</PlexLink>{/if}
	</div>
	<div class="md:hidden">
		<Menu class="grid size-11 place-items-center" label="More">
			{#snippet button()}<Icon name="more" />{/snippet}
			{#if trail?.prev}<button type="button" class="block min-h-11 w-full rounded-md px-2.5 text-left" onclick={() => walk(trail.prev!)}>Previous</button>{/if}
			{#if trail?.next}<button type="button" class="block min-h-11 w-full rounded-md px-2.5 text-left" onclick={() => walk(trail.next!)}>Next</button>{/if}
			<button type="button" class="block min-h-11 w-full rounded-md px-2.5 text-left" disabled={scanning || !item} onclick={rescan}>{scanning ? 'Reading…' : 'Rescan'}</button>
			{#if item}<PlexLink ratingKey={item.rating_key} type={item.type} class="flex min-h-11 items-center rounded-md px-2.5">Open in Plex</PlexLink>{/if}
		</Menu>
	</div>
{/snippet}

<Screen title={place} sub={trail ? `${trail.at} of ${trail.total.toLocaleString()}` : ''} listed={title} flush {back} {actions}>
	<div class="@container">
		{#if error}<p class="px-4 py-3 text-danger" role="alert">{error}</p>{/if}
		{#if notFound}
			<div class="p-8 text-center"><p class="text-lg font-semibold">It is not here any more</p><p class="mt-1 mb-4 text-muted">It may have been removed from Plex since the last scan.</p><a href="/library" class="btn btn-main">Open the Library</a></div>
		{:else if item}{#key item.rating_key}<ItemDetailView {item} onchanged={changed} />{/key}
		{:else if !error}<p class="p-4 text-muted">Loading…</p>{/if}
	</div>
</Screen>
