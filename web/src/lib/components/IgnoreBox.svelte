<script lang="ts">
	import { api, shortDate, type ItemIgnore } from '#lib/api.ts';
	import { langName } from '#lib/flags.ts';
	import IgnoreDialog from '#lib/components/IgnoreDialog.svelte';

	// "Subtitles for this show" (#195, storyboard 15c): ignore a show or a movie for
	// subtitles, or stop ignoring it. An episode or a season of an ignored show only
	// says so and links to the show.
	let { itemKey, type, title, lang }: { itemKey: string; type: string; title: string; lang: string } = $props();

	let info = $state<ItemIgnore | null>(null);
	let asking = $state(false);
	let saving = $state(false);
	let error = $state<string | null>(null);
	async function load(key: string) {
		try {
			info = await api<ItemIgnore>('GET', `/api/items/${key}/ignore`);
		} catch (e) {
			error = (e as Error).message;
		}
	}
	$effect(() => {
		load(itemKey);
	});
	async function stop() {
		saving = true;
		error = null;
		try {
			info = await api<ItemIgnore>('DELETE', `/api/items/${itemKey}/ignore`);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			saving = false;
		}
	}
	const own = $derived(type === 'show' || type === 'movie');
	const noun = $derived(type === 'movie' ? 'movie' : 'show');
	const language = $derived(lang ? langName(lang) : 'its language');
</script>

{#if info && own}
	<section class="mt-6 max-w-3xl card-sticker p-4 text-sm {info.ignored ? 'shadow-sticker' : ''}">
		<div class="flex flex-wrap items-center gap-3">
			<h2 class="text-base font-semibold">Subtitles for this {noun}</h2>
			{#if info.ignored}
				<span class="badge-sticker rounded-full bg-paper px-2.5 py-0.5 text-xs font-semibold">⊘ Ignored</span>
			{:else}
				<span class="badge-sticker rounded-full bg-sky/60 px-2.5 py-0.5 text-xs font-semibold">Needed</span>
			{/if}
			<span class="flex-1"></span>
			{#if info.ignored}
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={saving} onclick={stop}>{saving ? 'Saving…' : 'Stop ignoring'}</button>
			{:else}
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => (asking = true)}>⊘ Ignore this {noun}…</button>
			{/if}
		</div>
		{#if info.ignored}
			<p class="mt-2">Ignored since {shortDate(info.ignored_at)}. {type === 'show' ? 'Its episodes, and new ones, are' : 'It is'} out of Needs attention,
				Find subtitles and the AI jobs. Its subtitles in Plex are kept as they are.</p>
		{:else}
			<p class="mt-2 text-muted">Ignore it if it needs no {language} subtitle, for example when you already hear it in {language}.</p>
		{/if}
		{#if error}<p class="mt-1 text-xs text-danger" role="alert">{error}</p>{/if}
	</section>
{:else if info?.ignored && info.by_show}
	<p class="mt-4 flex flex-wrap items-center gap-2 text-sm">
		<span class="badge-sticker rounded-full bg-paper px-2.5 py-0.5 text-xs font-semibold">⊘ Ignored with the show</span>
		<span class="text-muted">You can still work on its subtitles by hand. <a href="/items/{info.owner.rating_key}" class="underline">Open {info.owner.title}</a> to stop ignoring.</span>
	</p>
{/if}

{#if asking}
	<IgnoreDialog keys={[itemKey]} {title} shows={type === 'show' ? 1 : 0} movies={type === 'movie' ? 1 : 0} episodes={0}
		ondone={() => { asking = false; load(itemKey); }} onclose={() => (asking = false)} />
{/if}
