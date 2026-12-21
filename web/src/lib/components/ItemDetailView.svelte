<script lang="ts">
	import {
		api,
		episodeCode,
		logoBody,
		minText,
		scoreClass,
		sizeText,
		sourceLabel,
		type AIDraft,
		type AIStatus,
		type ItemDetail,
		type ItemView,
		type LogoCandidate
	} from '#lib/api.ts';
	import ArtworkDialog, { type Art } from '#lib/components/ArtworkDialog.svelte';
	import MatchPanel from '#lib/components/MatchPanel.svelte';
	import PlexLink from '#lib/components/PlexLink.svelte';
	import TmdbLink from '#lib/components/TmdbLink.svelte';
	import SubtitleStudio from '#lib/components/SubtitleStudio.svelte';
	import AIPresetBox from '#lib/components/AIPresetBox.svelte';
	import IgnoreBox from '#lib/components/IgnoreBox.svelte';
	import ImportSubtitleFiles from '#lib/components/ImportSubtitleFiles.svelte';
	import { replaceState } from '$app/navigation';
	import { page } from '$app/state';

	// The item's Plex metadata, TMDB counterpart and checks (item page).
	// onchanged runs after a match or an edit in Plex, so the parent reloads.
	let { item, onchanged }: { item: ItemDetail; onchanged: (updated?: ItemView) => void } = $props();

	let matching = $state(false);

	// A movie or an episode has one page (#157, storyboard 10b): its sections in tabs, the
	// subtitle studio in the Subtitles tab (?tab=subtitles&lang=fr&draft=…).
	type Tab = 'overview' | 'art' | 'subtitles' | 'checks';
	const tabbed = $derived(item.type === 'movie' || item.type === 'episode');
	const subLang = $derived(page.url.searchParams.get('lang') || item.target_language || '');
	const tabs = $derived<{ value: Tab; label: string }[]>([
		{ value: 'overview', label: 'Overview' },
		{ value: 'art', label: 'Artwork & text' },
		...(subLang ? [{ value: 'subtitles' as Tab, label: `Subtitles · ${langLabel(subLang)}` }] : []),
		{ value: 'checks', label: 'Checks' }
	]);
	// The picked tab is kept locally so a tap always switches, even if the URL update fails
	// (seen on iOS Safari); an outside change of ?tab= wins again.
	let picked = $state<Tab | null>(null);
	$effect(() => {
		page.url.searchParams.get('tab');
		picked = null;
	});
	const tab = $derived.by<Tab>(() => {
		const t = (picked ?? page.url.searchParams.get('tab')) as Tab;
		return tabs.some((x) => x.value === t) ? t : 'overview';
	});
	const shown = (t: Tab) => !tabbed || tab === t;
	function setTab(t: Tab) {
		picked = t;
		const u = new URL(page.url.href);
		u.searchParams.set('tab', t);
		if (t !== 'subtitles') {
			u.searchParams.delete('lang');
			u.searchParams.delete('draft');
		}
		try {
			replaceState(u, page.state);
		} catch {
			// the local pick above already switched the tab
		}
	}
	let tabsEl = $state<HTMLElement>();
	// Keep the active tab visible when the row scrolls sideways (mobile).
	$effect(() => {
		tab;
		tabsEl?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest', inline: 'center' });
	});
	function langLabel(code: string) {
		try {
			return new Intl.DisplayNames(['en'], { type: 'language' }).of(code) ?? code;
		} catch {
			return code;
		}
	}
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
	let editDialog: HTMLDialogElement;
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

	// The suggested sharper image of a low-resolution Plex image (TMDB or fanart.tv logo).
	const applySuggestion = (a: Art, c: LogoCandidate) =>
		write('PUT', `/api/items/${item.rating_key}/artwork`,
			c.source === 'fanart' ? logoBody(c) : { kind: a.plexKind, file_path: c.file_path },
			`Use this ${sourceLabel[c.source]} ${a.label.toLowerCase()} (${c.lang || 'no text'}, ${c.width}×${c.height}) in Plex?`);

	let openArt = $state<Art | null>(null);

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
		writeError = null;
		editDialog.showModal();
	}

	async function saveText() {
		const fields = Object.fromEntries(textRows.filter((r) => draft[r.key] !== r.plex).map((r) => [r.key, draft[r.key]]));
		const n = Object.keys(fields).length;
		if (n === 0 || (await write('PATCH', `/api/items/${item.rating_key}`, { fields }, `Save ${n} field${n > 1 ? 's' : ''} to Plex?`))) {
			editDialog.close();
		}
	}

	const typeLabel: Record<string, string> = {
		movie: 'Movie',
		show: 'TV show',
		season: 'Season',
		episode: 'Episode',
		collection: 'Collection'
	};
	// Seasons and episodes: title and summary only, one image (poster / thumbnail), no manual match.
	let importing = $state(false);
	const child = $derived(item?.type === 'season' || item?.type === 'episode');
	const scoreText = (s: number | null) => (s === null ? '—' : `${Math.round(s)}%`);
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
				].filter((r) => !child || r.label === 'Title' || r.label === 'Summary')
			: []
	);

	const artRows = $derived<(Art & { width: string })[]>(
		item
			? ([
					{ label: 'Poster', plexKind: 'poster', has: item.has_poster, tmdbType: 'poster', box: 'aspect-[2/3]', width: 'w-40' },
					{ label: 'Background', plexKind: 'background', has: item.has_background, tmdbType: 'backdrop', box: 'aspect-video', width: 'w-72' },
					{ label: 'Logo', plexKind: 'logo', has: item.has_logo, preview: item.logo_preview, tmdbType: 'logo', box: 'aspect-[5/2]', width: 'w-72' },
					{ label: 'Square background', plexKind: 'square', has: item.has_square_art, box: 'aspect-square', width: 'w-40' }
				] as (Art & { width: string })[])
					.filter((a) => !child || a.plexKind === 'poster')
					.map((a) =>
						item?.type === 'episode' ? { ...a, label: 'Thumbnail', box: 'aspect-video', width: 'w-72' } : a
					)
			: []
	);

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
			{#if item.type === 'season'}
				{item.title || `Season ${item.season_index}`}
			{:else if item.type === 'episode'}
				<span class="font-normal text-muted">{episodeCode(item)}</span> {item.title}
			{:else}
				{item.title}
			{/if}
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

{#if tabbed}
	<div bind:this={tabsEl} class="tabs-scroll mt-6 flex flex-nowrap gap-1.5 overflow-x-auto border-b-[3px] border-line pl-1.5 whitespace-nowrap" role="tablist" aria-label="Item sections">
		{#each tabs as t (t.value)}
			<button type="button" role="tab" aria-selected={tab === t.value}
				class="-mb-[3px] shrink-0 rounded-t-xl border-[3px] border-b-0 border-line px-4 py-1.5 font-semibold {tab === t.value ? 'bg-card' : 'bg-paper text-muted hover:text-ink'}"
				onclick={() => setTab(t.value)}>{t.label}</button>
		{/each}
	</div>
{/if}

{#if tabbed && tab === 'subtitles'}
	<IgnoreBox itemKey={item.rating_key} type={item.type} title={item.title} lang={item.target_language} />
	{#key subLang}<SubtitleStudio itemKey={item.rating_key} lang={subLang} />{/key}
{/if}

<!-- TMDB link -->
{#if shown('overview')}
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
	{#if !child}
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
{#if item.type === 'show' || item.type === 'season'}
	<!-- Subtitle files (#253, storyboard 20a): a folder or zip of subtitles becomes the episodes' reference. -->
	<section class="mt-4 card-sticker flex flex-wrap items-center gap-3 p-4" aria-label="Subtitle files">
		<div class="min-w-0 flex-1">
			<h3 class="font-semibold">Subtitle files</h3>
			<p class="text-sm text-muted">Have the subtitles of {item.type === 'season' ? 'this season' : 'this show'} as files? Match them to the episodes and add them to Plex: they become the reference to translate from.</p>
		</div>
		<button type="button" class="btn-sticker bg-sun px-3 py-1.5 font-semibold text-ink" onclick={() => (importing = true)}>Import subtitle files…</button>
	</section>
	{#if importing}<ImportSubtitleFiles scopeKey={item.rating_key} scopeTitle={item.title} onclose={() => (importing = false)} />{/if}
	<IgnoreBox itemKey={item.rating_key} type={item.type} title={item.title} lang={item.target_language} />
{/if}
{#if (item.type === 'show' || item.type === 'movie') && aiStatus?.configured}
	<AIPresetBox itemKey={item.rating_key} type={item.type} />
{/if}

{/if}

<!-- Artwork: Plex only; a click opens the candidates in a dialog -->
{#if shown('art')}
<section class="mt-6">
	<h2 class="text-lg font-semibold">Artwork</h2>
	<p class="mt-1 text-xs text-muted">Click an image to compare it with TMDB{item.fanart ? ', fanart.tv' : ''}{item.plex_logos?.length ? ', Plex' : ''}{aiStatus?.configured ? ' and AI' : ''} artwork.</p>
	{#if writeError && !openArt}<p class="mt-2 text-sm text-danger" role="alert">{writeError}</p>{/if}
	<div class="mt-3 flex flex-wrap items-start gap-6">
		{#each artRows as a (a.label)}
			{@const res = a.plexKind === 'square' ? undefined : item.resolution?.[a.plexKind]}
			{@const size = a.plexKind === 'square' ? undefined : item.image_sizes?.[a.plexKind]}
			<div class={a.width}>
				<h3 class="text-sm text-muted">{a.label}</h3>
				<button class="mt-1.5 block w-full rounded transition hover:-translate-y-0.5" onclick={() => (openArt = a)}
					aria-label="Choose the {a.label.toLowerCase()}">
					{#if a.has && a.preview === false}
						<div class="{a.box} flex w-full items-center justify-center rounded border-2 border-dashed border-ok p-2 text-center text-xs text-ok">
							in Plex · rescan to preview
						</div>
					{:else if a.has}
						<!-- v= busts the browser cache after an edit (scanned_at changes) -->
						<img src="/api/items/{item.rating_key}/image/{a.plexKind}?w=400&v={encodeURIComponent(item.scanned_at)}"
							alt="Plex {a.label.toLowerCase()}" loading="lazy"
							class="{a.box} w-full rounded object-contain {a.plexKind === 'logo' ? 'bg-black p-2' : 'bg-paper'}" />
					{:else}
						<div class="{a.box} flex w-full items-center justify-center rounded border-2 border-dashed border-danger text-xs text-danger">
							missing in Plex · choose one
						</div>
						{#if a.plexKind === 'logo' && item.plex_logos?.length}
							<span class="mt-1 block text-left text-xs text-ok">
								<span class="badge-sticker bg-grass px-1">Plex</span> offers {item.plex_logos.length} logo{item.plex_logos.length > 1 ? 's' : ''}
							</span>
						{/if}
					{/if}
				</button>
				{#if a.has && res?.low}
					<div class="mt-1.5 rounded-md border-2 border-sun bg-sun/30 p-2 text-xs text-warn" role="note">
						<p><span aria-hidden="true">⚠</span> {sizeText(res)}, below {minText(res)}: may look pixelated.</p>
						{#if res.suggestion}
							{@const sg = res.suggestion}
							<p class="mt-1 text-ink">Suggested: {sourceLabel[sg.source]}, {sg.lang || 'no text'}, {sizeText(sg)}.</p>
							<button class="mt-1 btn-sticker bg-grass px-2 py-0.5 text-xs" disabled={busy}
								onclick={() => applySuggestion(a, sg)}>Use the suggestion</button>
						{:else}
							<p class="mt-1 text-ink">No sharper image on TMDB{a.plexKind === 'logo' ? ' or fanart.tv' : ''}.</p>
						{/if}
					</div>
				{:else if a.has && size}
					<p class="mt-1 text-xs text-muted">{sizeText(size)}</p>
				{/if}
			</div>
		{/each}
	</div>
</section>
{#if openArt}
	<ArtworkDialog {item} art={openArt} {aiStatus} {write} {busy} {writeError} onclose={() => ((openArt = null), (writeError = null))} />
{/if}

<!-- Text fields -->
<section class="mt-6">
	<div class="flex items-center gap-2">
		<h2 class="text-lg font-semibold">Text</h2>
		<button class="ml-auto btn-sticker bg-card px-2.5 py-1 text-ink" onclick={startEdit}>Edit</button>
	</div>
	<dl class="mt-3 grid grid-cols-[8rem_1fr] gap-y-2 text-sm">
		{#each textRows as row (row.label)}
			<dt class="text-muted">{row.label}</dt>
			<dd class={row.plex ? '' : 'text-danger'}>{row.plex || 'empty'}</dd>
		{/each}
	</dl>
</section>
{/if}

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog bind:this={editDialog} aria-labelledby="edit-title"
	onclick={(e) => e.target === editDialog && !busy && editDialog.close()}
	class="m-auto max-h-[calc(100vh-2rem)] w-[min(60rem,calc(100vw-2rem))] card-sticker bg-paper p-0 text-ink backdrop:bg-night/60">
	<div class="sticky top-0 z-10 flex items-center gap-2 border-b-3 border-line bg-sun px-4 py-2 text-on-fill">
		<h2 id="edit-title" class="text-lg font-semibold">Edit text</h2>
		<button class="ml-auto btn-sticker bg-card px-2.5 py-0.5 text-ink" disabled={busy} onclick={() => editDialog.close()}>Cancel</button>
		<button class="btn-sticker bg-grass px-2.5 py-0.5" disabled={busy} onclick={saveText}>Save to Plex</button>
	</div>
	<div class="divide-y-2 divide-line px-4">
		{#each textRows as row (row.label)}
			<div class="grid gap-2 py-3 sm:grid-cols-2 sm:gap-4">
				<div>
					<label for="edit-{row.key}" class="text-sm font-medium">{row.label}</label>
					{#if row.key === 'summary'}
						<textarea id="edit-{row.key}" rows="8" class="input-sticker mt-1 w-full" bind:value={draft[row.key]}></textarea>
					{:else}
						<input id="edit-{row.key}" class="input-sticker mt-1 w-full" inputmode={row.key === 'year' ? 'numeric' : undefined}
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
				</div>
				<div class="text-sm {row.tmdb ? 'text-ink' : 'text-muted'}">
					<span class="text-xs text-muted">TMDB{target ? ` (${target.lang})` : ''}</span>
					<p class="mt-1">{row.tmdb || (item.tmdb ? '—' : 'not linked')}</p>
					{#if row.tmdb && draft[row.key] !== row.tmdb}
						<button class="mt-1 btn-sticker bg-card px-2 py-0.5 text-xs text-ink"
							onclick={() => (draft[row.key] = row.tmdb)}>← Use TMDB</button>
					{/if}
				</div>
			</div>
		{/each}
		{#if item.tmdb && !target}
			<p class="py-3 text-xs text-muted">
				TMDB has no translation in {item.target_language || 'the target language'}. Languages available:
				{item.tmdb.languages.join(', ') || 'none'}.
			</p>
		{/if}
		{#if writeError && !openArt}<p class="py-3 text-sm text-danger" role="alert">{writeError}</p>{/if}
	</div>
</dialog>

<!-- Languages -->
{#if tabbed && shown('overview')}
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
			{#if item.target_language}
				<dt class="text-muted">Subtitles tab</dt>
				<dd>
					<button type="button" class="text-link hover:underline" onclick={() => setTab('subtitles')}>
						{item.subtitle_languages.includes(item.target_language) ? 'Make another' : 'Add'} “{item.target_language}” subtitle →
					</button>
				</dd>
			{/if}
			{#if item.tmdb?.original_language}
				<dt class="text-muted">Original language</dt>
				<dd>{item.tmdb.original_language}</dd>
			{/if}
		</dl>
	</section>
{/if}

<!-- Checks -->
{#if shown('checks')}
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
{/if}

<!-- Seasons -->
{#if item.seasons}
	<section class="mt-6">
		<h2 class="text-lg font-semibold">Seasons</h2>
		{#if item.missing_count}
			<p class="mt-1 text-sm text-warn">
				{item.missing_count} aired episode{item.missing_count > 1 ? 's' : ''} on TMDB missing from Plex (specials not counted).
			</p>
		{/if}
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
							{#if s.missing_episodes}<span class="text-xs text-warn">{s.missing_episodes} missing</span>{/if}
							<span class="text-xs text-muted">{s.failing.length ? `${s.failing.length} failing` : 'all good'}</span>
							<span class="text-xs {s.link.status === 'linked' ? 'text-ok' : 'text-muted'}">{s.link.status}</span>
						</a>
					</li>
				{/each}
			</ul>
		{/if}
	</section>
{/if}

<!-- Episodes -->
{#if item.episodes}
	<section class="mt-6">
		<h2 class="text-lg font-semibold">Episodes</h2>
		{#if item.episodes.length === 0}
			<p class="mt-2 text-sm text-muted">No episode scanned.</p>
		{:else}
			<ul class="mt-3 card-sticker divide-y-2 divide-line overflow-hidden">
				{#each item.episodes as ep (ep.rating_key)}
					<li>
						<a href="/items/{ep.rating_key}" class="flex items-center gap-3 p-3 hover:bg-paper">
							<span class="w-12 shrink-0 rounded-full px-1.5 py-0.5 text-center text-xs font-semibold {scoreClass(ep.score)}">
								{scoreText(ep.score)}
							</span>
							<span class="w-14 shrink-0 text-xs text-muted">{episodeCode(ep)}</span>
							<span class="flex-1 font-medium">{ep.title}</span>
							<span class="text-xs text-muted">{ep.failing.length ? `${ep.failing.length} failing` : 'all good'}</span>
							<span class="text-xs {ep.link.status === 'linked' ? 'text-ok' : 'text-muted'}">{ep.link.status}</span>
						</a>
					</li>
				{/each}
			</ul>
		{/if}
		{#if item.missing_episodes?.length}
			<h3 class="mt-4 font-semibold">Missing from Plex</h3>
			<p class="mt-1 text-xs text-muted">Aired episodes TMDB has for this season and Plex doesn't.</p>
			<ul class="mt-2 card-sticker divide-y-2 divide-line overflow-hidden text-sm">
				{#each item.missing_episodes as m (m.number)}
					<li class="flex items-center gap-3 p-3">
						<span class="w-14 shrink-0 text-xs text-muted">{episodeCode({ season_index: m.season, episode_index: m.number })}</span>
						<span class="flex-1">{m.title || '(no title on TMDB)'}</span>
						<span class="text-xs text-muted">{m.air_date}</span>
					</li>
				{/each}
			</ul>
		{/if}
	</section>
{/if}

<!-- Details -->
{#if shown('overview')}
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
{/if}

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

<style>
	.tabs-scroll {
		scrollbar-width: none;
	}
	.tabs-scroll::-webkit-scrollbar {
		display: none;
	}
</style>
