<script lang="ts">
	import { usd, type AILogo, type ItemDetail } from '#lib/api.ts';
	import Icon from '#lib/components/Icon.svelte';
	import LogoOn, { groundsOf } from '#lib/components/LogoOn.svelte';
	import { langName } from '#lib/flags.ts';
	import { aiLogoURL, plexImage, sizeOf, sourceName } from '#lib/item.ts';

	// A logo AI made, beside what it started from, before it goes to Plex.
	let { item, logo, source, cost, busy, onuse, onagain, ondelete }: {
		item: ItemDetail;
		logo: AILogo;
		source?: string; // the image it started from, when it is still known
		cost?: number;
		busy: boolean;
		onuse: () => void;
		onagain?: () => void;
		ondelete: () => void;
	} = $props();

	const lang = $derived(item.target_language ? langName(item.target_language) : '');
	const title = $derived({ upscale: 'Your sharper logo is ready.', translate: `Your ${lang} logo is ready.`, poster: 'Your new logo is ready.' }[logo.mode]);
	const src = $derived(logo.mode === 'poster' && item.has_poster ? plexImage(item, 'poster', 800) : source);
	const checks = $derived([
		logo.text ? `The words are spelled “${logo.text}”` : 'The words are the same',
		logo.mode === 'poster' ? 'The style goes with the poster' : 'The style matches the first logo',
		'Nothing is cut off at the edges'
	]);
	const ground = $derived(groundsOf(item)[0]);
	let over = $state(false);
</script>

<div class="mx-auto max-w-[56rem]">
	<h2 class="text-2xl">{title} Does it look right?</h2>
	<p class="mt-1 text-muted">AI sometimes changes a letter or a detail. Compare the two before you use it.</p>
	<div class="mt-4 grid gap-5 sm:grid-cols-2">
		<figure class="max-sm:order-2">
			<span class="grid aspect-[13/7] grid-cols-1 grid-rows-1 place-items-center rounded-lg bg-night p-5">{#if src}<img {src} alt="What it started from" class="size-full object-contain" />{:else}<span class="text-sm text-[#9ba3ae]">Not available any more</span>{/if}</span>
			<figcaption class="mt-2"><b>{logo.mode === 'poster' ? 'The poster it started from' : 'The logo you started from'}</b><br /><span class="text-muted">{sizeOf({ width: logo.source_width, height: logo.source_height })}, from {sourceName[logo.source]}</span></figcaption>
		</figure>
		<figure>
			{#if over}<LogoOn src={aiLogoURL(item, logo.id)} alt="The logo over the background" on={ground.value} image={ground.image} class="rounded-lg" />
			{:else}<span class="grid aspect-[13/7] grid-cols-1 grid-rows-1 place-items-center rounded-lg bg-night p-5"><img src={aiLogoURL(item, logo.id)} alt="Made by AI" class="size-full object-contain" /></span>{/if}
			<figcaption class="mt-2"><b>Made by AI</b><br /><span class="text-muted">{sizeOf(logo)}{logo.enlarged ? `, enlarged ${logo.enlarged} times` : ''}, cost {usd(logo.cost)}, by {logo.model.split('/').pop()}</span></figcaption>
		</figure>
	</div>
	<fieldset class="mt-6 rounded-xl border border-line px-4 pt-1 pb-3">
		<legend class="px-1.5 font-semibold">Check these</legend>
		{#each checks as c (c)}<label class="flex min-h-9 cursor-pointer items-center gap-3 max-md:min-h-11"><input type="checkbox" />{c}</label>{/each}
	</fieldset>
	<div class="mt-5 flex flex-wrap gap-2 max-md:*:flex-1">
		<button type="button" class="btn btn-main" disabled={busy} onclick={onuse}>{busy ? 'Writing to Plex…' : 'Use this logo'}</button>
		<button type="button" class="btn" aria-pressed={over} onclick={() => (over = !over)}>{over ? 'See it alone' : 'See it over the background'}</button>
		<span class="flex-1 max-md:hidden"></span>
		{#if onagain}<button type="button" class="btn" onclick={onagain}><Icon name="ai" size={16} />Try again, {cost ? `about ${usd(cost)}` : 'a few cents'}</button>{/if}
		<button type="button" class="btn md:border-transparent md:bg-transparent" onclick={ondelete}>Delete</button>
	</div>
</div>
