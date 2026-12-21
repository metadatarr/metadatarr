<script lang="ts">
	import { minText, type ItemDetail } from '#lib/api.ts';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { bestOf, choicesFor, chooseHref, imagesFor, isChild, langText, matchHref, nounOf, plexImage, sizeOf, sourceName, whereFrom } from '#lib/item.ts';
	import type { PlexWrite } from '#lib/plexWrite.svelte.ts';

	// The item's images as Plex has them; the first problem and its fix on top.
	let { item, busy, write }: { item: ItemDetail; busy: boolean; write: (...a: Parameters<PlexWrite['write']>) => Promise<boolean> } = $props();

	const images = $derived(imagesFor(item).map((im) => {
		const all = choicesFor(item, im.kind);
		return { ...im, all, best: bestOf(item, im.kind, all) };
	}));
	const bad = $derived(images.filter((im) => im.status.tone !== 'ok'));
	const first = $derived(bad.find((im) => im.best && !im.has) ?? bad.find((im) => im.best) ?? bad[0]);
	const name = $derived(first?.label.toLowerCase() ?? '');
	const what = $derived(first?.has ? `The ${name} is too small` : `The ${name} is missing`);
	const use = () => first?.best && write('PUT', `/api/items/${item.rating_key}/artwork`, first.best.body, {
		title: `Use this ${name} in Plex?`, text: `${langText(first.best.lang)}, ${sizeOf(first.best)}, from ${sourceName[first.best.source]}.`, action: `Use this ${name}`
	});
</script>

{#if first}
	{@const b = first.best}
	<section class="panel flex flex-wrap items-center gap-x-5 gap-y-3 p-3.5" aria-label="What to fix">
		{#if b}<span class="block h-20 w-48 rounded-md bg-night p-2 max-md:w-full"><img src={b.thumb} alt="The {name} we found" class="size-full object-contain" /></span>{/if}
		<div class="min-w-0 flex-1 basis-56">
			<p class="text-lg font-semibold">{what}{b ? `, ${b.source === 'plex' ? 'Plex offers one' : `${sourceName[b.source]} has ${first.has ? 'a sharper one' : 'one'}`}` : ''}</p>
			<p class="text-sm text-muted">
				{#if b}{langText(b.lang)}, {sizeOf(b)}. Plex will keep it, even after a refresh.
				{:else if item.link.status !== 'linked' && !isChild(item)}Match this {nounOf(item)} to TMDB and we can look for one.
				{:else}We found no {first.has ? 'sharper ' : ''}{name} for it.{first.kind === 'logo' ? ' AI can make one.' : ''}{/if}
			</p>
		</div>
		<div class="flex flex-wrap gap-2 max-md:w-full max-md:*:flex-1">
			{#if b}
				<button type="button" class="btn btn-main" disabled={busy} onclick={use}>{busy ? 'Writing to Plex…' : `Use this ${name}`}</button>
				{#if first.all.length > 1}<a href={chooseHref(item, first.kind)} class="btn">See all {first.all.length}…</a>{/if}
			{:else if item.link.status !== 'linked' && !isChild(item)}<a href={matchHref(item.rating_key)} class="btn btn-main">Find the match…</a>
			{:else if first.kind === 'logo'}<a href={chooseHref(item, 'logo')} class="btn btn-main">Make a logo…</a>{/if}
		</div>
	</section>
{/if}

<div class="mt-4 grid grid-cols-2 items-start gap-x-5 gap-y-6 @3xl:flex @3xl:flex-wrap">
	{#each images as im (im.kind)}
		{@const wide = im.ratio === 'aspect-video'}
		<section class="min-w-0 {wide || im.kind === 'logo' ? '@max-3xl:col-span-2' : ''}" aria-label={im.label}>
			<div class="mb-2 flex flex-wrap items-center justify-between gap-2"><h3>{im.label}</h3><StatusChip tone={im.status.tone} label={im.status.label} /></div>
			<div class="{im.ratio} overflow-hidden rounded-lg @3xl:aspect-auto @3xl:h-60 {im.kind === 'poster' && !wide ? '@3xl:w-40' : wide ? '@3xl:w-[26.6rem]' : '@3xl:w-60'} {im.kind === 'logo' && im.has ? 'bg-night p-4' : im.has ? 'bg-subtle' : 'border border-dashed border-muted'}">
				{#if im.has && !im.hidden}<img src={plexImage(item, im.kind, 800)} alt="{im.label} in Plex" loading="lazy" class="size-full object-contain" />
				{:else}<p class="grid size-full place-items-center p-3 text-center text-sm text-muted">{im.hidden ? 'In Plex. Rescan to see it.' : 'Nothing in Plex'}</p>{/if}
			</div>
			<p class="mt-1.5 min-h-5 text-sm text-muted">{im.has ? (im.size ? sizeOf(im.size) : '') : whereFrom(im.all) || 'None found'}{#if im.res?.low}, <span class="text-warn">needs {minText(im.res)}</span>{/if}</p>
			<a href={chooseHref(item, im.kind)} class="btn mt-1.5">{im.has ? 'Change…' : 'Choose…'}<span class="sr-only"> the {im.label.toLowerCase()}</span></a>
		</section>
	{/each}
</div>
{#if !isChild(item)}<p class="mt-5 text-sm text-muted">Plex shows the logo on the {nounOf(item)}'s page in place of its title. The square art is used by the phone apps.</p>{/if}
