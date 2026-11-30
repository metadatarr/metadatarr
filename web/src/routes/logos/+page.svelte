<script lang="ts">
	import { untrack } from 'svelte';
	import { keepScroll, listParams } from '#lib/nav.svelte.ts';
	import Mascot from '#lib/components/Mascot.svelte';
	import { api, candLang, candSize, logoBody, sourceLabel, type LogoBucket, type LogoCandidate, type LogoItem, type LogoReport } from '#lib/api.ts';

	const PAGE = 50;

	let report = $state<LogoReport | null>(null);
	let error = $state<string | null>(null);
	let loading = $state(true);

	// The filters live in the URL and are remembered for the next visit ("All" is saved as bucket=all).
	const params = listParams('logos');
	let library = $state(params.get('library'));
	let type = $state(params.get('type'));
	const savedBucket = params.get('bucket', 'fixable');
	let bucket = $state<'' | 'fixable' | LogoBucket>(savedBucket === 'all' ? '' : (savedBucket as 'fixable' | LogoBucket));
	let query = $state(params.get('q'));
	let offset = $state(Math.max(0, Number(params.get('offset')) || 0));
	const restoreScroll = keepScroll('logos-scroll');

	// Logo previews: many logos are white, others dark. Remember the choice.
	const BG_KEY = 'metadatarr.logoBg';
	let lightBg = $state(false);
	try {
		lightBg = localStorage.getItem(BG_KEY) === 'light';
	} catch {
		// storage unavailable: keep the default
	}
	function toggleBg() {
		lightBg = !lightBg;
		try {
			localStorage.setItem(BG_KEY, lightBg ? 'light' : 'dark');
		} catch {
			// ignore
		}
	}

	const counts = $derived(report?.counts);
	const fixable = $derived((counts?.in_language ?? 0) + (counts?.other_language ?? 0));
	const all = $derived(
		(counts?.in_language ?? 0) + (counts?.other_language ?? 0) + (counts?.none_on_tmdb ?? 0) + (counts?.not_linked ?? 0)
	);
	const tabs = $derived<{ value: '' | 'fixable' | LogoBucket; label: string; n: number; hint: string }[]>([
		{ value: 'fixable', label: 'Fixable', n: fixable, hint: 'TMDB, fanart.tv or Plex has at least one logo' },
		{ value: 'in_language', label: 'In your language', n: counts?.in_language ?? 0, hint: 'TMDB or fanart.tv has a logo in the target language, or one without text' },
		{ value: 'other_language', label: 'Other languages only', n: counts?.other_language ?? 0, hint: 'Logos exist, none known to be in the target language (Plex does not say which language its logos are in)' },
		{ value: 'none_on_tmdb', label: 'No logo anywhere', n: counts?.none_on_tmdb ?? 0, hint: 'Linked, but neither TMDB, fanart.tv nor Plex has a logo' },
		{ value: 'not_linked', label: 'Not linked', n: counts?.not_linked ?? 0, hint: 'No logo found, and not linked: match the item to TMDB to know' },
		{ value: '', label: 'All', n: all, hint: 'Every item without a logo' }
	]);

	const bucketBadge: Record<LogoBucket, [string, string]> = {
		in_language: ['badge-sticker bg-grass', 'logo in your language'],
		other_language: ['badge-sticker bg-sun', 'other languages only'],
		none_on_tmdb: ['badge-sticker bg-cherry', 'no logo anywhere'],
		not_linked: ['badge-sticker bg-card text-ink', 'not linked to TMDB']
	};

	async function load() {
		loading = true;
		error = null;
		params.save({ library, type, bucket: bucket || 'all', q: query.trim(), offset }, { bucket: 'fixable', offset: 0 });
		try {
			const qs = new URLSearchParams({ library, type, bucket, q: query, limit: String(PAGE), offset: String(offset) });
			report = await api<LogoReport>('GET', `/api/logos?${qs}`);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			loading = false;
		}
		restoreScroll();
	}

	function refilter() {
		offset = 0;
		load();
	}

	function setBucket(b: '' | 'fixable' | LogoBucket) {
		bucket = b;
		refilter();
	}

	let searchTimer: ReturnType<typeof setTimeout> | undefined;
	function onSearch() {
		clearTimeout(searchTimer);
		searchTimer = setTimeout(refilter, 250);
	}

	function go(delta: number) {
		offset = Math.max(0, offset + delta);
		load();
		window.scrollTo({ top: 0 });
	}

	const isTarget = (it: LogoItem, c: LogoCandidate) => !c.lang_unknown && c.lang !== '' && c.lang === it.target_language;
	// TMDB votes (0-10) and fanart.tv likes are not comparable: show each as is.
	// Plex gives no score: show the agent that offered the logo, when it says.
	const score = (c: LogoCandidate): [string, string] =>
		c.source === 'fanart'
			? [`♥ ${c.likes}`, 'fanart.tv likes']
			: c.source === 'plex'
				? ['', c.provider ? `Offered by ${c.provider}` : 'Offered by Plex']
				: [`★ ${c.vote.toFixed(1)}`, 'TMDB vote average'];
	const sourceBadge = { tmdb: 'bg-sky', fanart: 'bg-sun', plex: 'bg-grass' } as const;

	$effect(() => {
		untrack(load);
	});

	// Preview dialog: a modal <dialog> gives focus trapping, Esc and focus return.
	let dialog = $state<HTMLDialogElement>();
	let preview = $state<{ it: LogoItem; logo: LogoCandidate } | null>(null);
	let applying = $state(false);
	let applyError = $state<string | null>(null);

	function open(it: LogoItem, logo: LogoCandidate) {
		preview = { it, logo };
		applyError = null;
		dialog?.showModal();
	}

	async function apply() {
		if (!preview) return;
		applying = true;
		applyError = null;
		try {
			await api('PUT', `/api/items/${preview.it.rating_key}/artwork`, logoBody(preview.logo));
			dialog?.close();
			load(); // the item has a logo now, so it leaves the list
		} catch (e) {
			applyError = (e as Error).message;
		} finally {
			applying = false;
		}
	}
