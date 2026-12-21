<script lang="ts">
	import { MediaQuery } from 'svelte/reactivity';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, usd, type AILogo, type AIStatus, type ItemDetail, type Setting } from '#lib/api.ts';
	import { catalog, loadCatalog } from '#lib/catalog.svelte.ts';
	import ConfirmWrite from '#lib/components/ConfirmWrite.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import ImageViewer from '#lib/components/ImageViewer.svelte';
	import LogoCheck from '#lib/components/LogoCheck.svelte';
	import LogoMaker from '#lib/components/LogoMaker.svelte';
	import LogoOn, { groundsOf, type Ground } from '#lib/components/LogoOn.svelte';
	import Screen from '#lib/components/Screen.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { langName } from '#lib/flags.ts';
	import { frame } from '#lib/frame.svelte.ts';
	import { aiChoice, bestOf, choicesFor, chooseLabel, fullTitle, imagesFor, langText, matchHref, nounOf, plexImage, sizeOf, sourceName, type Choice, type ImageKind } from '#lib/item.ts';
	import { close, previous, replace } from '#lib/nav.svelte.ts';
	import { keepTick } from '#lib/review.ts';
	import { PlexWrite } from '#lib/plexWrite.svelte.ts';

	// Choosing one image of an item: what Plex has beside the choice, then every
	// candidate. A logo is seen on the item's art, and AI can make one.
	const key = $derived(page.params.key ?? '');
	const kind = $derived((page.params.kind ?? 'poster') as ImageKind);
	const isLogo = $derived(kind === 'logo');

	let item = $state.raw<ItemDetail | null>(null);
	let error = $state('');
	let ai = $state.raw<AIStatus | null>(null);
	let made = $state.raw<AILogo[]>([]);
	let langs = $state.raw<string[] | null>(null); // the languages chosen in Settings for this kind
	$effect(() => {
		const k = key;
		api<{ item: ItemDetail }>('GET', `/api/items/${k}`).then((r) => k === key && (item = r.item)).catch((e) => (error = (e as Error).message));
		api<{ settings: Setting[] }>('GET', '/api/settings').then((r) => {
			const v = r.settings.find((s) => s.key === `art_langs_${kind}`)?.value;
			langs = v ? v.split(',').map((l) => (l === 'none' ? '' : l)) : null;
		}).catch(() => {}); // no choice of languages: every image is listed
		if (!isLogo) return;
		api<AIStatus>('GET', '/api/ai/status').then((s) => (ai = s)).catch(() => {});
		api<{ logos: AILogo[] }>('GET', `/api/items/${k}/ai/logos`).then((r) => (made = r.logos)).catch(() => {});
	});

	const image = $derived(item ? imagesFor(item).find((im) => im.kind === kind) : undefined);
	const name = $derived(image?.label.toLowerCase() ?? kind);
	const lang = $derived(item?.target_language ? langName(item.target_language) : '');
	const all = $derived(item ? [...choicesFor(item, kind), ...made.map((l) => aiChoice(item!, l))] : []);
	const best = $derived(item ? bestOf(item, kind, all.filter((c) => !c.ai)) : undefined);

	// ---- Which ones are listed
	let picked = $state<'some' | 'all' | null>(null);
	let source = $state('');
	const wanted = $derived(langs ?? (isLogo ? [item?.target_language ?? ''] : [item?.target_language ?? '', '']));
	const inSome = (c: Choice) => c.source === 'ai' || (c.lang !== null && wanted.includes(c.lang));
	const some = $derived(all.filter(inSome));
	const someName = $derived.by(() => {
		if (isLogo && !langs) return `${lang} only`;
		const l = wanted.filter(Boolean).map(langName);
		const text = [...l, ...(wanted.includes('') ? ['no text'] : [])];
		const s = text.length > 1 ? `${text.slice(0, -1).join(', ')} and ${text.at(-1)}` : (text[0] ?? '');
		return s.charAt(0).toUpperCase() + s.slice(1);
	});
	// A logo in any language is better than none, so they all show, best first.
	const mode = $derived(picked ?? (some.length && !(isLogo && !langs) ? 'some' : 'all'));
	const sources = $derived([...new Set(all.map((c) => c.source))]);
	const shown = $derived((mode === 'some' ? some : all).filter((c) => !source || c.source === source));

	let chosenId = $state('');
	const chosen = $derived(all.find((c) => c.id === chosenId) ?? (best && shown.includes(best) ? best : shown[0]));
	const why = $derived.by(() => {
		if (!chosen || !item) return '';
		const good = [
			...(chosen.lang === item.target_language && lang ? ['in your language'] : []),
			...(image?.size && chosen.width > image.size.width ? ['sharper than the one in Plex'] : [])
		].join(' and ');
		return good ? `${good.charAt(0).toUpperCase()}${good.slice(1)}.` : '';
	});

	// ---- On what a logo is seen
	const grounds = $derived(item ? groundsOf(item) : []);
	let groundId = $state<Ground | null>(null);
	const ground = $derived(grounds.find((g) => g.value === groundId) ?? grounds[0]);

	// ---- Seeing it large
	let large = $state(false);
	function step(d: number) {
		const i = shown.findIndex((c) => c.id === chosen?.id);
		chosenId = shown[(i + d + shown.length) % shown.length].id;
	}

	// ---- Writing it
	const plex = new PlexWrite();
	const itemHref = $derived(`/items/${key}?tab=images`);
	// Opened from "Many items at once" (#59): the choice goes back to its list.
	const batch = $derived(Number(page.url.searchParams.get('batch')));
	async function use(c: Choice) {
		if (batch) {
			plex.busy = true;
			error = '';
			try {
				await api('PUT', `/api/bulk/items/${key}`, { id: batch, image: { source: c.source, ...(c.body as object) } });
				keepTick(batch, key, true);
				close('/review/batch', '/review/batch');
			} catch (e) {
				error = (e as Error).message;
			} finally {
				plex.busy = false;
			}
			return;
		}
		const from = c.ai ? 'made by AI' : `from ${sourceName[c.source]}`;
		const updated = await plex.write('PUT', `/api/items/${key}/artwork`, c.body, {
			title: `Use this ${name} in Plex?`, text: `${c.ai ? '' : `${langText(c.lang)}, `}${sizeOf(c)}, ${from}.`.replace(/^./, (x) => x.toUpperCase()), action: `Use this ${name}`
		});
		if (!updated) return;
		if (catalog.loaded) loadCatalog().catch(() => {});
		close(itemHref, `/items/${key}`, '/library');
	}

	// ---- AI logos
	const aiOn = $derived(isLogo && !!ai?.configured && !!ai.models?.logo);
	const cost = $derived(ai?.costs?.logo);
	const mine = $derived<Choice[]>(image?.has && !image.hidden && item
		? [{ id: 'now', source: 'plex', thumb: plexImage(item, 'logo', 400), src: plexImage(item, 'logo', 1600), lang: null, width: image.size?.width ?? 0, height: image.size?.height ?? 0, small: !!image.res?.low, body: null, from: { source: 'plex' } }]
		: []);
	const usable = $derived([...mine, ...all.filter((c) => c.from)]);
	const small = $derived(usable.filter((c) => c.small));
	const foreign = $derived(usable.filter((c) => c.id === 'now' || (c.lang && c.lang !== item?.target_language)));
	const hasPoster = $derived(!!item && (item.has_poster || !!item.tmdb?.images.poster.length));
	const makers = $derived([
		{ mode: 'upscale' as const, title: 'Make it sharper', text: 'Redraws a logo that is too small, without changing it.', action: 'Choose a logo…', on: small.length > 0, off: 'No logo here is too small.' },
		{ mode: 'translate' as const, title: `Put it in ${lang || 'your language'}`, text: 'Keeps the style of a logo in another language and changes the words.', action: 'Choose a logo…', on: foreign.length > 0, off: 'No logo in another language.' },
		{ mode: 'poster' as const, title: 'Design a new one', text: 'Draws the title in the style of the poster.', action: 'Design it…', on: hasPoster, off: 'It needs a poster.' }
	]);
	let making = $state<AILogo['mode'] | null>(null);
	let startedFrom = $state.raw<Record<string, Record<string, string>>>({}); // by logo, for "Try again"
	const checking = $derived(made.find((l) => l.id === page.url.searchParams.get('check')));
	// Its own address, so that Back returns to the choice.
	function check(id: string) {
		const url = `${page.url.pathname}?${batch ? `batch=${batch}&` : ''}check=${id}`;
		return checking ? replace(url) : goto(url);
	}
	function onmade(l: AILogo, from: Record<string, string>) {
		made = [l, ...made];
		startedFrom = { ...startedFrom, [l.id]: from };
		making = null;
		chosenId = `ai:${l.id}`;
		check(l.id);
	}
	// What a logo was made from: remembered, else the one of the same source and size.
	const sourceOf = (l: AILogo) => {
		const f = startedFrom[l.id];
		return usable.find((c) => (f ? c.from?.source === f.source && c.from?.file_path === f.file_path && c.from?.url === f.url : c.source === l.source && c.width === l.source_width && c.height === l.source_height));
	};
	async function drop(l: AILogo) {
		try {
			await api('DELETE', `/api/items/${key}/ai/logos/${l.id}`);
			made = made.filter((x) => x.id !== l.id);
			if (chosenId === `ai:${l.id}`) chosenId = '';
			if (previous()?.url.startsWith(page.url.pathname)) history.back();
			else replace(`${page.url.pathname}${batch ? `?batch=${batch}` : ''}`);
		} catch (e) {
			error = (e as Error).message;
		}
	}

	const phone = new MediaQuery('max-width: 767px');
	$effect(() => {
		frame.busy = phone.current && !!chosen;
		return () => (frame.busy = false);
	});
	const title = $derived(checking ? 'New logo made by AI' : image ? chooseLabel(image) : 'Choose an image');
	const cols = { poster: 'grid-cols-3 @2xl:grid-cols-4 @5xl:grid-cols-5', background: 'grid-cols-1 @lg:grid-cols-2 @5xl:grid-cols-3', logo: 'grid-cols-2 @xl:grid-cols-3', square: 'grid-cols-2 @xl:grid-cols-3 @5xl:grid-cols-4' };
	const wide = $derived(kind === 'background' || item?.type === 'episode');
