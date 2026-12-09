<script lang="ts">
	import { goto } from '$app/navigation';
	import { onDestroy } from 'svelte';
	import { keepScroll, listParams } from '#lib/nav.svelte.ts';
	import Mascot from '#lib/components/Mascot.svelte';
	import TrackFlags from '#lib/components/TrackFlags.svelte';
	import SubFormat from '#lib/components/SubFormat.svelte';
	import { flag, langName } from '#lib/flags.ts';
	import { api, episodeCode, usd, type ApiError, type SubtitleAIEstimate, type SubtitleOverviewRow, type SubtitleState, type SyncCheck } from '#lib/api.ts';

	// Subtitle studio overview (#105, #21): every movie and episode (grouped by
	// show and season), whether it has a subtitle in
	// its library's language, and how well that subtitle is synced with the
	// reference track. An embedded library-language subtitle counts as 100 %;
	// external ones are scored in the background (#57).
	// missing_audio: no subtitle, but the audio is in the library language (a warning, not an issue).
	// The server computes each row's state, including the work in flight (#57).
	type State = SubtitleState;
	type Tab = 'attention' | State | 'all';

	let rows = $state<SubtitleOverviewRow[]>([]);
	let threshold = $state(80);
	let error = $state<string | null>(null);
	let loading = $state(true);
	// The filters live in the URL and are remembered for the next visit.
	const params = listParams('subtitles');
	let library = $state(params.get('library'));
	let tab = $state<Tab>(params.get('tab', 'attention') as Tab);
	let query = $state(params.get('q'));
	let sort = $state<'score' | 'best' | 'title'>(params.get('sort', 'score') as 'score' | 'best' | 'title');
	let audio = $state(params.get('audio'));
	// Only items with embedded subtitles, none of them in the library language.
	let foreignEmbedded = $state(params.get('foreign') === '1');
	let limit = $state(Math.max(100, Number(params.get('shown', '100')) || 100));
	$effect(() => {
		params.save(
			{ library, tab, q: query.trim(), sort, audio, foreign: foreignEmbedded, shown: limit },
			{ tab: 'attention', sort: 'score', shown: 100 }
		);
	});
	const restoreScroll = keepScroll('subtitles-scroll');

	async function load() {
		try {
			const r = await api<{ items: SubtitleOverviewRow[]; threshold: number; measuring: string[] }>('GET', '/api/subtitles');
			rows = r.items;
			threshold = r.threshold;
			measuring = r.measuring ?? [];
		} catch (e) {
			error = (e as Error).message;
		} finally {
			loading = false;
		}
		restoreScroll();
	}
	load();

	const stateOf = (r: SubtitleOverviewRow): State => r.state;
	// While AI jobs or batch searches run, or sync is being measured in the background, refresh.
	let timer: ReturnType<typeof setTimeout> | undefined;
	let lastUnchecked = -1;
	$effect(() => {
		const busy = rows.filter((r) => r.state === 'in_progress').length;
		const unchecked = rows.filter((r) => r.state === 'unchecked').length;
		const moving = unchecked > 0 && unchecked !== lastUnchecked;
		lastUnchecked = unchecked;
		clearTimeout(timer);
		if (measuring.length) timer = setTimeout(load, 3000);
		else if (busy || moving) timer = setTimeout(load, 15000);
	});
	onDestroy(() => clearTimeout(timer));
	// What Metadatarr can act on: rows with no reference wait for a text subtitle to be added in Plex (their own tab).
	const attention: State[] = ['missing', 'desync', 'unchecked', 'error'];
	const inLibrary = $derived(rows.filter((r) => (!library || r.library_key === library) && (!audio || r.audio.includes(audio)) &&
			(!foreignEmbedded || (r.embedded.length > 0 && !r.embedded.includes(r.lang)))));
	const audioLangs = $derived([...new Set(rows.flatMap((r) => r.audio))].toSorted((a, b) => langName(a).localeCompare(langName(b))));
	const tabs = $derived<{ value: Tab; label: string; hint: string }[]>([
		{ value: 'attention', label: 'Needs attention', hint: 'No subtitle, out of sync, sync not measured yet, or the measure failed. Rows with no reference are in their own tab.' },
		{ value: 'in_progress', label: 'In progress', hint: 'An AI translation or a batch-fix search is running for it. The list refreshes on its own.' },
		{ value: 'ready', label: 'Ready to apply', hint: 'A draft (AI translation or batch fix) waits for your review: open it in the studio and apply it.' },
		{ value: 'missing', label: 'No subtitle', hint: 'No subtitle in the library language, but a readable reference to time one against: find one on OpenSubtitles, translate with AI, or add one in the studio. Only a warning (yellow) when the audio is already in the library language.' },
		{ value: 'desync', label: 'Out of sync', hint: `The external subtitle scores below ${threshold} % against the reference: re-time it in the studio.` },
		{ value: 'unchecked', label: 'Not measured yet', hint: 'Has an external subtitle whose sync was not measured yet. Metadatarr measures it in the background after each scan (it only reads from Plex); a file whose index does not list its subtitles needs a Re-check click (it reads the whole file).' },
		{ value: 'synced', label: 'In sync', hint: `The subtitle is embedded in the file (in sync by design), or the external one scores ${threshold} % or more, or it has no reference but was validated: Plex sync moved it by 0.5 s at most and it names the film's characters (TMDB), or you marked it in the studio. A new file is no longer validated.` },
		{ value: 'no_reference', label: 'No reference', hint: 'No usable subtitle in another language (a text one, or PGS in an MKV for its timing; VobSub cannot be read): AI cannot translate. Find on OpenSubtitles or with Plex search scores the candidates on clips of the audio, and Re-check scores an existing subtitle that way (the audio spot-check). Or add a subtitle in Plex, e.g. an English .srt, then re-check.' },
		{ value: 'forced_only', label: 'Forced only', hint: 'The only subtitle in the library language is forced (a few lines, for foreign dialogue): there is no full subtitle to measure.' },
		{ value: 'all', label: 'All', hint: 'Every movie and episode.' }
	]);
	// The No subtitle tab also lists the warnings.
	const inTab = (s: State, t: Tab) =>
		t === 'all' || (t === 'attention' ? attention.includes(s) : s === t || (t === 'missing' && s === 'missing_audio') ||
			(t === 'no_reference' && s === 'missing_no_ref') || (t === 'synced' && s === 'validated'));
	const tabCount = (t: Tab) => inLibrary.filter((r) => inTab(stateOf(r), t)).length;
	const libraries = $derived([...new Map(rows.map((r) => [r.library_key, r.library_title])).entries()]);
	// Episodes stay grouped by show and season (the server lists them in that
	// order, by episode number); the sort applies inside each group.
	const groupOf = (r: SubtitleOverviewRow) => (r.type === 'episode' ? `${r.show_key}/${r.season_key}` : '');
	const order = $derived(new Map(rows.map((r, i) => [r.rating_key, i])));
	const groupRank = $derived.by(() => {
		const m = new Map<string, number>();
		for (const r of rows) if (!m.has(groupOf(r))) m.set(groupOf(r), m.size);
		return m;
	});
	const matches = (r: SubtitleOverviewRow, q: string) =>
		r.title.toLowerCase().includes(q) || !!r.show_title?.toLowerCase().includes(q);
	// Season rows: "Show all" adds the season's episodes the tab or search hides; ▾ collapses it.
	let expanded = $state(new Set<string>());
	let collapsed = $state(new Set<string>());
	const flip = (set: Set<string>, g: string) => {
		const next = new Set(set);
		if (!next.delete(g)) next.add(g);
		return next;
	};
	const seasonSize = $derived.by(() => {
		const m = new Map<string, number>();
		for (const r of inLibrary) if (r.type === 'episode') m.set(groupOf(r), (m.get(groupOf(r)) ?? 0) + 1);
		return m;
	});
	const shown = $derived.by(() => {
		const matched = inLibrary.filter((r) => inTab(stateOf(r), tab) && (!query || matches(r, query.toLowerCase())));
		const keys = new Set(matched.map((r) => r.rating_key));
		const groups = new Set(matched.map(groupOf));
		const extra = inLibrary.filter((r) => r.type === 'episode' && !keys.has(r.rating_key) && expanded.has(groupOf(r)) && groups.has(groupOf(r)));
		// Episodes stay in episode order (the server's); the sort orders the movies.
		return [...matched, ...extra].toSorted((a, b) => groupRank.get(groupOf(a))! - groupRank.get(groupOf(b))! ||
			(a.type === 'episode' ? 0 : sort === 'score' ? rank(a) - rank(b) : sort === 'best' ? best(a) - best(b) : 0) ||
			order.get(a.rating_key)! - order.get(b.rating_key)!);
	});
	const visible = $derived(shown.slice(0, limit));
	// Worst first: missing, then by score, then unchecked and the rest.
	function rank(r: SubtitleOverviewRow) {
		const s = stateOf(r);
		if (s === 'missing') return -1;
		if (s === 'missing_audio') return 250;
		if (s === 'missing_no_ref') return 260;
		if (s === 'ready') return 150;
		if (s === 'in_progress') return 350;
		if (s === 'desync' || s === 'synced') return r.check!.score;
		return s === 'error' ? 200 : s === 'unchecked' ? 300 : 400;
	}
	// Best first: the measured ones by score, highest first, then the rest worst first.
	const best = (r: SubtitleOverviewRow) => {
		const s = stateOf(r);
		return s === 'desync' || s === 'synced' ? -r.check!.score : 1000 + rank(r);
	};

	// Re-check: measures one row's sync now (it reads two tracks from Plex; a whole-file read if needed).
	let checking = $state(new Set<string>());
	async function check(key: string) {
		checking = new Set([...checking, key]);
		try {
			await api<{ check: SyncCheck }>('POST', `/api/items/${key}/subtitles/sync`);
			await load();
		} catch (e) {
			error = `${rows.find((x) => x.rating_key === key)?.title ?? key}: ${(e as Error).message}`;
		} finally {
			checking.delete(key);
			checking = new Set(checking);
		}
	}

	// Batch fix (#38): the No subtitle rows the filters show; drafts only, applied from the review list.
	async function fixMissing() {
		await startBatch(shown.map((r) => r.rating_key));
	}
	// Plex search (#65) writes to Plex in the background: confirmed in the page first.
	let plexDialog = $state<HTMLDialogElement>();
	let plexKeys = $state<string[]>([]);
	function confirmPlex(keys: string[]) {
		plexKeys = keys;
		plexDialog?.showModal();
	}
	async function startBatch(keys: string[], source = 'opensubtitles') {
		plexDialog?.close();
		error = null;
		try {
			await api('POST', '/api/subtitles/batch', { keys, source });
			goto('/subtitles/batch');
		} catch (e) {
			if ((e as ApiError).status === 409 && (e as Error).message.includes('already running')) goto('/subtitles/batch');
			else error = (e as Error).message;
		}
	}
	const isMissing = (s: State) => s === 'missing' || s === 'missing_audio' || s === 'missing_no_ref';
	const noRef = (r: SubtitleOverviewRow) => r.check?.status === 'missing' && r.check.fit === 'no_reference';

	// AI translation of the selected rows (#46): one batch-mode job each, started together so the
	// worker sends their requests in one OpenRouter batch per model and step.
	let selected = $state(new Set<string>());
	const toggle = (keys: string[], on: boolean) => {
		const next = new Set(selected);
		for (const k of keys) if (on) next.add(k); else next.delete(k);
		selected = next;
	};
	const allIn = (keys: string[]) => keys.length > 0 && keys.every((k) => selected.has(k));
	const shownKeys = $derived(shown.map((r) => r.rating_key));
	const groupKeys = (r: SubtitleOverviewRow) => shown.filter((x) => groupOf(x) === groupOf(r)).map((x) => x.rating_key);
	let progress = $state('');
	let plan = $state<{ items: SubtitleOverviewRow[]; skipped: string[]; cost: number } | null>(null);
	async function estimateSelected() {
		// Without a reference there is nothing to translate.
		const items = rows.filter((r) => selected.has(r.rating_key) && r.state !== 'missing_no_ref');
		const p = { items: [] as SubtitleOverviewRow[], skipped: [] as string[], cost: 0 };
		error = null;
		for (const [i, r] of items.entries()) { // one at a time: each reads the reference track from Plex (free, no AI call)
			progress = `Estimating ${i + 1} / ${items.length}…`;
			try {
				const e = await api<SubtitleAIEstimate>('GET', `/api/items/${r.rating_key}/subtitles/translate?lang=${r.lang}`);
				p.items.push(r);
				p.cost += e.estimate.batch_cost;
			} catch (e) {
				p.skipped.push(`${nameOf(r)}: ${(e as Error).message}`);
			}
		}
		progress = '';
		plan = p;
	}
	async function startSelected() {
		const items = plan!.items;
		plan = null;
		const failed: string[] = [];
		for (const [i, r] of items.entries()) {
			progress = `Starting ${i + 1} / ${items.length}…`;
			try {
				await api('POST', `/api/items/${r.rating_key}/subtitles/translate`, { lang: r.lang, reference: 0, mode: 'batch' });
				toggle([r.rating_key], false);
			} catch (e) {
				failed.push(`${nameOf(r)}: ${(e as Error).message}`);
			}
		}
		progress = '';
		if (failed.length) error = `Not started: ${failed.join('; ')}`;
		else goto('/jobs?state=running'); // the jobs just started, whatever filter Jobs remembers
	}

	// One review for every ready draft (AI translations and the batch fix, #59).
	const readySelected = $derived(rows.filter((r) => selected.has(r.rating_key) && r.state === 'ready').map((r) => r.rating_key));
	// Find a subtitle for the selected rows without one, out of sync or not measurable: the batch
	// fix downloads the best OpenSubtitles.com candidates and measures their sync (drafts only).
	// Without a reference (#75), the candidates are scored on clips of the audio.
	const findable = $derived(rows.filter((r) => selected.has(r.rating_key) &&
		['missing', 'missing_audio', 'missing_no_ref', 'no_reference', 'desync', 'error'].includes(r.state)).map((r) => r.rating_key));
	const findSelected = () => startBatch(findable);

	// Re-check of the selected rows: queued on the server, measured in the background.
	let measuring = $state<string[]>([]);
	async function recheckSelected() {
		error = null;
		try {
			measuring = (await api<{ measuring: string[] }>('POST', '/api/subtitles/recheck', { keys: [...selected] })).measuring ?? [];
			selected = new Set();
		} catch (e) {
			error = (e as Error).message;
		}
	}
	async function reviewDrafts(keys: string[]) {
		error = null;
		try {
			await api('POST', '/api/bulk', { action: 'subtitles', keys });
			goto('/bulk');
		} catch (e) {
			error = (e as Error).message;
		}
	}

	const badge: Record<State, { icon: string; label: string; cls: string }> = {
		missing: { icon: '✗', label: 'No subtitle', cls: 'bg-cherry' },
		missing_audio: { icon: '!', label: 'No subtitle', cls: 'bg-sun text-on-fill' },
		missing_no_ref: { icon: '✗', label: 'No subtitle, no reference', cls: 'bg-cherry' },
		desync: { icon: '⚠', label: 'Out of sync', cls: 'bg-cherry' },
		unchecked: { icon: '?', label: 'Not measured', cls: 'bg-paper text-ink' },
		synced: { icon: '✓', label: 'In sync', cls: 'bg-grass' },
		no_reference: { icon: '?', label: 'No reference', cls: 'bg-sun text-on-fill' },
		validated: { icon: '✓', label: 'Validated', cls: 'bg-grass' },
		forced_only: { icon: '–', label: 'Forced only', cls: 'bg-paper text-ink' },
		error: { icon: '!', label: 'Measure failed', cls: 'bg-sun text-on-fill' },
		in_progress: { icon: '◐', label: 'In progress', cls: 'bg-sky' },
		ready: { icon: '✓', label: 'Draft ready', cls: 'bg-grass' }
	};
	// What the work badge says: "AI translate 3/10", "Finding a subtitle", "Waiting for the quota", "AI draft 92 %".
	function workLabel(r: SubtitleOverviewRow) {
		const w = r.work!;
		if (w.state === 'running') {
			if (w.kind === 'batch') return w.until ? 'Waiting for the quota' : 'Finding a subtitle';
			return `AI ${w.step}${w.total ? ` ${w.done ?? 0}/${w.total}` : ''}`;
		}
		return `${w.kind === 'ai' ? 'AI draft' : 'Draft'}${w.score >= 0 ? ` ${w.score} %` : ''}`;
	}
	// A ready draft opens in the studio; a running AI job on its own page.
	const workHref = (r: SubtitleOverviewRow) =>
		r.work?.state === 'ready' && r.work.draft_id
			? `${studioOf(r)}?draft=${r.work.draft_id}`
			: r.work?.state === 'running' && r.work.job_id
				? `/jobs/${r.work.job_id}`
				: studioOf(r);
	type Kind = 'audio' | 'embedded' | 'external';
	const kinds: { kind: Kind; label: string }[] = [
		{ kind: 'audio', label: 'Audio' },
		{ kind: 'embedded', label: 'Embedded subs' },
		{ kind: 'external', label: 'External subs' }
	];
	const refLang = (r: SubtitleOverviewRow, kind: Kind) =>
		r.check?.status === 'checked' && r.check.reference_kind === kind ? r.check.reference_lang : '';
	const studioOf = (r: SubtitleOverviewRow) => `/items/${r.rating_key}/subtitles/${r.lang}`;
	const rowHref = (r: SubtitleOverviewRow) => (r.state === 'ready' ? workHref(r) : studioOf(r));
	const nameOf = (r: SubtitleOverviewRow) => (r.show_title ? `${r.show_title} ${episodeCode(r)}` : r.title);
	const hideBroken = (e: Event) => ((e.currentTarget as HTMLImageElement).style.visibility = 'hidden');