</script>

<svelte:head><title>Missing logos · Metadatarr</title></svelte:head>

<h1 class="text-3xl font-bold">Missing logos</h1>
<p class="mt-2 max-w-2xl text-muted">
	Movies, shows and collections without a logo in Plex, and the logos TMDB, fanart.tv and Plex's own
	agents have for them. Logos in your library's language (or without text) are shown first; Plex does
	not say which language its logos are in.
</p>

<div class="mt-6 flex flex-wrap items-center gap-2 text-sm">
	<select bind:value={library} onchange={refilter} aria-label="Library"
		class="input-sticker px-2 py-1.5">
		<option value="">All libraries</option>
		{#each report?.libraries ?? [] as l (l.key)}
			<option value={l.key}>{l.title} ({l.missing} missing, {l.fixable} fixable)</option>
		{/each}
	</select>
	<select bind:value={type} onchange={refilter} aria-label="Type"
		class="input-sticker px-2 py-1.5">
		<option value="">All types</option>
		<option value="movie">Movies</option>
		<option value="show">Shows</option>
		<option value="collection">Collections</option>
	</select>
	<input bind:value={query} oninput={onSearch} placeholder="Filter by title" aria-label="Filter by title"
		class="w-52 input-sticker px-3 py-1.5" />
	<button class="ml-auto btn-sticker bg-card text-ink px-3 py-1.5" onclick={toggleBg}>
		Logo background: {lightBg ? 'light' : 'dark'}
	</button>
</div>

<div class="mt-4 flex flex-wrap gap-2" role="tablist">
	{#each tabs as t (t.value)}
		<button role="tab" aria-selected={bucket === t.value} title={t.hint}
			class="tab-sticker px-3 py-1 text-sm"
			onclick={() => setBucket(t.value)}>
			{t.label} <span class="opacity-70">{t.n}</span>
		</button>
	{/each}
</div>

{#if error}
	<p class="mt-4 text-sm text-danger">{error}</p>
{/if}

{#if report && !loading && report.items.length === 0}
	<div class="mt-8 card-sticker p-6 text-center">
		<Mascot mood="happy" class="mx-auto h-16 w-16" />
		<p class='mt-2 text-lg font-semibold'>{all === 0 ? 'Every item has a logo' : 'Nothing in this group'}</p>
		<p class='text-sm text-muted'>{all === 0 ? 'Nothing left to fix.' : 'Pick another tab to see more items.'}</p>
	</div>
{/if}

<ul class="mt-4 space-y-3">
	{#each report?.items ?? [] as it (it.rating_key)}
		<li class="flex gap-4 card-sticker p-3">
			{#if it.has_poster}
				<img src="/api/items/{it.rating_key}/image/poster?w=120&v={encodeURIComponent(it.scanned_at)}" alt="" loading="lazy" width="60" height="90"
					class="h-[90px] w-[60px] shrink-0 rounded-lg border-2 border-line bg-paper object-cover" />
			{:else}
				<div class="h-[90px] w-[60px] shrink-0 rounded-lg border-2 border-line bg-paper"></div>
			{/if}
			<div class="min-w-0 flex-1">
				<div class="flex flex-wrap items-center gap-2">
					<a href="/items/{it.rating_key}" class="font-semibold hover:text-link">{it.title}</a>
					{#if it.year}<span class="text-muted">({it.year})</span>{/if}
					{#if it.type !== 'movie'}
						<span class="rounded badge-sticker bg-sky px-1.5 py-0.5 text-xs ">{it.type}</span>
					{/if}
					<span class="rounded-full px-2 py-0.5 text-xs {bucketBadge[it.bucket][0]}">{bucketBadge[it.bucket][1]}</span>
					{#if it.link.url}
						<a href={it.link.url} target="_blank" rel="noopener" class="text-sm text-link hover:underline">TMDB ↗</a>
					{/if}
					{#if it.fanart}
						<a href={it.fanart.url} target="_blank" rel="noopener" class="text-sm text-link hover:underline">fanart.tv ↗</a>
					{/if}
					{#if !it.link.url}
						<a href="/libraries/{it.library_key}" class="text-sm text-link hover:underline">Match in library →</a>
					{/if}
				</div>

				{#if it.logos.length}
					<div class="mt-2 flex gap-2 overflow-x-auto pb-1">
						{#each it.logos as logo (logo.url)}
							<button type="button" onclick={() => open(it, logo)}
								class="group shrink-0 rounded-xl border-2 p-1.5 text-left {isTarget(it, logo)
									? 'border-ok'
									: 'border-line'}" title="Preview and apply">
								<div class="flex h-14 w-40 items-center justify-center rounded {lightBg ? 'bg-white' : 'bg-night'}">
									<img src={logo.preview_url} alt="Logo ({candLang(logo)}, {sourceLabel[logo.source]})" loading="lazy"
										class="max-h-12 max-w-36 object-contain" />
								</div>
								<div class="mt-1 flex justify-between gap-2 text-[11px] text-muted">
									<span class={isTarget(it, logo) ? 'font-semibold text-ok' : ''}>
										{candLang(logo)}
									</span>
									<span class="badge-sticker px-1 font-medium {sourceBadge[logo.source]}" title={score(logo)[1]}>{sourceLabel[logo.source]}</span>
									{#if score(logo)[0]}<span title={score(logo)[1]}>{score(logo)[0]}</span>{/if}
								</div>
							</button>
						{/each}
						{#if it.logo_count > it.logos.length}
							<a href="/items/{it.rating_key}"
								class="flex shrink-0 items-center px-2 text-xs text-muted hover:text-ink">
								+{it.logo_count - it.logos.length} more
							</a>
						{/if}
					</div>
				{:else if it.bucket === 'none_on_tmdb'}
					<p class="mt-2 text-sm text-muted">Neither TMDB, fanart.tv nor Plex has a logo for this item yet.</p>
				{:else if it.bucket === 'not_linked'}
					<p class="mt-2 text-sm text-muted">Link this item to TMDB to see its logos.</p>
				{/if}
			</div>
		</li>
	{/each}
</ul>

{#if report && report.total > PAGE}
	<div class="mt-4 flex items-center justify-between text-sm text-muted">
		<button class="btn-sticker bg-card text-ink px-3 py-1" disabled={offset === 0}
			onclick={() => go(-PAGE)}>Previous</button>
		<span>{offset + 1}–{Math.min(offset + PAGE, report.total)} of {report.total}</span>
		<button class="btn-sticker bg-card text-ink px-3 py-1"
			disabled={offset + PAGE >= report.total} onclick={() => go(PAGE)}>Next</button>
	</div>
{/if}


<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog bind:this={dialog} aria-label="Logo preview" onclose={() => (preview = null)}
	onclick={(e) => e.target === dialog && !applying && dialog?.close()}
	class="m-auto w-[min(42rem,calc(100vw-2rem))] card-sticker bg-paper p-0 text-ink backdrop:bg-night/60">
	{#if preview}
		{@const { it, logo } = preview}
		<div class="p-4">
			<div class="flex items-start gap-3">
				<h2 class="text-lg font-semibold">{it.title}{#if it.year}<span class="font-normal text-muted"> ({it.year})</span>{/if}</h2>
				<button class="ml-auto btn-sticker bg-card px-2.5 py-0.5 text-ink" aria-label="Close" onclick={() => dialog?.close()}>✕</button>
			</div>
			<div class="mt-3 flex min-h-48 items-center justify-center rounded-xl p-6 {lightBg ? 'bg-white' : 'bg-night'}">
				<img src={logo.url} alt="Logo ({candLang(logo)}, {sourceLabel[logo.source]})" class="max-h-56 max-w-full object-contain" />
			</div>
			<p class="mt-2 text-sm text-muted">
				<span class={isTarget(it, logo) ? 'font-semibold text-ok' : ''}>{candLang(logo)}</span>
				· <span class="badge-sticker px-1 {sourceBadge[logo.source]}">{sourceLabel[logo.source]}</span> · {candSize(logo)} ·
				{#if score(logo)[0]}<span title={score(logo)[1]}>{score(logo)[0]}</span> ·{:else if logo.provider}<span>{logo.provider}</span> ·{/if}
				<a href={logo.url} target="_blank" rel="noopener" class="text-link hover:underline">full size ↗</a>
			</p>
			{#if applyError}<p class="mt-2 text-sm text-danger" role="alert">{applyError}</p>{/if}
			<div class="mt-4 flex flex-wrap items-center gap-2">
				<button class="btn-sticker bg-card px-3 py-1 text-ink" onclick={toggleBg}>Background: {lightBg ? 'light' : 'dark'}</button>
				<span class="ml-auto text-xs text-muted">The logo is locked in Plex so a refresh keeps it.</span>
				<button class="btn-sticker bg-card px-3 py-1 text-ink" disabled={applying} onclick={() => dialog?.close()}>Cancel</button>
				<button class="btn-sticker bg-grass px-3 py-1" disabled={applying} onclick={apply}>
					{applying ? 'Applying…' : 'Apply to Plex'}
				</button>
			</div>
		</div>
	{/if}
</dialog>