</script>

<svelte:head><title>{title} · {item ? fullTitle(item) : ''} · Metadatarr</title></svelte:head>

{#snippet picture(src: string, alt: string, label: string, note: string)}
	<figure class="min-w-0">
		<div class="{image!.ratio} grid grid-cols-1 grid-rows-1 place-items-center overflow-hidden rounded-lg {src ? 'bg-subtle' : 'border border-dashed border-muted'}">
			{#if src}<img {src} {alt} class="size-full object-contain" />{:else}<span class="p-2 text-center text-sm text-muted">{image?.hidden ? 'Rescan to see it' : 'Nothing'}</span>{/if}
		</div>
		<figcaption class="mt-2"><b>{label}</b><br /><span class="text-muted">{note}</span></figcaption>
	</figure>
{/snippet}

{#snippet left()}
	<div class="flex flex-col gap-4 md:w-[min(38%,26rem)] md:shrink-0 md:overflow-y-auto md:border-r md:border-line md:bg-menu md:p-4">
		{#if isLogo}
			{#if chosen}
				<LogoOn src={chosen.src} alt="Your choice, {ground.label.toLowerCase()}" on={ground.value} image={ground.image} class="rounded-lg" />
				<div class="flex flex-wrap gap-0.5 rounded-lg border border-line bg-field p-0.5" role="group" aria-label="See the logo on">
					{#each grounds as g (g.value)}<button type="button" aria-pressed={ground.value === g.value} class="min-h-8 flex-1 rounded-md px-2 text-sm whitespace-nowrap max-md:min-h-11 {ground.value === g.value ? 'bg-select font-semibold' : 'text-muted hover:text-ink'}" onclick={() => (groundId = g.value)}>{g.label}</button>{/each}
				</div>
				<div><p class="font-semibold">{chosen.ai ? 'Made by AI' : langText(chosen.lang)}, {sizeOf(chosen)}{chosen.ai ? '' : `, from ${sourceName[chosen.source]}`}</p>
					<p class="text-muted">{batch ? 'It goes to your list, not to Plex yet.' : `${image?.has ? 'It replaces the logo in Plex.' : 'There is no logo in Plex now.'} Plex shows it in place of the title.`}</p></div>
			{/if}
		{:else if image && item}
			<div class="grid gap-4 {wide ? '' : 'grid-cols-2'}">
				{@render picture(image.has && !image.hidden ? plexImage(item, kind, 800) : '', `${image.label} in Plex now`, 'In Plex now', image.has ? (image.size ? sizeOf(image.size) : '') : `No ${name}`)}
				{#if chosen}{@render picture(kind === 'background' ? chosen.src.replace('/original/', '/w1280/') : chosen.src.replace('/original/', '/w780/'), 'Your choice', 'Your choice', `${langText(chosen.lang)}, ${sizeOf(chosen)}`)}{/if}
			</div>
			{#if chosen}<p class="text-muted">{why} {batch ? 'It goes to your list, not to Plex yet.' : `Plex keeps it, even after it refreshes the ${nounOf(item)}.`}</p>{/if}
		{/if}
		{#if chosen}
			<div class="flex flex-wrap gap-2 max-md:hidden">
				<button type="button" class="btn btn-main" disabled={plex.busy} onclick={() => use(chosen)}>{plex.busy ? (batch ? 'Choosing…' : 'Writing to Plex…') : `Use this ${name}`}</button>
				<button type="button" class="btn" onclick={() => (large = true)}>See it large</button>
				{#if chosen.ai}<button type="button" class="btn" onclick={() => check(chosen.ai!.id)}>Compare it…</button>{/if}
			</div>
		{/if}
	</div>
{/snippet}

{#snippet foot()}
	{#if chosen && !checking}
		<div class="flex shrink-0 gap-2 border-t border-line bg-menu px-4 pt-3 pb-[calc(12px+env(safe-area-inset-bottom))] md:hidden">
			<button type="button" class="btn" aria-label="See it large" onclick={() => (large = true)}><Icon name="search" /></button>
			{#if chosen.ai}<button type="button" class="btn" onclick={() => check(chosen.ai!.id)}>Compare…</button>{/if}
			<button type="button" class="btn btn-main flex-1" disabled={plex.busy} onclick={() => use(chosen)}>{plex.busy ? (batch ? 'Choosing…' : 'Writing to Plex…') : `Use this ${name}`}</button>
		</div>
	{/if}
{/snippet}

<Screen {title} sub={item ? fullTitle(item) : ''} wide flush={!checking} back={{ href: itemHref, label: item?.title ?? 'the item' }} {foot}
	side={image && (chosen || image.has) && !checking && !phone.current ? left : undefined} listed={checking ? 'Not in Plex yet' : `${shown.length} ${name}${shown.length === 1 ? '' : 's'} to choose from`}>
	{#if error || plex.error}<p class="px-4 py-3 text-danger" role="alert">{error || plex.error}</p>{/if}
	{#if !item}{#if !error}<p class="p-4 text-muted">Loading…</p>{/if}
	{:else if !image}<p class="p-4 text-muted">It has no such image. <a href={itemHref} class="text-link underline">See its images</a></p>
	{:else if checking}
		{@const from = startedFrom[checking.id] ?? sourceOf(checking)?.from}
		<LogoCheck {item} logo={checking} source={sourceOf(checking)?.src} {cost} busy={plex.busy} onuse={() => use(aiChoice(item!, checking))}
			onagain={checking.mode === 'poster' || from ? () => (making = checking.mode) : undefined} ondelete={() => drop(checking)} />
	{:else}
		<div class="@container">
			{#if phone.current && (chosen || image.has)}<div class="px-4 pt-4">{@render left()}</div>{/if}
			{#if all.length}
				<div class="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3">
					{#each isLogo && !langs
						? [{ v: 'all' as const, label: lang ? `${lang} first` : 'All', n: all.length }, ...(lang ? [{ v: 'some' as const, label: someName, n: some.length }] : [])]
						: [{ v: 'some' as const, label: someName, n: some.length }, { v: 'all' as const, label: 'All languages', n: all.length }] as f (f.v)}
						<button type="button" aria-pressed={mode === f.v} class="btn {mode === f.v ? 'border-muted bg-select' : 'font-normal'}" onclick={() => (picked = f.v)}>{f.label} <span class="font-normal text-muted">{f.n}</span></button>
					{/each}
					{#if sources.length > 1}
						<label class="ml-auto flex items-center gap-2 text-sm text-muted">Source
							<select class="field" bind:value={source}><option value="">All</option>{#each sources as s (s)}<option value={s}>{sourceName[s]}</option>{/each}</select></label>
					{/if}
				</div>
				<ul class="grid gap-2.5 p-3 {wide ? cols.background : cols[kind]}" aria-label="{image?.label} to choose from">
					{#each shown as c (c.id)}
						{@const on = c.id === chosen?.id}
						<li><button type="button" aria-pressed={on} class="w-full rounded-xl border-2 p-1.5 text-left text-sm {on ? 'border-accent bg-select' : 'border-transparent hover:bg-subtle'}" onclick={() => (chosenId = c.id)} ondblclick={() => (large = true)}>
							<span class="{image!.ratio} grid grid-cols-1 grid-rows-1 overflow-hidden rounded-md {isLogo ? 'bg-night p-3' : 'bg-subtle'}"><img src={c.thumb} alt="" loading="lazy" class="size-full object-contain" /></span>
							<span class="mt-1.5 block"><b class="font-medium">{c.ai ? 'Made by AI' : langText(c.lang)}</b>{#if !c.ai}<span class="text-muted">{` · ${sourceName[c.source]}`}</span>{/if}</span>
							<span class="block text-muted">{sizeOf(c)}{c.likes ? ` · ${c.likes} likes` : ''}{c.ai ? ` · ${usd(c.ai.cost)}` : ''}</span>
							{#if c.id === best?.id}<StatusChip tone="ok" label="Best match" />{:else if c.small}<StatusChip tone="warn" label="Too small" />{/if}
						</button></li>
					{:else}<li class="col-span-full p-3 text-muted">None with these filters. <button type="button" class="text-link underline" onclick={() => { picked = 'all'; source = ''; }}>Show them all</button></li>{/each}
				</ul>
			{:else}
				<div class="p-8 text-center">
					<p class="text-lg font-semibold">No {name} was found</p>
					<p class="mt-1 text-muted">{item.link.status !== 'linked' ? 'It is not matched to TMDB, so we cannot look for one.' : item.type === 'episode' ? 'TMDB images of single episodes are not offered.' : kind === 'square' ? 'Only fanart.tv has square art.' : 'Neither TMDB nor fanart.tv has one.'}</p>
					{#if item.link.status !== 'linked' && item.type !== 'episode' && item.type !== 'season'}<a href={matchHref(key)} class="btn btn-main mt-4">Find the match…</a>{/if}
				</div>
			{/if}
			{#if aiOn}
				<section class="border-t border-line px-4 py-4" aria-labelledby="ai-title">
					<h2 id="ai-title" class="text-lg">Nothing you like? Make one with AI</h2>
					<p class="text-sm text-muted">Each try costs {cost ? `about ${usd(cost)}` : 'a few cents'}. You compare the result before using it.</p>
					<div class="mt-3 grid gap-2.5 @2xl:grid-cols-3">
						{#each makers as m (m.mode)}
							<div class="panel flex flex-col items-start gap-2.5 p-3.5">
								<div class="flex-1"><h3>{m.title}</h3><p class="mt-1 text-sm text-muted">{m.on ? m.text : m.off}</p></div>
								<button type="button" class="btn" disabled={!m.on} onclick={() => (making = m.mode)}>{m.action}<span class="sr-only"> {m.title}</span></button>
							</div>
						{/each}
					</div>
				</section>
			{/if}
		</div>
	{/if}
</Screen>

{#if making && item}
	<LogoMaker {item} mode={making} choices={making === 'upscale' ? small : foreign} start={(checking && sourceOf(checking)?.id) || chosen?.id} {cost} {onmade} onclose={() => (making = null)} />
{/if}
{#if large && chosen}
	<ImageViewer many={shown.length > 1} onstep={step} onclose={() => (large = false)}>
		{#if isLogo && ground}<LogoOn src={chosen.src} alt="The logo, large" on={ground.value} image={ground.image} class="w-full max-w-[calc((100dvh-3rem)*16/9)] rounded-xl" />
		{:else}<img src={chosen.src} alt="Your choice, large" class="max-h-full max-w-full object-contain" />{/if}
	</ImageViewer>
{/if}
<ConfirmWrite {plex} />
