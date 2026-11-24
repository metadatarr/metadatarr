<script lang="ts">
	import {
		api,
		ApiError,
		logoBody,
		minText,
		scoreClass,
		sizeText,
		sourceLabel,
		tmdbImage,
		type AIDraft,
		type AILogo,
		type AIStatus,
		type ItemDetail,
		type ItemView,
		type LogoCandidate,
		type Resolution,
		type TMDBImage
	} from '#lib/api.ts';
	import MatchPanel from '#lib/components/MatchPanel.svelte';
	import PlexLink from '#lib/components/PlexLink.svelte';
	import TmdbLink from '#lib/components/TmdbLink.svelte';

	// The item's Plex metadata, TMDB counterpart and checks (item page).
	// onchanged runs after a match or an edit in Plex, so the parent reloads.
	let { item, onchanged }: { item: ItemDetail; onchanged: (updated?: ItemView) => void } = $props();

	let matching = $state(false);
	let busy = $state(false);

	// In-page confirmation: the browser can silence window.confirm() until a reload (#75).
	let ask = $state<{ question: string; resolve: (ok: boolean) => void } | null>(null);
	let askDialog: HTMLDialogElement;
	function confirmWrite(question: string) {
		return new Promise<boolean>((resolve) => {
			ask = { question, resolve };
			askDialog.showModal();
		});
	}
	function answer(ok: boolean) {
		ask?.resolve(ok);
		ask = null;
		askDialog.close();
	}
	let writeError = $state<string | null>(null);
	let editing = $state(false);
	let draft = $state<Record<string, string>>({});

	function linked(u: ItemView) {
		matching = false;
		onchanged(u);
	}

	// write sends one change to Plex after a confirmation; true when it was saved.
	async function write(method: string, path: string, body: unknown, question: string) {
		if (!(await confirmWrite(question))) return false;
		busy = true;
		writeError = null;
		try {
			await api(method, path, body);
			onchanged();
			return true;
		} catch (e) {
			writeError = (e as Error).message;
			return false;
		} finally {
			busy = false;
		}
	}

	const applyArt = (a: Art, im: TMDBImage) =>
		write('PUT', `/api/items/${item.rating_key}/artwork`, { kind: a.plexKind, file_path: im.file_path },
			`Use this TMDB ${a.label.toLowerCase()} (${im.lang || 'no text'}, ${im.width}×${im.height}) in Plex?`);

	const applyFanart = (c: LogoCandidate) =>
		write('PUT', `/api/items/${item.rating_key}/artwork`, logoBody(c),
			`Use this fanart.tv logo (${c.lang || 'no text'}, ${c.width}×${c.height}) in Plex?`);

	const applySquare = (c: LogoCandidate) =>
		write('PUT', `/api/items/${item.rating_key}/artwork`, { kind: 'square', source: 'fanart', url: c.url },
			`Use this fanart.tv square art (${c.lang || 'no text'}, ${c.width}×${c.height}) in Plex?`);

	// The suggested sharper image of a low-resolution Plex image (TMDB or fanart.tv).
	const applySuggestion = (a: Art, c: LogoCandidate) =>
		c.source === 'fanart'
			? applyFanart(c)
			: applyArt(a, { type: a.tmdbType!, file_path: c.file_path ?? '', lang: c.lang, width: c.width, height: c.height, vote: c.vote });

	// Smaller than the resolution check's minimum: would look pixelated too.
	const tooSmall = (res: Resolution | undefined, w: number, h: number) =>
		!!res && (w < res.min_width || h < res.min_height);
	// The candidate to highlight: the suggestion when the Plex image is low-res, else the best one.
	const highlighted = (res: Resolution | undefined, source: 'tmdb' | 'fanart', key: string, first: boolean) => {
		if (!res?.low) return first ? 'best' : '';
		const s = res.suggestion;
		return s && s.source === source && (s.file_path === key || s.url === key) ? 'suggested' : '';
	};

	// AI drafts (OpenRouter): fill the edit input only; saving is the usual "Save to Plex".
	const aiFields = ['title', 'summary', 'tagline'];
	let aiStatus = $state<AIStatus | null>(null);
	let aiDrafts = $state<Record<string, AIDraft>>({});
	let aiBusy = $state<string | null>(null);
	let aiError = $state<Record<string, string>>({});
	$effect(() => {
		api<AIStatus>('GET', '/api/ai/status').then((st) => (aiStatus = st)).catch(() => (aiStatus = null));
	});

	async function aiDraft(field: string, opts: { web?: boolean; regenerate?: boolean } = {}) {
		aiBusy = field;
		aiError[field] = '';
		try {
			const d = await api<AIDraft>('POST', `/api/items/${item.rating_key}/ai/text`, { field, ...opts });
			aiDrafts[field] = d;
			if (!d.not_found) draft[field] = d.text;
		} catch (e) {
			aiError[field] = (e as Error).message;
		} finally {
			aiBusy = null;
		}
	}

	// AI logos: a low-resolution logo redrawn larger by the logo model. Applying
	// one uploads it to Plex like any other artwork change.
	let aiLogos = $state<AILogo[]>([]);
	let logoBusy = $state<string | null>(null); // the source being redrawn
	let logoError = $state<string | null>(null);
	let logoPreview = $state<string | null>(null); // what the model returned, when refused
	const aiLogoOn = $derived(!!aiStatus?.configured && !!aiStatus.models?.logo);
	$effect(() => {
		const key = item.rating_key;
		if (!aiStatus?.configured || item.type === 'season') return;
		api<{ logos: AILogo[] }>('GET', `/api/items/${key}/ai/logos`).then((r) => (aiLogos = r.logos)).catch(() => {});
	});

	// The text of translated and poster logos: the title in the library's language.
	let logoText = $state('');
	$effect(() => {
		logoText = item.tmdb?.target?.title || item.title;
	});
	const lang = $derived(item.target_language || 'your language');
	// Another language than the library's (a textless logo fits any language).
	const otherLang = (l: string) => !!l && l !== item.target_language;
	const hasPosterRef = $derived(item.has_poster || !!item.tmdb?.images.poster.length);

	// genLogo asks for a logo: mode upscale (same logo, larger), translate (same
	// style, logoText) or poster (in the poster's style, logoText).
	async function genLogo(body: Record<string, string>, busyKey: string) {
		if (body.mode !== 'upscale') body = { ...body, text: logoText };
		logoBusy = busyKey;
		logoError = null;
		logoPreview = null;
		try {
			const l = await api<AILogo>('POST', `/api/items/${item.rating_key}/ai/logo`, body);
			aiLogos = [l, ...aiLogos];
		} catch (e) {
			logoError = (e as Error).message;
			const pv = e instanceof ApiError ? e.body.preview : undefined;
			logoPreview = typeof pv === 'string' && pv.startsWith('data:image/png;base64,') ? pv : null;
		} finally {
			logoBusy = null;
		}
	}

	const applyAILogo = (l: AILogo) =>
		write('PUT', `/api/items/${item.rating_key}/artwork`, { kind: 'logo', source: 'ai', id: l.id },
			`Use this AI logo (${l.width}×${l.height}${l.text ? `, “${l.text}”` : ''}) in Plex?\n\nCheck it first: an image model can change letters or details.`);

	async function deleteAILogo(l: AILogo) {
		try {
			await api('DELETE', `/api/items/${item.rating_key}/ai/logos/${l.id}`);
			aiLogos = aiLogos.filter((x) => x.id !== l.id);
		} catch (e) {
			logoError = (e as Error).message;
		}
	}

	const aiLogoURL = (l: AILogo) => `/api/items/${item.rating_key}/ai/logos/${l.id}`;
	// A candidate worth redrawing: under the logo check's minimum (800 px wide by default).
	const smallLogo = (res: Resolution | undefined, w: number, h: number) => (res ? tooSmall(res, w, h) : w < 800);
	const sourceName = { plex: 'Plex', tmdb: 'TMDB', fanart: 'fanart.tv' } as const;
	const logoOrigin = (l: AILogo) =>
		l.mode === 'poster'
			? `from the ${sourceName[l.source]} poster`
			: l.mode === 'translate'
				? `restyled from a ${sourceName[l.source]} logo`
				: `upscaled from ${sourceName[l.source]} ${l.source_width}×${l.source_height}`;

	const basisText = (d: AIDraft) =>
		d.basis === 'translation'
			? `Translated from TMDB (${d.source_lang})`
			: d.basis === 'web'
				? d.unverified ? 'From a web search, unverified: no source cited' : 'From a web search'
				: 'From the metadata only, low confidence: check it';
	const costText = (c: number) => (c > 0 ? ' · $' + (c < 0.01 ? c.toFixed(4) : c.toFixed(2)) : '');

	function startEdit() {
		draft = Object.fromEntries(textRows.map((r) => [r.key, r.plex]));
		aiDrafts = {};
		aiError = {};
		editing = true;
	}

	async function saveText() {
		const fields = Object.fromEntries(textRows.filter((r) => draft[r.key] !== r.plex).map((r) => [r.key, draft[r.key]]));
		const n = Object.keys(fields).length;
		if (n === 0 || (await write('PATCH', `/api/items/${item.rating_key}`, { fields }, `Save ${n} field${n > 1 ? 's' : ''} to Plex?`))) {
			editing = false;
		}
	}

	const norm = (s: string | undefined) => (s ?? '').toLowerCase().replace(/[^\p{L}\p{N}]+/gu, ' ').trim();
	const typeLabel: Record<string, string> = { movie: 'Movie', show: 'TV show', season: 'Season', collection: 'Collection' };
	const resultIcon = { pass: '✓', fail: '✗', na: '–' };
	const resultClass = { pass: 'text-ok', fail: 'text-danger', na: 'text-muted' };
	const warned = (c: { result: string; severity?: string }) => c.result === 'fail' && c.severity === 'warning';

	const target = $derived(item.tmdb?.target ?? null);
	// TMDB side of each text field: target-language translation, else TMDB's own text.
	const textRows = $derived(
		item
			? [
					{ key: 'title', label: 'Title', plex: item.title, tmdb: target?.title || item.tmdb?.title || '' },
					{ key: 'original_title', label: 'Original title', plex: item.original_title, tmdb: item.tmdb?.original_title ?? '' },
					{ key: 'summary', label: 'Summary', plex: item.summary, tmdb: target?.overview ?? '' },
					{ key: 'tagline', label: 'Tagline', plex: item.tagline, tmdb: target?.tagline ?? '' },
					{ key: 'year', label: 'Year', plex: item.year ? String(item.year) : '', tmdb: item.tmdb?.year ? String(item.tmdb.year) : '' }
				].filter((r) => item?.type !== 'season' || r.label === 'Title' || r.label === 'Summary')
			: []
	);

	// tmdbType is absent for square art: TMDB has no square image.
	type Art = { label: string; plexKind: 'poster' | 'background' | 'logo' | 'square'; has: boolean; preview?: boolean; tmdbType?: 'poster' | 'backdrop' | 'logo'; box: string; thumb: string };
	const artRows = $derived<Art[]>(
		item
			? ([
					{ label: 'Poster', plexKind: 'poster', has: item.has_poster, tmdbType: 'poster', box: 'aspect-[2/3] max-w-40', thumb: 'w-24' },
					{ label: 'Background', plexKind: 'background', has: item.has_background, tmdbType: 'backdrop', box: 'aspect-video max-w-72', thumb: 'w-48' },
					{ label: 'Logo', plexKind: 'logo', has: item.has_logo, preview: item.logo_preview, tmdbType: 'logo', box: 'aspect-[5/2] max-w-72', thumb: 'w-40' },
					{ label: 'Square background', plexKind: 'square', has: item.has_square_art, box: 'aspect-square max-w-40', thumb: 'w-24' }
				] as Art[]).filter((a) => item?.type !== 'season' || a.plexKind === 'poster')
			: []
	);

	// Language filter of the TMDB / fanart.tv artwork ('' = no text). null shows
	// every language. Kept in the browser, so it applies to every item page.
	const LANGS_KEY = 'metadatarr.artLangs';
	function readLangs(): string[] | null {
		try {
			const v = JSON.parse(localStorage.getItem(LANGS_KEY) ?? 'null');
			return Array.isArray(v) && v.length && v.every((l) => typeof l === 'string') ? v : null;
		} catch {
			return null; // storage unavailable or corrupt: show everything
		}
	}
	let artLangs = $state<string[] | null>(readLangs());
	function setLangs(v: string[] | null) {
		artLangs = v && v.length ? v : null;
		try {
			if (artLangs) localStorage.setItem(LANGS_KEY, JSON.stringify(artLangs));
			else localStorage.removeItem(LANGS_KEY);
		} catch {
			// storage unavailable: the filter lasts for this page only
		}
	}
	const toggleLang = (l: string) =>
		setLangs(artLangs?.includes(l) ? artLangs.filter((x) => x !== l) : [...(artLangs ?? []), l]);
	const shownLang = (l: string | null | undefined) => !artLangs || artLangs.includes(l ?? '');
	const langLabel = (l: string) => l || 'no text';
	// Languages of the provider artwork on this page, with counts. Selected
	// languages absent here stay listed, so they can be turned off.
	const langCounts = $derived.by(() => {
		const n = new Map<string, number>();
		for (const a of artRows) for (const im of a.tmdbType ? (item.tmdb?.images[a.tmdbType] ?? []) : []) n.set(im.lang ?? '', (n.get(im.lang ?? '') ?? 0) + 1);
		if (item.type !== 'season') for (const c of item.fanart?.logos ?? []) n.set(c.lang ?? '', (n.get(c.lang ?? '') ?? 0) + 1);
		for (const l of artLangs ?? []) if (!n.has(l)) n.set(l, 0);
		const rank = (l: string) => (l === item.target_language ? 0 : l === '' ? 1 : 2);
		return [...n].sort(([a], [b]) => rank(a) - rank(b) || a.localeCompare(b));
	});
	const hiddenText = (shown: number, all: number) => (shown < all ? ` · ${all - shown} hidden by the language filter` : '');

	const guidLink = (g: string) => {
		const [scheme, id] = g.split('://');
		switch (scheme) {
			case 'tmdb':
				return item?.type === 'show' ? `https://www.themoviedb.org/tv/${id}` : `https://www.themoviedb.org/movie/${id}`;
			case 'imdb':
				return `https://www.imdb.com/title/${id}/`;
			case 'tvdb':
				return `https://thetvdb.com/dereferrer/${item?.type === 'show' ? 'series' : 'movie'}/${id}`;
		}
		return '';
	};
