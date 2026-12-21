<script lang="ts">
	import { page } from '$app/state';
	import { api, episodeCode, subtitlesHref, type ItemDetail } from '#lib/api.ts';
	import Screen from '#lib/components/Screen.svelte';
	import SubtitleStudio from '#lib/components/SubtitleStudio.svelte';
	import { langName } from '#lib/flags.ts';

	// Editing a subtitle: a page of its own, back to the item's Subtitles tab.
	const key = $derived(page.params.key ?? '');
	const lang = $derived(page.params.lang ?? '');
	const draft = $derived(page.url.searchParams.get('draft') ?? '');
	let sub = $state('');
	$effect(() => {
		api<{ item: ItemDetail }>('GET', `/api/items/${key}`)
			.then(({ item }) => (sub = item.show ? `${item.show.title} ${episodeCode(item)}` : item.title))
			.catch(() => {}); // only the name is lost
	});
</script>

<svelte:head><title>Edit the subtitle{sub ? ` · ${sub}` : ''} · Metadatarr</title></svelte:head>

<Screen title="{langName(lang)} subtitle" {sub} back={{ href: subtitlesHref(key, lang), label: 'Subtitles' }}>
	{#key draft}<SubtitleStudio itemKey={key} {lang} {draft} />{/key}
</Screen>
