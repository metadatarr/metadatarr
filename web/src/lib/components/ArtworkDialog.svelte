<script module lang="ts">
	// tmdbType is absent for square art: TMDB has no square image.
	export type Art = {
		label: string;
		plexKind: 'poster' | 'background' | 'logo' | 'square';
		has: boolean;
		preview?: boolean;
		tmdbType?: 'poster' | 'backdrop' | 'logo';
		box: string;
	};
</script>

<script lang="ts">
	import {
		api,
		ApiError,
		candSize,
		logoBody,
		sizeText,
		tmdbImage,
		type AILogo,
		type AIStatus,
		type ItemDetail,
		type LogoCandidate,
		type Resolution,
		type Setting
	} from '#lib/api.ts';

	// Choosing one artwork (item page): the selection large, the candidates of
	// each provider below, the language filter and, for logos, the AI tools.
	let {
		item,
		art,
		aiStatus,
		write,
		busy,
		writeError,
		onclose
	}: {
		item: ItemDetail;
		art: Art;
		aiStatus: AIStatus | null;
		write: (method: string, path: string, body: unknown, question: string) => Promise<boolean>;
		busy: boolean;
		writeError: string | null;
		onclose: () => void;
	} = $props();

	let dialog = $state<HTMLDialogElement>();
	$effect(() => dialog?.showModal());

	const isLogo = $derived(art.plexKind === 'logo');
	const res = $derived<Resolution | undefined>(art.plexKind === 'square' ? undefined : item.resolution?.[art.plexKind]);
	const label = $derived(art.label.toLowerCase());

	type Cand = {
		id: string;
		source: 'plex' | 'tmdb' | 'fanart' | 'ai';
		thumb: string;
		src: string; // the large view
		full?: string; // opened in a new tab
		lang?: string;
		width?: number;
		height?: number;
		likes?: number;
		mark?: string;
		body?: unknown; // PUT /artwork body; absent for the current Plex image
		gen?: Record<string, string>; // AI logo reference
		ai?: AILogo;
		offered?: string; // a logo Plex offers (not the current one): its agent, or ''
	};
	const sourceName = { plex: 'Plex', tmdb: 'TMDB', fanart: 'fanart.tv', ai: 'AI' } as const;

	// Smaller than the resolution check's minimum: would look pixelated too.
	const tooSmall = (w?: number, h?: number) => !!res && !!w && !!h && (w < res.min_width || h < res.min_height);
	// The candidate to highlight: the suggestion when the Plex image is low-res, else the best one.
	const highlighted = (source: 'tmdb' | 'fanart', key: string, first: boolean) => {
		if (!res?.low) return first ? 'best' : '';
		const s = res.suggestion;
		return s && s.source === source && (s.file_path === key || s.url === key) ? 'suggested' : '';
	};

	// Language filter of the TMDB / fanart.tv artwork, from the Settings page
	// (art_langs_{kind}: "fr,en,none", none = no text, empty = all). "Show all"
	// lifts it for this dialog only.
	let artLangs = $state<string[] | null>(null);
	let showAll = $state(false);
	$effect(() => {
		api<{ settings: Setting[] }>('GET', '/api/settings')
			.then((r) => {
				const v = r.settings.find((x) => x.key === `art_langs_${art.plexKind}`)?.value ?? '';
				artLangs = v ? v.split(',').map((l) => (l === 'none' ? '' : l)) : null;
			})
			.catch(() => {}); // no filter: show everything
	});
	const shownLang = (l: string | null | undefined) => showAll || !artLangs || artLangs.includes(l ?? '');
	const langLabel = (l: string) => l || 'no text';

	const tmdbAll = $derived(art.tmdbType ? (item.tmdb?.images[art.tmdbType] ?? []) : []);
	const fanartAll = $derived<LogoCandidate[]>(
		art.plexKind === 'logo' ? (item.fanart?.logos ?? []) : art.plexKind === 'square' ? (item.fanart?.squares ?? []) : []
	);
	const plexURL = (kind: string, w: number) =>
		`/api/items/${item.rating_key}/image/${kind}?w=${w}&v=${encodeURIComponent(item.scanned_at)}`;

	// AI logos: stored until applied. Only fetched for the logo dialog.
	let aiLogos = $state<AILogo[]>([]);
	const aiLogoOn = $derived(isLogo && !!aiStatus?.configured && !!aiStatus.models?.logo);
	$effect(() => {
		if (!aiLogoOn) return;
		api<{ logos: AILogo[] }>('GET', `/api/items/${item.rating_key}/ai/logos`).then((r) => (aiLogos = r.logos)).catch(() => {});
	});
	const aiLogoURL = (l: AILogo) => `/api/items/${item.rating_key}/ai/logos/${l.id}`;
	const logoOrigin = (l: AILogo) =>
		l.mode === 'poster'
			? `from the ${sourceName[l.source]} poster`
			: l.mode === 'translate'
				? `restyled from a ${sourceName[l.source]} logo`
				: `upscaled from ${sourceName[l.source]} ${l.source_width}×${l.source_height}`;
	const costText = (c: number) => (c > 0 ? ' · $' + (c < 0.01 ? c.toFixed(4) : c.toFixed(2)) : '');

	const groups = $derived.by(() => {
		const g: { id: Cand['source']; name: string; total: number; link?: string; items: Cand[] }[] = [];
		if (art.has && art.preview !== false) {
			const sz = art.plexKind === 'square' ? undefined : item.image_sizes?.[art.plexKind];
			g.push({ id: 'plex', name: 'Plex', total: 1, items: [{
				id: 'plex', source: 'plex', thumb: plexURL(art.plexKind, 400), src: plexURL(art.plexKind, 1600),
				width: sz?.width, height: sz?.height, gen: { source: 'plex' }
			}] });
		}
		// Logos Plex's agents offer (language and size unknown), in the same tab.
		const offered = isLogo ? (item.plex_logos ?? []) : [];
		if (offered.length) {
			const items: Cand[] = offered.map((c) => ({
				id: 'plex:' + c.id, source: 'plex', thumb: c.preview_url, src: c.url, full: c.url,
				offered: c.provider ?? '', body: logoBody(c)
			}));
			const cur = g.find((x) => x.id === 'plex');
			if (cur) {
				cur.items.push(...items);
				cur.total += items.length;
			} else g.push({ id: 'plex', name: 'Plex', total: items.length, items });
		}
		if (art.tmdbType && item.tmdb) {
			const big = art.tmdbType === 'logo' ? 'original' : 'w1280';
			g.push({ id: 'tmdb', name: 'TMDB', total: tmdbAll.length, items: tmdbAll.filter((im) => shownLang(im.lang)).map((im) => ({
				id: 'tmdb:' + im.file_path, source: 'tmdb', thumb: tmdbImage(im.file_path, art.tmdbType === 'backdrop' ? 'w300' : 'w185'),
				src: tmdbImage(im.file_path, big), full: tmdbImage(im.file_path, 'original'), lang: im.lang, width: im.width, height: im.height,
				mark: highlighted('tmdb', im.file_path, im === tmdbAll[0]),
				body: { kind: art.plexKind, file_path: im.file_path }, gen: { source: 'tmdb', file_path: im.file_path }
			})) });
		}
		if (item.fanart && (isLogo || art.plexKind === 'square')) {
			g.push({ id: 'fanart', name: 'fanart.tv', total: fanartAll.length, link: item.fanart.url, items: fanartAll.filter((c) => shownLang(c.lang)).map((c) => ({
				id: 'fanart:' + c.url, source: 'fanart', thumb: c.preview_url, src: c.url, full: c.url, lang: c.lang,
				width: c.width, height: c.height, likes: c.likes, mark: isLogo ? highlighted('fanart', c.url, false) : '',
				body: isLogo ? logoBody(c) : { kind: 'square', source: 'fanart', url: c.url }, gen: { source: 'fanart', url: c.url }
			})) });
		}
		if (aiLogoOn) {
			g.push({ id: 'ai', name: 'AI', total: aiLogos.length, items: aiLogos.map((l) => ({
				id: 'ai:' + l.id, source: 'ai', thumb: aiLogoURL(l), src: aiLogoURL(l), full: aiLogoURL(l),
				width: l.width, height: l.height, body: { kind: 'logo', source: 'ai', id: l.id }, ai: l
			})) });
		}
		return g;
	});
	const allCands = $derived(groups.flatMap((x) => x.items));

	let selectedId = $state<string | null>(null);
	const selected = $derived(allCands.find((c) => c.id === selectedId) ?? allCands[0] ?? null);

	// One provider at a time, so the dialog never scrolls. Opens on the first
	// provider with candidates.
	let tabId = $state<Cand['source'] | null>(null);
	const tab = $derived(
		groups.find((x) => x.id === tabId) ?? groups.find((x) => x.id !== 'plex' && x.items.length) ?? groups[0] ?? null
	);

	// Sets a thumbnail's src only when it scrolls into its carousel: providers
	// are not asked for images nobody sees.
	function lazy(img: HTMLImageElement, src: string) {
		const io = new IntersectionObserver(
			([e]) => {
				if (e.isIntersecting) {
					img.src = src;
					io.disconnect();
				}
			},
			{ root: img.closest('ul'), rootMargin: '0px 200px' }
		);
		io.observe(img);
		return {
			update(next: string) {
				src = next;
				if (img.getAttribute('src')) img.src = next;
			},
			destroy: () => io.disconnect()
		};
	}

	// Logo backdrop: black by default (how Plex shows logos), or the item's own
	// background / square art to check that the logo fits it.
	let logoBg = $state<'black' | 'white' | 'checker' | 'background' | 'square'>('black');
	const bgArt = $derived(
		item.has_background ? plexURL('background', 1600)
			: item.tmdb?.images.backdrop[0] ? tmdbImage(item.tmdb.images.backdrop[0].file_path, 'w1280') : ''
	);
	const squareArt = $derived(item.has_square_art ? plexURL('square', 1200) : (item.fanart?.squares[0]?.url ?? ''));
	const checker = 'background: repeating-conic-gradient(#9a9a9a 0 25%, #dcdcdc 0 50%) 0 0 / 20px 20px';
	const plainBg = (bg: typeof logoBg) => (bg === 'white' ? 'bg-white' : bg === 'checker' ? '' : 'bg-black');
	const thumbBg = $derived(isLogo ? plainBg(logoBg === 'white' || logoBg === 'checker' ? logoBg : 'black') : 'bg-night');

	async function apply(c: Cand) {
		const what = c.ai ? 'AI logo' : c.offered !== undefined ? 'logo Plex offers' : `${sourceName[c.source]} ${label}`;
		const extra = c.ai ? '\n\nCheck it first: an image model can change letters or details.' : '';
		const desc = c.offered !== undefined ? 'language and size unknown'
			: `${c.ai ? '' : langLabel(c.lang ?? '') + ', '}${c.width}×${c.height}`;
		if (await write('PUT', `/api/items/${item.rating_key}/artwork`, c.body,
			`Use this ${what} (${desc}) in Plex?${extra}`)) dialog?.close();
	}

	// genLogo asks for a logo: mode upscale (same logo, larger), translate (same
	// style, logoText) or poster (in the poster's style, logoText).
	let logoText = $state('');
	$effect(() => {
		logoText = item.tmdb?.target?.title || item.title;
	});
	let logoBusy = $state<string | null>(null);
	let logoError = $state<string | null>(null);
	let logoPreview = $state<string | null>(null); // what the model returned, when refused
	const lang = $derived(item.target_language || 'your language');
	const otherLang = (l?: string) => !!l && l !== item.target_language;
	const smallLogo = (w?: number, h?: number) => (res ? tooSmall(w, h) : (w ?? 0) < 800);
	const hasPosterRef = $derived(item.has_poster || !!item.tmdb?.images.poster.length);

	async function genLogo(body: Record<string, string>, busyKey: string) {
		if (body.mode !== 'upscale') body = { ...body, text: logoText };
		logoBusy = busyKey;
		logoError = null;
		logoPreview = null;
		try {
			const l = await api<AILogo>('POST', `/api/items/${item.rating_key}/ai/logo`, body);
			aiLogos = [l, ...aiLogos];
			selectedId = 'ai:' + l.id;
		} catch (e) {
			logoError = (e as Error).message;
			const pv = e instanceof ApiError ? e.body.preview : undefined;
			logoPreview = typeof pv === 'string' && pv.startsWith('data:image/png;base64,') ? pv : null;
		} finally {
			logoBusy = null;
		}
	}

	async function deleteAILogo(l: AILogo) {
		try {
			await api('DELETE', `/api/items/${item.rating_key}/ai/logos/${l.id}`);
			aiLogos = aiLogos.filter((x) => x.id !== l.id);
		} catch (e) {
			logoError = (e as Error).message;
		}
	}

	// Full-size viewer over everything, on a dark see-through layer.
	let zoomed = $state<Cand | null>(null);
	let zoomDialog = $state<HTMLDialogElement>();
	// Opening an image full size also selects it, so "Use in Plex" is ready on close.
	function zoom(c: Cand) {
		selectedId = c.id;
		zoomed = c;
		zoomDialog?.showModal();
	}
	// ←/→ (keys or on-screen arrows) in the full-size view: the previous / next
	// image of the same provider (wrapping), selected too, its thumbnail
	// scrolled into view.
	const zoomList = $derived(groups.find((g) => g.items.some((c) => c.id === zoomed?.id))?.items ?? []);
	function go(d: number) {
		const list = zoomList;
		if (list.length < 2) return;
		const i = list.findIndex((c) => c.id === zoomed?.id);
		const next = list[(i + d + list.length) % list.length];
		zoomed = next;
		selectedId = next.id;
		tabId = next.source;
		document.querySelector(`[data-cand="${CSS.escape(next.id)}"]`)?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
	}
	function step(e: KeyboardEvent) {
		const d = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0;
		if (!d) return;
		e.preventDefault();
		go(d);
	}

	const thumbW = { poster: 'w-24', background: 'w-48', logo: 'w-40', square: 'w-24' } as const;
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog bind:this={dialog} aria-labelledby="art-title" {onclose}
	onclick={(e) => e.target === dialog && !logoBusy && dialog?.close()}
	class="m-auto max-h-[calc(100vh-2rem)] flex-col open:flex w-[min(64rem,calc(100vw-2rem))] card-sticker bg-paper p-0 text-ink backdrop:bg-night/60">
	<div class="sticky top-0 z-10 flex items-center gap-3 border-b-3 border-line bg-sun px-4 py-2 text-on-fill">
		<h2 id="art-title" class="text-lg font-semibold">{art.label}</h2>
		<button class="ml-auto btn-sticker bg-card px-2.5 py-0.5 text-ink" aria-label="Close" onclick={() => dialog?.close()}>✕</button>
	</div>

	<!-- The selection stays in view; only the candidates below it scroll. -->
	<div class="shrink-0 space-y-3 p-4 pb-3">
		{#if isLogo}
			<div class="flex flex-wrap items-center gap-1.5" role="group" aria-label="Logo backdrop">
				<span class="text-xs text-muted">Backdrop:</span>
				{#each [['black', 'Black'], ['white', 'White'], ['checker', 'Transparency']] as [v, t] (v)}
					<button aria-pressed={logoBg === v} class="tab-sticker px-2.5 py-0.5 text-xs" onclick={() => (logoBg = v as typeof logoBg)}>{t}</button>
				{/each}
				{#if bgArt}<button aria-pressed={logoBg === 'background'} class="tab-sticker px-2.5 py-0.5 text-xs" onclick={() => (logoBg = 'background')}>Over the background</button>{/if}
				{#if squareArt}<button aria-pressed={logoBg === 'square'} class="tab-sticker px-2.5 py-0.5 text-xs" onclick={() => (logoBg = 'square')}>Over the square art</button>{/if}
			</div>
		{/if}

		<!-- The selection, large -->
		{#if selected}
			{#if isLogo && (logoBg === 'background' || logoBg === 'square')}
				<!-- the background fills the box, so its corner is the image's -->
				<div class="group relative mx-auto w-full overflow-hidden rounded-xl bg-black {logoBg === 'square' ? 'aspect-square max-w-[34vh]' : 'aspect-video max-w-[60vh]'}">
					<img src={logoBg === 'square' ? squareArt : bgArt} alt="" class="absolute inset-0 h-full w-full object-cover" />
					<img src={selected.src} alt="{sourceName[selected.source]} logo over the {logoBg === 'square' ? 'square art' : 'background'}"
						class="absolute inset-0 m-auto max-h-[40%] max-w-[60%] object-contain drop-shadow-lg" />
					{@render magnifier(selected)}
				</div>
			{:else}
				<div class="flex min-h-[20vh] items-center justify-center rounded-xl p-4 {isLogo ? plainBg(logoBg) : 'bg-night'}" style={isLogo && logoBg === 'checker' ? checker : undefined}>
					<!-- sized by the image itself, so the magnifier sits on its corner -->
					<div class="group relative">
						<img src={selected.src} alt="{sourceName[selected.source]} {label}" class="block max-h-[34vh] max-w-full object-contain" />
						{@render magnifier(selected)}
					</div>
				</div>
			{/if}

			<div class="flex flex-wrap items-center gap-2 text-sm">
				<span class="font-medium">{selected.offered !== undefined ? 'Offered by Plex' : selected.source === 'plex' ? 'In Plex' : sourceName[selected.source]}</span>
				<span class="text-muted">
					{#if selected.offered !== undefined}language unknown · size unknown{#if selected.offered} · {selected.offered}{/if}{/if}
					{#if selected.source !== 'plex' && !selected.ai}{langLabel(selected.lang ?? '')} ·{/if}
					{#if selected.width && selected.height}{sizeText({ width: selected.width, height: selected.height })}{/if}{#if selected.ai}{costText(selected.ai.cost)}{/if}
					{#if selected.likes !== undefined} · ♥ {selected.likes}{/if}
					{#if selected.mark} · {selected.mark}{/if}
				</span>
				{#if tooSmall(selected.width, selected.height)}<span class="text-warn">low-res</span>{/if}
				{#if selected.full}<a href={selected.full} target="_blank" rel="noopener" class="text-link hover:underline">full size ↗</a>{/if}
				<span class="ml-auto flex flex-wrap gap-2">
					{#if aiLogoOn && selected.gen && smallLogo(selected.width, selected.height)}
						<button class="btn-sticker bg-card px-2.5 py-1 text-ink" disabled={logoBusy !== null}
							onclick={() => genLogo({ mode: 'upscale', ...selected.gen }, 'up:' + selected.id)}>
							{logoBusy === 'up:' + selected.id ? 'Redrawing… (up to a minute)' : '✨ Upscale'}</button>
					{/if}
					{#if aiLogoOn && selected.gen && otherLang(selected.lang)}
						<button class="btn-sticker bg-card px-2.5 py-1 text-ink" disabled={logoBusy !== null || !logoText.trim()}
							onclick={() => genLogo({ mode: 'translate', ...selected.gen }, 'tr:' + selected.id)}>
							{logoBusy === 'tr:' + selected.id ? 'Restyling… (up to a minute)' : `✨ Make a ${lang} version`}</button>
					{/if}
					{#if selected.ai}
						{@const l = selected.ai}
						<button class="rounded-lg px-2 py-1 text-danger hover:bg-card" onclick={() => deleteAILogo(l)}>Delete</button>
					{/if}
					{#if selected.body}
						<button class="btn-sticker bg-grass px-3 py-1" disabled={busy} onclick={() => apply(selected)}>Use in Plex</button>
					{/if}
				</span>
			</div>
			{#if selected.ai}
				<p class="text-xs text-muted">
					<span class="badge-sticker bg-card px-1 text-ink">✨ AI-generated</span>
					{selected.ai.enlarged ? `enlarged ×${selected.ai.enlarged} · ` : ''}{logoOrigin(selected.ai)}
					· <span title={selected.ai.model}>{selected.ai.model.split('/').pop()}</span>
					{#if selected.ai.text}· <span class="text-ink">“{selected.ai.text}”: check the spelling</span>{/if}
				</p>
			{/if}
		{:else}
			<p class="rounded-xl border-2 border-dashed border-line p-6 text-center text-sm text-muted">
				{art.has ? 'In Plex, rescan to preview.' : 'Missing in Plex.'}
				{art.plexKind === 'square' ? ' TMDB has no square image.' : !item.tmdb ? ' Link the item to TMDB to see candidates.' : ''}
			</p>
		{/if}
		{#if writeError}<p class="text-sm text-danger" role="alert">{writeError}</p>{/if}
	</div>

	<div class="min-h-0 flex-1 space-y-3 overflow-y-auto border-t-3 border-line p-4 pt-3">
		{#if groups.length}
			<div class="flex flex-wrap items-center gap-1.5" role="tablist" aria-label="Providers">
				{#each groups as g (g.id)}
					<button role="tab" aria-selected={g.id === tab?.id}
						class="tab-sticker px-3 py-0.5 text-sm" onclick={() => (tabId = g.id)}>
						{g.name}{#if g.id !== 'plex' || g.items.some((c) => c.offered !== undefined)}<span class="ml-1 opacity-70">{g.items.length < g.total ? `${g.items.length}/${g.total}` : g.total}</span>{/if}
					</button>
				{/each}
				{#if tab?.link}<a href={tab.link} target="_blank" rel="noopener" class="text-xs text-link hover:underline">{tab.name} ↗</a>{/if}
				{#if artLangs && (tab?.id === 'tmdb' || tab?.id === 'fanart')}
					<span class="ml-auto text-xs text-muted">
						{showAll ? 'All languages' : artLangs.map(langLabel).join(', ')} ·
						<button class="text-link hover:underline" onclick={() => (showAll = !showAll)}>{showAll ? 'filter' : 'show all'}</button> ·
						<a href="/settings" class="text-link hover:underline">Settings</a>
					</span>
				{/if}
			</div>
		{/if}

		<!-- The active provider's candidates -->
		{#if tab}
			{#if tab.items.length}
				<ul class="flex gap-3 overflow-x-auto pb-2" aria-label="{tab.name} {label}s">
					{#each tab.items as c (c.id)}
						<li class="{thumbW[art.plexKind]} shrink-0">
							<button data-cand={c.id} class="group relative block w-full cursor-zoom-in" aria-pressed={c.id === selected?.id} title="View full size" onclick={() => zoom(c)}>
								{@render zoomIcon('right-1.5 top-1.5 size-7')}
								<img use:lazy={c.thumb} alt="{sourceName[c.source]} {label}" style={isLogo && logoBg === 'checker' ? checker : undefined}
									class="{art.box} w-full rounded border-3 object-contain {thumbBg}
										{c.id === selected?.id ? 'border-sun' : c.mark ? 'border-ok' : c.ai ? 'border-dashed border-link' : 'border-line'}" />
							</button>
							<div class="mt-1 text-xs text-muted">
								{#if c.ai}{c.width}×{c.height}{costText(c.ai.cost)}{:else if c.offered !== undefined}<span title={c.offered || undefined}>offered · {candSize(c)}</span>{:else if c.source === 'plex'}{c.width ? `in Plex · ${c.width}×${c.height}` : 'in Plex'}{:else}{langLabel(c.lang ?? '')} · {c.width}×{c.height}{/if}{c.mark ? ` · ${c.mark}` : ''}
								{#if tooSmall(c.width, c.height)}<span class="text-warn"> · low-res</span>{/if}
							</div>
						</li>
					{/each}
				</ul>
			{:else if tab.id !== 'ai'}
				<p class="text-xs text-muted">{tab.total ? 'None in the selected languages.' : `None on ${tab.name}.`}</p>
			{/if}
		{/if}
		{#if art.tmdbType && !item.tmdb}
			<p class="text-xs text-muted">Link the item to TMDB to compare.</p>
		{/if}
		{#if art.plexKind === 'square' && !item.fanart}
			<p class="text-xs text-muted">Used by the Plex mobile apps. TMDB has no square image; fanart.tv is looked up when an item lacks a logo or square art.</p>
		{/if}

		{#if tab?.id === 'ai'}
			<div class="rounded-xl border-2 border-dashed border-link p-3 text-sm">
				<h3 class="font-medium">✨ New logo with AI</h3>
				<p class="mt-0.5 text-xs text-muted">
					Select a logo in another tab to upscale it or make a {lang} version. Made by AI: compare with the reference before using one, an image model can change letters or details.
				</p>
				<div class="mt-2 flex flex-wrap items-end gap-2">
					<label class="text-xs text-muted">Text for new logos ({lang})
						<input class="input-sticker mt-0.5 block w-72 max-w-full px-2 py-0.5 text-sm text-ink" maxlength="80" bind:value={logoText} />
					</label>
					{#if hasPosterRef}
						<button class="btn-sticker bg-card px-2.5 py-1 text-ink" disabled={logoBusy !== null || !logoText.trim()}
							title="Designs a title logo in the style of the poster"
							onclick={() => genLogo({ mode: 'poster', source: item.has_poster ? 'plex' : 'tmdb',
								file_path: item.has_poster ? '' : (item.tmdb?.images.poster[0]?.file_path ?? '') }, 'poster')}>
							{logoBusy === 'poster' ? 'Designing… (up to a minute)' : '✨ Create from the poster'}</button>
					{/if}
				</div>
				{#if logoError}
					<p class="mt-2 text-xs text-danger" role="alert">✨ {logoError}</p>
					{#if logoPreview}
						<figure class="mt-1">
							<img src={logoPreview} alt="What the model returned" class="max-h-40 max-w-full rounded border-2 border-dashed border-danger" />
							<figcaption class="text-xs text-muted">What the model returned (not saved).</figcaption>
						</figure>
					{/if}
				{/if}
			</div>
		{/if}
	</div>
</dialog>

<!-- The magnifier cue, shown on hover; the button around the image opens it full size. -->
{#snippet zoomIcon(pos: string)}
	<span class="pointer-events-none absolute {pos} flex items-center justify-center rounded-full bg-black/60 text-white shadow ring-2 ring-white/80 opacity-0 transition group-hover:opacity-100 group-focus-visible:opacity-100">
		<svg viewBox="0 0 24 24" class="size-1/2" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" aria-hidden="true">
			<circle cx="10.5" cy="10.5" r="6.5" /><path d="m15.5 15.5 5 5M10.5 7.5v6M7.5 10.5h6" />
		</svg>
	</span>
{/snippet}

{#snippet magnifier(c: Cand)}
	<button class="group absolute inset-0 z-10 cursor-zoom-in" aria-label="View full size" title="View full size" onclick={() => zoom(c)}>
		{@render zoomIcon('right-2 top-2 size-9')}
	</button>
{/snippet}

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog bind:this={zoomDialog} aria-label="Full-size image" onclose={() => (zoomed = null)} onkeydown={step} onclick={() => zoomDialog?.close()}
	class="m-0 h-full max-h-none w-full max-w-none cursor-zoom-out bg-transparent p-0 backdrop:bg-black/85">
	{#if zoomed}
		{@const full = zoomed.full ?? zoomed.src}
		<div class="flex h-full w-full items-center justify-center p-6">
			<!-- logos keep the backdrop chosen in the dialog: transparency on the dark layer looks odd -->
			{#if isLogo && (logoBg === 'background' || logoBg === 'square')}
				<div class="relative overflow-hidden rounded-xl bg-black {logoBg === 'square'
					? 'aspect-square w-[min(100%,calc(100vh-3rem))]' : 'aspect-video w-[min(100%,calc((100vh-3rem)*16/9))]'}">
					<img src={logoBg === 'square' ? squareArt : bgArt} alt="" class="absolute inset-0 h-full w-full object-cover" />
					<img src={full} alt="{sourceName[zoomed.source]} logo over the {logoBg === 'square' ? 'square art' : 'background'}, full size"
						class="absolute inset-0 m-auto max-h-[40%] max-w-[60%] object-contain drop-shadow-lg" />
				</div>
			{:else}
				<img src={full} alt="{sourceName[zoomed.source]} {label}, full size" style={isLogo && logoBg === 'checker' ? checker : undefined}
					class="max-h-full max-w-full object-contain {isLogo ? `rounded-xl p-6 ${plainBg(logoBg)}` : ''}" />
			{/if}
		</div>
		<button class="fixed right-4 top-4 btn-sticker bg-card px-2.5 py-0.5 text-ink" aria-label="Close">✕</button>
		{#if zoomList.length > 1}
			<!-- stopPropagation: a click elsewhere on the layer closes it -->
			{#each [{ d: -1, side: 'left-3', name: 'Previous image', glyph: '‹' }, { d: 1, side: 'right-3', name: 'Next image', glyph: '›' }] as { d, side, name, glyph } (d)}
				<button class="fixed {side} top-1/2 flex size-12 -translate-y-1/2 items-center justify-center rounded-full bg-black/60 pb-1 text-4xl leading-none text-white ring-2 ring-white/80 hover:bg-black/80"
					aria-label={name} onclick={(e) => (e.stopPropagation(), go(d))}>{glyph}</button>
			{/each}
		{/if}
	{/if}
</dialog>