</script>

<!-- An episode shows its show's poster (the episode thumbnail is 16:9). -->
{#snippet poster(r: SubtitleOverviewRow, cls: string)}
	<div class="{cls} shrink-0 overflow-hidden rounded border-2 border-line bg-paper">
		<img src="/api/items/{r.type === 'episode' && r.show_key ? r.show_key : r.rating_key}/image/poster?w=80&v={encodeURIComponent(r.scanned_at)}"
			alt="" loading="lazy" onerror={hideBroken} class="h-full w-full object-cover" />
	</div>
{/snippet}

{#snippet title(r: SubtitleOverviewRow)}
	{#if r.type === 'episode'}
		<span class="text-xs text-muted">{episodeCode(r)}</span>
		<a href="/items/{r.rating_key}" class="font-semibold hover:underline">{r.title}</a>
	{:else}
		<a href="/items/{r.rating_key}" class="font-semibold hover:underline">{r.title}</a>
		<span class="text-muted">{r.year || ''}</span>
		{#if !library && libraries.length > 1}<span class="block text-xs text-muted">{r.library_title}</span>{/if}
	{/if}
{/snippet}

{#snippet flags(r: SubtitleOverviewRow, kind: Kind)}
	<TrackFlags langs={r[kind]} lang={r.lang} scored={r.source === kind} refLang={refLang(r, kind)} />
{/snippet}

{#snippet sync(r: SubtitleOverviewRow, s: State)}
	{@const c = r.check}
	<a href={workHref(r)} aria-label="Open the {r.lang} subtitle of {nameOf(r)}{s === 'in_progress' ? ': its job' : ' in the studio'}"
		class="badge-sticker inline-block whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-semibold {badge[s].cls}">
		{s === 'in_progress' && r.work?.until ? '⏸' : badge[s].icon} {flag(r.lang)} {s === 'desync' || s === 'synced' ? `${c!.score} %` : s === 'in_progress' || s === 'ready' ? workLabel(r) : badge[s].label}
	</a>
	{#if s === 'ready'}<span class="block text-xs text-muted">review and apply it in the studio</span>
	{:else if s === 'in_progress'}<span class="block text-xs text-muted">{r.work?.kind === 'ai' ? 'AI translation running'
		: r.work?.until ? `OpenSubtitles download quota used up: resumes at ${new Date(r.work.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}`
		: 'Find subtitles batch: queued or searching'}</span>
	{:else if s === 'unchecked'}<span class="block text-xs text-muted">measured in the background</span>
	{:else if isMissing(s)}
		{#if s === 'missing_audio'}<span class="block text-xs text-muted">{flag(r.lang)} audio: a warning only</span>{/if}
		{#if noRef(r)}<span class="block text-xs text-muted">no subtitle (text, or PGS in the MKV) to time a new one against</span>
		{:else if c?.reference_lang}<span class="block text-xs text-muted">timed against {c.reference_kind} {flag(c.reference_lang)} <SubFormat codec={c.reference_codec} /></span>{/if}
	{:else if s === 'no_reference'}<span class="block text-xs text-muted">Re-check scores it on the audio</span>
	{:else if s === 'validated'}<span class="block text-xs text-muted">no reference: {r.validated === 'manual' ? 'checked by hand' : 'Plex sync and character names'}</span>
	{:else if r.source === 'embedded'}<span class="block text-xs text-muted">embedded: in sync by design</span>
	{:else if r.source === 'external'}<span class="block text-xs text-muted">
		external {flag(r.lang)} vs {c!.reference_kind === 'audio' ? 'clips of the audio' : c!.reference_lang ? `${c!.reference_kind} ${flag(c!.reference_lang)}` : 'reference (re-check to see which)'}
		<SubFormat codec={c!.reference_codec} /></span>{/if}
	{#if r.work?.state === 'skipped'}<span class="block max-w-48 text-xs text-muted">batch fix: {r.work.reason}</span>{/if}
	{#if r.applied_at && s !== 'ready'}<span class="block text-xs text-muted">applied {new Date(r.applied_at).toLocaleDateString()}</span>{/if}
	{#if r.source === 'external' && c?.stream_title}<span class="block max-w-48 truncate text-xs text-muted" title={c.stream_title}>{c.stream_title}</span>{/if}
{/snippet}

{#snippet aligned(r: SubtitleOverviewRow)}
	{@const c = r.check}
	<span class={c!.aligned_score >= threshold ? 'text-ok' : 'text-danger'}>{c!.aligned_score} %</span>
	<!-- A split fit lists every cut: one line, the whole of it on hover. -->
	<span class="block max-w-48 truncate text-xs text-muted" title={c!.fit}>{c!.fit}</span>
{/snippet}

<!-- Cards only (the table acts through the selection bar). No subtitle: nothing to re-check, find one in the studio. -->
{#snippet action(r: SubtitleOverviewRow, s: State, cls: string)}
	{#if s === 'ready'}
		<a href={workHref(r)} class="{cls} inline-block rounded border border-line px-2 py-0.5 text-center text-xs font-semibold">Review draft</a>
	{:else if s === 'in_progress'}
		{#if r.work?.job_id}<a href="/jobs/{r.work.job_id}" class="{cls} inline-block rounded border border-line px-2 py-0.5 text-center text-xs">Open job</a>{/if}
	{:else if isMissing(s)}
		<a href={studioOf(r)} class="{cls} inline-block rounded border border-line px-2 py-0.5 text-center text-xs">Find a subtitle</a>
	{:else if r.source !== 'embedded'}
		<button type="button" class="{cls} rounded border border-line px-2 py-0.5 text-xs disabled:opacity-50"
			disabled={checking.has(r.rating_key) || measuring.includes(r.rating_key)} onclick={() => check(r.rating_key)}
			title="Measures the sync now (reads the subtitle and its reference from Plex; without a reference, clips of the audio)">
			{checking.has(r.rating_key) || measuring.includes(r.rating_key) ? 'Measuring…' : 'Re-check'}
		</button>
	{/if}
{/snippet}

{#snippet group(r: SubtitleOverviewRow)}
	{@const g = groupOf(r)}
	{@const n = groupKeys(r).length}
	{@const size = seasonSize.get(g) ?? n}
	<button type="button" class="mr-1 inline-block w-5 text-muted hover:text-ink" aria-expanded={!collapsed.has(g)}
		aria-label="{collapsed.has(g) ? 'Show' : 'Hide'} {r.show_title} season {r.season_index}" onclick={() => (collapsed = flip(collapsed, g))}>
		{collapsed.has(g) ? '▸' : '▾'}
	</button>
	<a href="/items/{r.show_key}" class="hover:underline">{r.show_title}</a>
	<span class="mx-1 text-muted">·</span>
	<a href="/items/{r.season_key}" class="font-normal hover:underline">{r.season_index ? `Season ${r.season_index}` : 'Specials'}</a>
	{#if !library && libraries.length > 1}<span class="ml-2 text-xs font-normal text-muted">{r.library_title}</span>{/if}
	<span class="ml-2 text-xs font-normal text-muted">{n} of {size} episode{size === 1 ? '' : 's'}</span>
	{#if size > n || expanded.has(g)}
		<button type="button" class="ml-2 rounded border border-line px-2 py-0.5 text-xs font-normal" onclick={() => (expanded = flip(expanded, g))}>
			{expanded.has(g) ? 'Only the ones in this tab' : `Show all ${size}`}
		</button>
	{/if}
{/snippet}

<svelte:head><title>Subtitle studio · Metadatarr</title></svelte:head>

<h1 class="text-3xl font-bold">Subtitle studio</h1>
<p class="mt-2 max-w-2xl text-muted">
	Movies and episodes without a subtitle in their library's language, and how well their external subtitle is synced with
	the reference track (English by default). An embedded subtitle in the library language is part of the file,
	so it counts as 100 %. A subtitle scoring below {threshold} % is out of sync; the studio can re-time it.
</p>

<div class="mt-6 flex flex-wrap items-center gap-2 text-sm">
	<select bind:value={library} aria-label="Library" class="input-sticker px-2 py-1.5" onchange={() => (limit = 100)}>
		<option value="">All libraries</option>
		{#each libraries as [key, title] (key)}<option value={key}>{title}</option>{/each}
	</select>
	<input bind:value={query} type="search" placeholder="Search a title or show" aria-label="Search a title or show" class="input-sticker px-2 py-1.5" />
	<select bind:value={audio} aria-label="Audio language" class="input-sticker px-2 py-1.5" onchange={() => (limit = 100)}>
		<option value="">Any audio</option>
		{#each audioLangs as l (l)}<option value={l}>{flag(l)} {langName(l)}</option>{/each}
	</select>
	<label class="flex items-center gap-1.5" title="Items whose file has subtitles, but none in the library language">
		<input type="checkbox" bind:checked={foreignEmbedded} onchange={() => (limit = 100)} /> Embedded subs, none in the library language
	</label>
	<select bind:value={sort} aria-label="Sort" class="input-sticker px-2 py-1.5">
		<option value="score">Worst sync first</option>
		<option value="best">Best sync first</option>
		<option value="title">Title</option>
	</select>
</div>

<div class="mt-4 hidden flex-wrap gap-2 md:flex" role="tablist">
	{#each tabs as t (t.value)}
		<button role="tab" aria-selected={tab === t.value} title={t.hint} class="tab-sticker px-3 py-1 text-sm"
			onclick={() => ((tab = t.value), (limit = 100))}>
			{t.label} <span class="opacity-70">{tabCount(t.value)}</span>
		</button>
	{/each}
</div>
<select bind:value={tab} onchange={() => (limit = 100)} aria-label="Group" class="input-sticker mt-4 w-full px-2 py-1.5 text-sm md:hidden">
	{#each tabs as t (t.value)}<option value={t.value}>{t.label} ({tabCount(t.value)})</option>{/each}
</select>
<p class="mt-2 text-sm text-muted">{tabs.find((t) => t.value === tab)?.hint}</p>
{#if measuring.length}
	<p class="mt-2 text-sm" aria-live="polite">◐ Re-checking {measuring.length} row{measuring.length === 1 ? '' : 's'} in the background (only reads from Plex); the list refreshes on its own.</p>
{/if}
{#if tab === 'ready' && shown.length}
	<p class="mt-2 text-sm">
		<button type="button" class="btn-sticker px-3 py-1 font-semibold" onclick={() => reviewDrafts(shownKeys)}>
			Review and apply the {shown.length} draft{shown.length === 1 ? '' : 's'} shown…
		</button>
	</p>
{/if}
{#if tab === 'missing'}
	<p class="mt-2 text-sm">
		<button type="button" class="btn-sticker px-3 py-1 font-semibold" disabled={!shown.length} onclick={fixMissing}
			title="Prepares a draft for each item shown from OpenSubtitles.com, in the background; nothing is written to Plex until you apply them">
			Fix missing subtitles… ({shown.length})
		</button>
		<button type="button" class="btn-sticker ml-2 bg-card px-3 py-1 text-ink" disabled={!shown.length} onclick={() => confirmPlex(shownKeys)}
			title="Uses Plex's own subtitle search (no OpenSubtitles.com quota): writes to Plex, asks first">
			With Plex search… ({shown.length})
		</button>
		<a href="/subtitles/batch" class="ml-2 text-muted underline">Review the last batch</a>
	</p>
{/if}

{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}

{#if loading}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !rows.length}
	<p class="mt-6 card-sticker p-6 text-center">No movies or episodes yet: scan a library first.</p>
{:else if !shown.length}
	<div class="mt-8 card-sticker p-6 text-center">
		<Mascot mood="happy" class="mx-auto h-16 w-16" />
		<p class="mt-2 text-lg font-semibold">Nothing in this group</p>
	</div>
{:else}
	<p class="mt-4 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted">
		<span><span class="rounded border border-line bg-sun px-1 py-0.5 font-bold text-on-fill">{flag('fr')}</span> scored track (library language)</span>
		<span><span class="rounded border border-dashed border-current px-1 py-0.5">{flag('en')}</span> reference track it is compared with</span>
		<span>An embedded subtitle is in sync by design: 100 %, no reference.</span>
		<span>Without a reference, the sync is scored on up to 8 clips of 30 s of the audio (speech against the cues).</span>
	</p>
	<div class="mt-2 hidden overflow-x-auto card-sticker md:block">
		<table class="w-full text-sm">
			<thead class="text-left text-xs text-muted">
				<tr>
					<th class="w-8 p-2"><input type="checkbox" aria-label="Select every row shown" checked={allIn(shownKeys)}
						onchange={(e) => toggle(shownKeys, e.currentTarget.checked)} /></th>
					<th class="p-2">Title</th>
					{#each kinds as k (k.kind)}<th class="p-2">{k.label}</th>{/each}
					<th class="p-2" aria-sort={sort === 'score' ? 'ascending' : sort === 'best' ? 'descending' : 'none'}>
						<button type="button" class="hover:underline" title="Sort by sync quality" onclick={() => (sort = sort === 'score' ? 'best' : 'score')}>
							Sync quality {sort === 'score' ? '↑' : sort === 'best' ? '↓' : ''}
						</button>
					</th>
					<th class="p-2">After auto-alignment</th>
				</tr>
			</thead>
			<tbody>
				{#each visible as r, i (r.rating_key)}
					{@const s = stateOf(r)}
					{#if r.type === 'episode' && groupOf(r) !== (i ? groupOf(visible[i - 1]) : '')}
						{@const keys = groupKeys(r)}
						<tr class="border-t-2 border-line/15 bg-line/5">
							<th class="p-2"><input type="checkbox" aria-label="Select {r.show_title} season {r.season_index}" checked={allIn(keys)}
								onchange={(e) => toggle(keys, e.currentTarget.checked)} /></th>
							<th colspan="6" class="p-2 text-left font-semibold">{@render group(r)}</th>
						</tr>
					{/if}
					{#if !collapsed.has(groupOf(r))}
					<tr class="cursor-pointer border-t-2 border-line/15 align-middle hover:bg-line/5"
						onclick={(e) => !(e.target as Element).closest('a, button, .select-cell') && goto(rowHref(r))}>
						<td class="select-cell p-2"><input type="checkbox" aria-label="Select {nameOf(r)}" checked={selected.has(r.rating_key)}
							onchange={(e) => toggle([r.rating_key], e.currentTarget.checked)} /></td>
						<td class="p-2">
							<div class="flex items-center gap-3">
								{@render poster(r, 'h-12 w-8')}
								<div class="min-w-0">{@render title(r)}</div>
							</div>
						</td>
						{#each kinds as k (k.kind)}<td class="max-w-36 p-2">{@render flags(r, k.kind)}</td>{/each}
						<td class="p-2">{@render sync(r, s)}</td>
						<td class="p-2">
							{#if r.source !== 'embedded' && r.check?.status === 'checked' && r.check.reference_kind !== 'audio'}{@render aligned(r)}{:else}<span class="text-muted">—</span>{/if}
						</td>
					</tr>
					{/if}
				{/each}
			</tbody>
		</table>
	</div>

	<!-- Cards (below md) -->
	<ul class="mt-2 space-y-3 md:hidden">
		{#each visible as r, i (r.rating_key)}
			{@const s = stateOf(r)}
			{#if r.type === 'episode' && groupOf(r) !== (i ? groupOf(visible[i - 1]) : '')}
				<li class="pt-2 text-sm font-semibold">{@render group(r)}</li>
			{/if}
			{#if !collapsed.has(groupOf(r))}
			<li>
				<div role="button" tabindex="0" aria-label="{nameOf(r)}: open in the studio" class="flex cursor-pointer gap-3 card-sticker p-3 hover:bg-sun/20"
					onclick={(e) => !(e.target as Element).closest('a, button') && goto(rowHref(r))}
					onkeydown={(e) => e.target === e.currentTarget && (e.key === 'Enter' || e.key === ' ') && (e.preventDefault(), goto(rowHref(r)))}>
					{@render poster(r, 'h-24 w-16')}
					<div class="min-w-0 flex-1 space-y-2">
						<div>{@render title(r)}</div>
						<div>{@render sync(r, s)}</div>
						<div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted">
							{#each kinds as k (k.kind)}
								{#if r[k.kind].length}<span class="flex items-center gap-1">{k.label.replace(' subs', '')} {@render flags(r, k.kind)}</span>{/if}
							{/each}
						</div>
						{#if r.source !== 'embedded' && r.check?.status === 'checked' && r.check.reference_kind !== 'audio'}
							<p class="text-xs"><span class="text-muted">After auto-alignment:</span> {@render aligned(r)}</p>
						{/if}
						{@render action(r, s, 'w-full py-1.5')}
					</div>
				</div>
			</li>
			{/if}
		{/each}
	</ul>
	{#if shown.length > limit}
		<button type="button" class="btn-sticker mt-3 bg-card px-3 py-1 text-sm text-ink" onclick={() => (limit += 200)}>
			Show more ({shown.length - limit} left)
		</button>
	{/if}
{/if}

{#if selected.size || progress || plan}
	<div class="sticky bottom-3 z-40 mt-4 card-sticker bg-card p-3 text-sm" role="toolbar" aria-label="Batch actions">
	<div class="flex flex-wrap items-center gap-2" aria-live="polite">
		<span class="font-semibold">{selected.size} selected</span>
		{#if progress}
			<span class="text-muted">{progress}</span>
		{:else if !plan}
			<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={recheckSelected}
				title="Measures the sync of the selected rows again, in the background (only reads from Plex)">Re-check</button>
			{#if findable.length}
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={findSelected}
					title="Downloads the best OpenSubtitles.com candidates (up to 3 each, uses your download quota), aligns them and measures their sync (without a reference: on clips of the audio): you review the drafts before anything is written to Plex">Find on OpenSubtitles ({findable.length})…</button>
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => confirmPlex(findable)}
					title="Uses Plex's own subtitle search (no OpenSubtitles.com quota): writes to Plex, asks first">Find with Plex search ({findable.length})…</button>
			{/if}
			<button type="button" class="btn-sticker px-3 py-1 font-semibold" onclick={estimateSelected}
				title="Estimates each one first (free): nothing is sent to the AI before you confirm">Translate with AI…</button>
			{#if readySelected.length}
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => reviewDrafts(readySelected)}
					title="Lists the drafts with their sync score; nothing is written to Plex before you apply them">Apply {readySelected.length} draft{readySelected.length === 1 ? '' : 's'}…</button>
			{/if}
			<button type="button" class="ml-auto rounded px-2 py-1 text-muted underline" onclick={() => (selected = new Set())}>Clear</button>
		{/if}
	</div>
{#if plan}
	<div class="mt-3 max-w-2xl" role="dialog" aria-label="Confirm the AI translation">
		{#if plan.items.length}
			<p>Translate <b>{plan.items.length}</b> item{plan.items.length > 1 ? 's' : ''} with AI in batch mode (usually minutes, up to 24 h):
				about <b>{usd(plan.cost)}</b> on OpenRouter. Each one becomes a draft in the studio; nothing is written to Plex.</p>
		{:else}
			<p>None of the selected items can be translated.</p>
		{/if}
		{#if plan.skipped.length}
			<p class="mt-2 text-warn">Skipped ({plan.skipped.length}):</p>
			<ul class="ml-4 list-disc text-xs text-muted">{#each plan.skipped as m (m)}<li>{m}</li>{/each}</ul>
		{/if}
		<div class="mt-3 flex gap-2">
			{#if plan.items.length}
				<button type="button" class="btn-sticker px-3 py-1 font-semibold" onclick={startSelected}>Start {plan.items.length} batch job{plan.items.length > 1 ? 's' : ''}</button>
			{/if}
			<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => (plan = null)}>Cancel</button>
		</div>
	</div>
{/if}
	</div>
{/if}

<dialog bind:this={plexDialog} class="m-auto w-[min(32rem,92vw)] card-sticker p-5 text-ink backdrop:bg-night/60" aria-labelledby="plex-title">
	<h2 id="plex-title" class="text-lg font-semibold">Find {plexKeys.length === 1 ? 'a subtitle' : `${plexKeys.length} subtitles`} with Plex search?</h2>
	<p class="mt-2 text-sm">
		Plex downloads its best results (up to 3 per item, no OpenSubtitles.com quota used) onto the item. One already in sync
		(score at or above the threshold) stays in Plex as a new subtitle track. Any other is deleted from Plex again, and its
		aligned version is kept as a draft for you to apply. Deleting needs "Allow media deletion" on in Plex. It runs in the
		background: you can leave the page.
	</p>
	<div class="mt-4 flex justify-end gap-2">
		<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => plexDialog?.close()}>Cancel</button>
		<button type="button" class="btn-sticker px-3 py-1 font-semibold" onclick={() => startBatch(plexKeys, 'plex')}>Start</button>
	</div>
</dialog>