</script>

<div class="mt-2 flex flex-wrap items-start justify-between gap-4">
	<div>
		<h1 class="text-3xl font-bold">
			{item.type === 'season' ? item.title || `Season ${item.season_index}` : item.title}
			{#if item.year}<span class="font-normal text-muted">({item.year})</span>{/if}
		</h1>
		<p class="mt-1 text-sm text-muted">
			{typeLabel[item.type]} · checked in <span class="font-medium text-ink">{item.target_language || 'no language'}</span>
		</p>
	</div>
	<span class="rounded-xl px-3 py-1 text-lg font-semibold {scoreClass(item.score)}" title="Health score">
		{item.score === null ? '—' : `${Math.round(item.score)}%`}
	</span>
</div>

<!-- TMDB link -->
<section class="mt-6 flex flex-wrap items-center gap-3 card-sticker p-4 text-sm">
	<span class="text-muted">TMDB:</span>
	{#if item.link.status === 'linked'}
		<span class="text-ok">linked{item.link.source === 'manual' ? ' (manual)' : ` (${item.link.source})`}</span>
		<span class="font-medium">{item.tmdb?.title ?? `TMDB ${item.link.id}`}</span>
		<TmdbLink href={item.link.url ?? ''} />
	{:else if item.link.status === 'suggested'}
		<span class="text-warn">{item.link.candidates?.length ?? 0} candidates to confirm</span>
	{:else if item.link.status === 'unmatched'}
		<span class="text-danger">no match found</span>
	{:else}
		<span class="text-ink">not linked yet</span>
	{/if}
	<PlexLink ratingKey={item.rating_key} type={item.type} />
	{#if item.type !== 'season'}
		<button class="ml-auto btn-sticker bg-card text-ink px-2.5 py-1"
			onclick={() => (matching = !matching)}>
			{matching ? 'Close' : item.link.status === 'linked' ? 'Change match' : 'Match'}
		</button>
	{/if}
	{#if matching}
		<div class="w-full">
			<MatchPanel item={item as unknown as ItemView} onchange={linked} />
		</div>
	{/if}
</section>

<!-- Artwork -->
<section class="mt-6">
	<h2 class="text-lg font-semibold">Artwork</h2>
	<p class="mt-1 text-xs text-muted">
		Plex on the left. On the right, every TMDB image (and fanart.tv logo), the best match for {item.target_language || 'any language'} first.
	</p>
	{#if langCounts.length}
		<div class="mt-2 flex flex-wrap items-center gap-1.5" role="group" aria-label="Artwork languages">
			<span class="text-xs text-muted">Languages:</span>
			<button aria-pressed={!artLangs} class="tab-sticker px-2.5 py-0.5 text-xs" onclick={() => setLangs(null)}>All</button>
			{#each langCounts as [l, n] (l)}
				<button aria-pressed={!!artLangs?.includes(l)} class="tab-sticker px-2.5 py-0.5 text-xs"
					title={l === item.target_language ? "The library's language" : undefined}
					onclick={() => toggleLang(l)}>
					{langLabel(l)}<span class="ml-1 opacity-70">{n}</span>
				</button>
			{/each}
		</div>
	{/if}
	{#if writeError}<p class="mt-2 text-sm text-danger" role="alert">{writeError}</p>{/if}
	<div class="mt-3 space-y-5">
		{#each artRows as a (a.label)}
			{@const all = a.tmdbType ? (item.tmdb?.images[a.tmdbType] ?? []) : []}
			{@const vis = all.filter((im) => shownLang(im.lang))}
			{@const res = a.plexKind === 'square' ? undefined : item.resolution?.[a.plexKind]}
			{@const size = a.plexKind === 'square' ? undefined : item.image_sizes?.[a.plexKind]}
			<div>
				<h3 class="text-sm text-muted">{a.label}</h3>
				<div class="mt-1.5 flex gap-3 sm:gap-6">
					<div class="w-1/3 max-w-72 shrink-0">
						{#if a.has && a.preview === false}
							<div class="{a.box} flex w-full items-center justify-center rounded border-2 border-dashed border-ok p-2 text-center text-xs text-ok">
								in Plex · rescan to preview
							</div>
						{:else if a.has}
							<!-- v= busts the browser cache after an edit (scanned_at changes) -->
							<img src="/api/items/{item.rating_key}/image/{a.plexKind}?w=400&v={encodeURIComponent(item.scanned_at)}"
								alt="Plex {a.label.toLowerCase()}" loading="lazy" class="{a.box} w-full rounded bg-paper object-contain" />
						{:else}
							<div class="{a.box} flex w-full items-center justify-center rounded border border-dashed border-danger text-xs text-danger">
								missing in Plex
							</div>
						{/if}
						{#if a.plexKind === 'logo' && aiLogoOn}
							<div class="mt-1.5 text-xs">
								<label class="block text-muted" for="logo-text">Text for new logos ({lang})</label>
								<input id="logo-text" class="input-sticker mt-0.5 w-full px-2 py-0.5 text-xs" maxlength="80" bind:value={logoText} />
								{#if !a.has && hasPosterRef}
									<button class="mt-1 btn-sticker bg-card px-2 py-0.5 text-xs text-ink" disabled={logoBusy !== null || !logoText.trim()}
										title="Designs a title logo in the style of the poster"
										onclick={() => genLogo({ mode: 'poster', source: item.has_poster ? 'plex' : 'tmdb',
											file_path: item.has_poster ? '' : (item.tmdb?.images.poster[0]?.file_path ?? '') }, 'poster')}>
										{logoBusy === 'poster' ? 'Designing… (up to a minute)' : '✨ Create from the poster'}</button>
								{:else if a.has && a.preview !== false}
									<button class="mt-1 block rounded-lg px-1 py-0.5 text-link hover:bg-paper" disabled={logoBusy !== null || !logoText.trim()}
										title="Same style as the Plex logo, with the text above"
										onclick={() => genLogo({ mode: 'translate', source: 'plex' }, 'plex-tr')}>
										{logoBusy === 'plex-tr' ? 'Restyling…' : `✨ Make a ${lang} version`}</button>
								{/if}
							</div>
						{/if}
						{#if a.has && res?.low}
							<div class="mt-1.5 rounded-md border-2 border-sun bg-sun/30 p-2 text-xs text-warn" role="note">
								<p><span aria-hidden="true">⚠</span> {sizeText(res)}, below {minText(res)}: may look pixelated.</p>
								{#if res.suggestion}
									{@const sg = res.suggestion}
									<p class="mt-1 text-ink">
										Suggested: {sourceLabel[sg.source]} {a.label.toLowerCase()}, {sg.lang || 'no text'}, {sizeText(sg)}.
									</p>
									<button class="mt-1 btn-sticker bg-grass px-2 py-0.5 text-xs" disabled={busy}
										onclick={() => applySuggestion(a, sg)}>Use the suggestion</button>
								{:else}
									<p class="mt-1 text-ink">No sharper image on TMDB{a.plexKind === 'logo' ? ' or fanart.tv' : ''}.</p>
								{/if}
								{#if a.plexKind === 'logo' && aiLogoOn}
									<button class="mt-1.5 btn-sticker bg-card px-2 py-0.5 text-xs text-ink" disabled={logoBusy !== null}
										onclick={() => genLogo({ mode: 'upscale', source: 'plex' }, 'plex')}>
										{logoBusy === 'plex' ? 'Redrawing… (up to a minute)' : '✨ Upscale with AI'}</button>
								{/if}
							</div>
						{:else if a.has && size}
							<p class="mt-1 text-xs text-muted">{sizeText(size)}</p>
						{/if}
					</div>
					<div class="min-w-0 flex-1">
						{#if !a.tmdbType}
							{@const sq = item.fanart?.squares ?? []}
							{#if sq.length}
								<ul class="flex gap-3 overflow-x-auto pb-2" aria-label="fanart.tv square art">
									{#each sq as c, i (c.url)}
										<li class="{a.thumb} shrink-0">
											<a href={c.url} target="_blank" rel="noopener" class="block">
												<img src={c.preview_url} alt="fanart.tv square art {i + 1}" loading="lazy"
													class="{a.box} w-full rounded border-2 border-line bg-night object-contain" />
											</a>
											<div class="mt-1 text-xs text-muted">{c.lang || 'no text'} · {c.width}×{c.height} · ♥ {c.likes}</div>
											<button class="mt-1 btn-sticker bg-card px-2 py-0.5 text-xs text-ink" disabled={busy}
												onclick={() => applySquare(c)}>Use in Plex</button>
										</li>
									{/each}
								</ul>
								<p class="text-xs text-muted">
									{sq.length} on <a href={item.fanart?.url} target="_blank" rel="noopener" class="text-link hover:underline">fanart.tv ↗</a>
								</p>
							{:else}
								<p class="text-xs text-muted">
									Used by the Plex mobile apps. TMDB has no square image{item.fanart
										? ', and fanart.tv has none for this item'
										: '; fanart.tv is looked up when an item lacks a logo or square art'}.
								</p>
							{/if}
						{:else if all.length && !vis.length}
							<div class="{a.box} flex w-full items-center justify-center rounded border-2 border-dashed border-line p-2 text-center text-xs text-muted">
								none in the selected languages ({all.length} hidden)
							</div>
						{:else if all.length}
							<ul class="flex gap-3 overflow-x-auto pb-2" aria-label="TMDB {a.label.toLowerCase()}s">
								{#each vis as im, i (im.file_path)}
									{@const mark = highlighted(res, 'tmdb', im.file_path, im === all[0])}
									<li class="{a.thumb} shrink-0">
										<a href={tmdbImage(im.file_path, 'original')} target="_blank" rel="noopener" class="block">
											<img src={tmdbImage(im.file_path, a.tmdbType === 'backdrop' ? 'w300' : 'w185')} alt="TMDB {a.label.toLowerCase()} {i + 1}"
												loading="lazy" class="{a.box} w-full rounded border-2 {mark ? 'border-ok' : 'border-line'} bg-night object-contain" />
										</a>
										<div class="mt-1 text-xs text-muted">
											{im.lang || 'no text'} · {im.width}×{im.height}{mark ? ` · ${mark}` : ''}
											{#if tooSmall(res, im.width, im.height)}<span class="text-warn"> · low-res</span>{/if}
										</div>
										<button class="mt-1 btn-sticker bg-card px-2 py-0.5 text-xs text-ink" disabled={busy}
											onclick={() => applyArt(a, im)}>Use in Plex</button>
										{#if a.plexKind === 'logo' && aiLogoOn && smallLogo(res, im.width, im.height)}
											<button class="mt-1 block rounded-lg px-1 py-0.5 text-xs text-link hover:bg-paper" disabled={logoBusy !== null}
												onclick={() => genLogo({ mode: 'upscale', source: 'tmdb', file_path: im.file_path }, im.file_path)}>
												{logoBusy === im.file_path ? 'Redrawing…' : '✨ Upscale'}</button>
										{/if}
										{#if a.plexKind === 'logo' && aiLogoOn && otherLang(im.lang)}
											<button class="mt-1 block rounded-lg px-1 py-0.5 text-xs text-link hover:bg-paper" disabled={logoBusy !== null || !logoText.trim()}
												onclick={() => genLogo({ mode: 'translate', source: 'tmdb', file_path: im.file_path }, 'tr' + im.file_path)}>
												{logoBusy === 'tr' + im.file_path ? 'Restyling…' : `✨ In ${lang}`}</button>
										{/if}
									</li>
								{/each}
							</ul>
							<p class="text-xs text-muted">{all.length} on TMDB{hiddenText(vis.length, all.length)}</p>
						{:else if item.tmdb}
							<div class="{a.box} flex w-full items-center justify-center rounded border-2 border-dashed border-line text-xs text-muted">
								none on TMDB
							</div>
						{:else}
							<div class="{a.box} flex w-full items-center justify-center rounded border-2 border-dashed border-line p-2 text-center text-xs text-muted">
								link to TMDB to compare
							</div>
						{/if}
						{#if a.plexKind === 'logo' && item.fanart}
							{@const fa = item.fanart}
							{@const faVis = fa.logos.filter((c) => shownLang(c.lang))}
							{#if fa.logos.length && !faVis.length}
								<p class="mt-2 text-xs text-muted">
									{fa.logos.length} on <a href={fa.url} target="_blank" rel="noopener" class="text-link hover:underline">fanart.tv ↗</a>, none in the selected languages.
								</p>
							{:else if fa.logos.length}
								<ul class="mt-3 flex gap-3 overflow-x-auto pb-2" aria-label="fanart.tv logos">
									{#each faVis as c, i (c.url)}
										{@const mark = highlighted(res, 'fanart', c.url, false)}
										<li class="{a.thumb} shrink-0">
											<a href={c.url} target="_blank" rel="noopener" class="block">
												<img src={c.preview_url} alt="fanart.tv logo {i + 1}" loading="lazy"
													class="{a.box} w-full rounded border-2 {mark ? 'border-ok' : 'border-line'} bg-night object-contain" />
											</a>
											<div class="mt-1 text-xs text-muted">
												{c.lang || 'no text'} · {c.width}×{c.height} · ♥ {c.likes}{mark ? ` · ${mark}` : ''}
												{#if tooSmall(res, c.width, c.height)}<span class="text-warn"> · low-res</span>{/if}
											</div>
											<button class="mt-1 btn-sticker bg-card px-2 py-0.5 text-xs text-ink" disabled={busy}
												onclick={() => applyFanart(c)}>Use in Plex</button>
											{#if aiLogoOn && smallLogo(res, c.width, c.height)}
												<button class="mt-1 block rounded-lg px-1 py-0.5 text-xs text-link hover:bg-paper" disabled={logoBusy !== null}
													onclick={() => genLogo({ mode: 'upscale', source: 'fanart', url: c.url }, c.url)}>
													{logoBusy === c.url ? 'Redrawing…' : '✨ Upscale'}</button>
											{/if}
											{#if aiLogoOn && otherLang(c.lang)}
												<button class="mt-1 block rounded-lg px-1 py-0.5 text-xs text-link hover:bg-paper" disabled={logoBusy !== null || !logoText.trim()}
													onclick={() => genLogo({ mode: 'translate', source: 'fanart', url: c.url }, 'tr' + c.url)}>
													{logoBusy === 'tr' + c.url ? 'Restyling…' : `✨ In ${lang}`}</button>
											{/if}
										</li>
									{/each}
								</ul>
								<p class="text-xs text-muted">
									{fa.logos.length} on <a href={fa.url} target="_blank" rel="noopener" class="text-link hover:underline">fanart.tv ↗</a>{hiddenText(faVis.length, fa.logos.length)}
								</p>
							{:else}
								<p class="mt-2 text-xs text-muted">
									None on <a href={fa.url} target="_blank" rel="noopener" class="text-link hover:underline">fanart.tv</a>.
								</p>
							{/if}
						{/if}
						{#if a.plexKind === 'logo' && (aiLogos.length || logoError)}
							{#if logoError}
								<p class="mt-2 text-xs text-danger" role="alert">✨ {logoError}</p>
								{#if logoPreview}
									<figure class="mt-1">
										<img src={logoPreview} alt="What the model returned" class="max-h-40 max-w-full rounded border-2 border-dashed border-danger" />
										<figcaption class="text-xs text-muted">What the model returned (not saved).</figcaption>
									</figure>
								{/if}
							{/if}
							{#if aiLogos.length}
								<ul class="mt-3 flex gap-3 overflow-x-auto pb-2" aria-label="AI-redrawn logos">
									{#each aiLogos as l (l.id)}
										<li class="{a.thumb} shrink-0">
											<a href={aiLogoURL(l)} target="_blank" rel="noopener" class="block">
												<img src={aiLogoURL(l)} alt="AI logo {logoOrigin(l)}" loading="lazy"
													class="{a.box} w-full rounded border-2 border-dashed border-link bg-night object-contain" />
											</a>
											<div class="mt-1 text-xs text-muted">
												<span class="badge-sticker bg-paper px-1 text-ink">✨ AI-generated</span>
												{l.width}×{l.height}{l.enlarged ? ` (enlarged ×${l.enlarged})` : ''} · {logoOrigin(l)}
											</div>
											{#if l.text}<div class="text-xs text-ink">“{l.text}”: check the spelling</div>{/if}
											<div class="text-xs text-muted" title={l.model}>{l.model.split('/').pop()}{costText(l.cost)}</div>
											<div class="mt-1 flex gap-1">
												<button class="btn-sticker bg-card px-2 py-0.5 text-xs text-ink" disabled={busy}
													onclick={() => applyAILogo(l)}>Use in Plex</button>
												<button class="rounded-lg px-1.5 py-0.5 text-xs text-danger hover:bg-paper"
													onclick={() => deleteAILogo(l)} aria-label="Delete this AI logo">Delete</button>
											</div>
										</li>
									{/each}
								</ul>
								<p class="text-xs text-muted">
									Made by AI: compare with the reference before using one, an image model can change letters or details.
								</p>
							{/if}
						{/if}
					</div>
				</div>
			</div>
		{/each}
	</div>
</section>

<!-- Text fields -->
<section class="mt-6">
	<div class="flex items-center gap-2">
		<h2 class="text-lg font-semibold">Text</h2>
		{#if editing}
			<button class="ml-auto btn-sticker bg-grass px-2.5 py-1" disabled={busy} onclick={saveText}>Save to Plex</button>
			<button class="btn-sticker bg-card px-2.5 py-1 text-ink" disabled={busy} onclick={() => (editing = false)}>Cancel</button>
		{:else}
			<button class="ml-auto btn-sticker bg-card px-2.5 py-1 text-ink" onclick={startEdit}>Edit</button>
		{/if}
	</div>
	<div class="mt-3 overflow-x-auto">
		<table class="block w-full text-sm sm:table">
			<thead class="hidden text-left text-xs text-muted sm:table-header-group">
				<tr>
					<th class="w-28 pb-2 font-normal"></th>
					<th class="pb-2 font-normal">Plex</th>
					<th class="pb-2 font-normal">TMDB{target ? ` (${target.lang})` : ''}</th>
				</tr>
			</thead>
			<tbody class="block divide-y-2 divide-line align-top sm:table-row-group">
				{#each textRows as row (row.label)}
					{@const differs = row.tmdb !== '' && norm(row.plex) !== norm(row.tmdb)}
					<tr class="block py-2 sm:table-row sm:py-0">
						<td class="block font-medium text-muted sm:table-cell sm:py-2 sm:pr-3 sm:font-normal"><label for="edit-{row.key}">{row.label}</label></td>
						{#if editing}
							<td class="block py-1 sm:table-cell sm:w-1/2 sm:py-2 sm:pr-4">
								<span class="text-xs text-muted sm:hidden">Plex</span>
								{#if row.key === 'summary'}
									<textarea id="edit-{row.key}" rows="8" class="input-sticker w-full" bind:value={draft[row.key]}></textarea>
								{:else}
									<input id="edit-{row.key}" class="input-sticker w-full" inputmode={row.key === 'year' ? 'numeric' : undefined}
										bind:value={draft[row.key]} />
								{/if}
								{#if aiStatus?.configured && aiFields.includes(row.key)}
									{@const d = aiDrafts[row.key]}
									<div class="mt-1 flex flex-wrap items-center gap-1 text-xs">
										{#if !d}
											<button class="btn-sticker bg-card px-2 py-0.5 text-ink" disabled={aiBusy !== null}
												onclick={() => aiDraft(row.key)}>{aiBusy === row.key ? 'Drafting…' : '✨ Draft with AI'}</button>
											{#if aiStatus.web_search}
												<button class="rounded-lg px-2 py-0.5 text-muted hover:bg-paper" disabled={aiBusy !== null}
													onclick={() => aiDraft(row.key, { web: false })}>without web search</button>
											{/if}
										{:else}
											<button class="btn-sticker bg-card px-2 py-0.5 text-ink" disabled={aiBusy !== null}
												onclick={() => aiDraft(row.key, { regenerate: true, web: d.basis === 'metadata' ? false : undefined })}>
												{aiBusy === row.key ? 'Drafting…' : '↻ Regenerate'}</button>
											{#if d.basis === 'web'}
												<button class="rounded-lg px-2 py-0.5 text-muted hover:bg-paper" disabled={aiBusy !== null}
													onclick={() => aiDraft(row.key, { web: false })}>without web search</button>
											{/if}
											{#if row.plex !== draft[row.key] && !d.not_found}
												<button class="rounded-lg px-2 py-0.5 text-muted hover:bg-paper"
													onclick={() => (draft[row.key] = row.plex)}>undo</button>
											{/if}
										{/if}
									</div>
									{#if d}
										<p class="mt-1 text-xs {d.not_found || d.unverified || d.basis === 'metadata' ? 'text-warn' : 'text-muted'}">
											{#if d.not_found}
												✨ Nothing reliable found{d.basis === 'web' ? ' on the web' : ''}: the field was left as it was.
											{:else}
												✨ {basisText(d)}. Review it before saving.
											{/if}
											<span class="text-muted">{d.model}{costText(d.cost)}{d.cached ? ' · saved draft' : ''}</span>
										</p>
										{#if d.citations.length}
											<ul class="mt-1 space-y-0.5 text-xs">
												{#each d.citations as c (c.url)}
													<li><a class="text-link underline" href={c.url} target="_blank" rel="noopener noreferrer">{c.title}</a></li>
												{/each}
											</ul>
										{/if}
									{/if}
									{#if aiError[row.key]}
										<p class="mt-1 text-xs text-danger">{aiError[row.key]}</p>
									{/if}
								{/if}
							</td>
						{:else}
							<td class="block py-1 sm:table-cell sm:py-2 sm:pr-4 {row.plex ? '' : 'text-danger'} {differs ? 'border-l-2 border-sun bg-sun/30 pl-2 text-warn' : ''}"
								title={differs ? 'Differs from TMDB' : undefined}>
								<span class="block text-xs text-muted sm:hidden">Plex</span>
								{row.plex || 'empty'}
							</td>
						{/if}
						<td class="block py-1 sm:table-cell sm:py-2 {row.tmdb ? 'text-ink' : 'text-muted'}">
							<span class="block text-xs text-muted sm:hidden">TMDB{target ? ` (${target.lang})` : ''}</span>
							{row.tmdb || (item.tmdb ? '—' : 'not linked')}
							{#if editing && row.tmdb && draft[row.key] !== row.tmdb}
								<button class="mt-1 block btn-sticker bg-card px-2 py-0.5 text-xs text-ink"
									onclick={() => (draft[row.key] = row.tmdb)}>← Use TMDB</button>
							{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
	{#if item.tmdb && !target}
		<p class="mt-2 text-xs text-muted">
			TMDB has no translation in {item.target_language || 'the target language'}. Languages available:
			{item.tmdb.languages.join(', ') || 'none'}.
		</p>
	{/if}
</section>

<!-- Languages -->
{#if item.type === 'movie'}
	<section class="mt-6">
		<h2 class="text-lg font-semibold">Audio & subtitles</h2>
		<dl class="mt-3 grid grid-cols-[8rem_1fr] gap-y-2 text-sm">
			<dt class="text-muted">Audio</dt>
			<dd class="flex flex-wrap gap-1">
				{#each item.audio_languages as l (l)}
					<span class="rounded-full px-1.5 py-0.5 text-xs {l === item.target_language ? 'badge-sticker bg-grass' : 'badge-sticker bg-paper text-ink'}">
						{l}{l === item.tmdb?.original_language ? ' (original)' : ''}
					</span>
				{:else}<span class="text-muted">unknown</span>{/each}
			</dd>
			<dt class="text-muted">Subtitles</dt>
			<dd class="flex flex-wrap gap-1">
				{#each item.subtitle_languages as l (l)}
					<span class="rounded-full px-1.5 py-0.5 text-xs {l === item.target_language ? 'badge-sticker bg-grass' : 'badge-sticker bg-paper text-ink'}">{l}</span>
				{:else}<span class="text-muted">none</span>{/each}
			</dd>
			{#if item.tmdb?.original_language}
				<dt class="text-muted">Original language</dt>
				<dd>{item.tmdb.original_language}</dd>
			{/if}
		</dl>
	</section>
{/if}

<!-- Checks -->
<section class="mt-6">
	<h2 class="text-lg font-semibold">Checks</h2>
	<ul class="mt-3 grid gap-x-6 gap-y-1 text-sm sm:grid-cols-2">
		{#each item.checks as c (c.id)}
			<li class="flex items-center gap-2">
				<span class="w-4 text-center font-bold {warned(c) ? 'text-warn' : resultClass[c.result]}"
					aria-label={warned(c) ? 'warning' : c.result}>{warned(c) ? '⚠' : resultIcon[c.result]}</span>
				<span class={c.result === 'na' ? 'text-muted' : ''}>{c.name}</span>
				<span class="text-xs text-muted">×{c.weight}</span>
			</li>
		{/each}
	</ul>
	<p class="mt-2 text-xs text-muted">⚠ = warning (the image may look pixelated), – = does not apply to this item. Configure checks in <a href="/settings" class="underline">Settings</a>.</p>
</section>

<!-- Seasons -->
{#if item.seasons}
	<section class="mt-6">
		<h2 class="text-lg font-semibold">Seasons</h2>
		{#if item.seasons.length === 0}
			<p class="mt-2 text-sm text-muted">No season scanned.</p>
		{:else}
			<ul class="mt-3 card-sticker divide-y-2 divide-line overflow-hidden">
				{#each item.seasons as s (s.rating_key)}
					<li>
						<a href="/items/{s.rating_key}" class="flex items-center gap-3 p-3 hover:bg-paper">
							<span class="w-12 shrink-0 rounded-full px-1.5 py-0.5 text-center text-xs font-semibold {scoreClass(s.score)}">
								{s.score === null ? '—' : `${Math.round(s.score)}%`}
							</span>
							<span class="flex-1 font-medium">{s.title || `Season ${s.season_index}`}</span>
							<span class="text-xs text-muted">{s.failing.length ? `${s.failing.length} failing` : 'all good'}</span>
							<span class="text-xs {s.link.status === 'linked' ? 'text-ok' : 'text-muted'}">{s.link.status}</span>
						</a>
					</li>
				{/each}
			</ul>
		{/if}
	</section>
{/if}

<!-- Details -->
<section class="mt-6">
	<h2 class="text-lg font-semibold">Details</h2>
	<dl class="mt-3 grid grid-cols-[8rem_1fr] gap-y-2 text-sm">
		{#if item.genres.length}<dt class="text-muted">Genres</dt><dd>{item.genres.join(', ')}</dd>{/if}
		{#if item.studio}<dt class="text-muted">Studio</dt><dd>{item.studio}</dd>{/if}
		{#if item.content_rating}<dt class="text-muted">Rating</dt><dd>{item.content_rating}</dd>{/if}
		{#if item.originally_available}<dt class="text-muted">Released</dt><dd>{item.originally_available}</dd>{/if}
		{#if item.sort_title && item.sort_title !== item.title}<dt class="text-muted">Sort title</dt><dd>{item.sort_title}</dd>{/if}
		{#if item.guids.length}
			<dt class="text-muted">IDs in Plex</dt>
			<dd class="flex flex-wrap gap-2">
				{#each item.guids as g (g)}
					{@const href = guidLink(g)}
					{#if href}<a {href} target="_blank" rel="noopener" class="text-link hover:underline">{g}</a>{:else}<span>{g}</span>{/if}
				{/each}
			</dd>
		{/if}
		<dt class="text-muted">Last scanned</dt><dd>{new Date(item.scanned_at).toLocaleString()}</dd>
		{#if item.tmdb}<dt class="text-muted">TMDB data from</dt><dd>{new Date(item.tmdb.fetched_at).toLocaleString()}</dd>{/if}
	</dl>
</section>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog bind:this={askDialog} aria-labelledby="ask-title" onclose={() => answer(false)}
	onclick={(e) => e.target === askDialog && answer(false)}
	class="m-auto w-[min(28rem,calc(100vw-2rem))] card-sticker bg-paper p-0 text-ink backdrop:bg-night/60">
	{#if ask}
		<div class="p-4">
			<h2 id="ask-title" class="font-semibold">{ask.question}</h2>
			<p class="mt-2 text-sm text-muted">This changes the item in Plex and locks the field, so a Plex metadata refresh keeps it.</p>
			<div class="mt-4 flex justify-end gap-2">
				<button class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => answer(false)}>Cancel</button>
				<button class="btn-sticker bg-grass px-3 py-1" onclick={() => answer(true)}>Save to Plex</button>
			</div>
		</div>
	{/if}
</dialog>
