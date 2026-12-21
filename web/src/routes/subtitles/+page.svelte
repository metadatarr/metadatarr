<script lang="ts">
	import { onDestroy } from 'svelte';
	import { keepScroll, listParams } from '#lib/nav.svelte.ts';
	import PlanSheet, { type PlanItem, type PlanMode } from '#lib/components/PlanSheet.svelte';
	import DeleteExternalDialog from '#lib/components/DeleteExternalDialog.svelte';
	import ImportSubtitleFiles from '#lib/components/ImportSubtitleFiles.svelte';
	import IgnoreDialog from '#lib/components/IgnoreDialog.svelte';
	import { flag, langName } from '#lib/flags.ts';
	import { api, episodeCode, shortDate, type SubtitleBatch, type SubtitleOverviewRow, type SubtitleState, subtitlesHref } from '#lib/api.ts';

	// One subtitle list (#157, storyboard 10a): every movie and episode, filtered by
	// state ("Needs attention" by default). A row opens the item; a show opens in
	// place on its episodes. The selection bar starts a job on the ticked rows.
	// It replaces To do and All tracks (/subtitles/all redirects here).
	type Filter = 'attention' | 'missing' | 'desync' | 'unmeasured' | 'in_progress' | 'review' | 'synced' | 'no_reference' | 'forced_only' | 'ignored' | 'all';
	const filters: { value: Filter; label: string; states: SubtitleState[]; hint: string }[] = [
		{ value: 'all', label: 'All', states: [], hint: 'Every movie and episode.' },
		{ value: 'attention', label: 'Needs attention', states: ['missing', 'missing_audio', 'desync', 'unchecked', 'error'],
			hint: 'No subtitle, out of sync, its sync not measured yet, or a ✦ AI check under the minimum. Rows with no reference have their own filter.' },
		{ value: 'missing', label: 'No subtitle', states: ['missing', 'missing_audio'],
			hint: 'No subtitle in the library language, but a reference to time one against. Only a warning (yellow) when the audio is in that language.' },
		{ value: 'desync', label: 'Out of sync', states: ['desync'], hint: 'The subtitle scores below the sync threshold against its reference.' },
		{ value: 'unmeasured', label: 'Not measured', states: ['unchecked', 'error'],
			hint: 'Its sync is measured in the background after each scan (read-only); a failed measure can be re-checked.' },
		{ value: 'in_progress', label: 'In progress', states: ['in_progress'], hint: 'A job is working on it. The list refreshes on its own.' },
		{ value: 'review', label: 'Waiting for review', states: ['ready'], hint: 'A subtitle waits for you in the review queue.' },
		{ value: 'synced', label: 'In sync', states: ['synced', 'validated'],
			hint: 'Embedded in the file, at the sync threshold or more, or validated without a reference.' },
		{ value: 'no_reference', label: 'No reference', states: ['no_reference', 'missing_no_ref'],
			hint: 'No readable subtitle in another language to time against: add one in Plex (an English .srt), then re-check.' },
		{ value: 'forced_only', label: 'Forced only', states: ['forced_only'], hint: 'The only subtitle in the library language is forced.' },
		{ value: 'ignored', label: 'Ignored', states: ['ignored', 'skipped_audio'],
			hint: 'Shows and movies you ignored, and videos the audio setting skips. They are out of Needs attention, the counts, Find subtitles and the AI jobs.' }
	];
	// A row in sync whose ✦ AI check scored under the minimum (#157) needs attention, out of In sync.
	let checksMin = $state(85);
	const lowAI = (r: SubtitleOverviewRow) => (r.state === 'synced' || r.state === 'validated') && !!r.ai_check && r.ai_check.score < checksMin;
	const inFilter = (r: SubtitleOverviewRow, f: Filter) =>
		f === 'all' || (lowAI(r) ? f === 'attention' : filters.find((x) => x.value === f)!.states.includes(r.state));

	let rows = $state<SubtitleOverviewRow[]>([]);
	let batch = $state<SubtitleBatch['batch'] | null>(null);
	let threshold = $state(80);
	let measuring = $state<string[]>([]);
	let error = $state<string | null>(null);
	let loading = $state(true);
	// The filters live in the URL and are remembered for the next visit.
	const params = listParams('subtitle-list');
	// "skipped" was the Ignored filter's name before #195.
	const savedFilter = params.get('f') === 'skipped' ? 'ignored' : params.get('f');
	let filter = $state<Filter>((filters.some((f) => f.value === savedFilter) ? savedFilter : 'attention') as Filter);
	let library = $state(params.get('library'));
	let query = $state(params.get('q'));
	let audio = $state(params.get('audio'));
	let limit = $state(100);
	$effect(() => params.save({ f: filter, library, q: query.trim(), audio }, { f: 'attention' }));
	const restoreScroll = keepScroll('subtitle-list-scroll');

	async function load() {
		try {
			const [r, b, c] = await Promise.all([
				api<{ items: SubtitleOverviewRow[]; threshold: number; measuring: string[] }>('GET', '/api/subtitles'),
				api<SubtitleBatch>('GET', '/api/subtitles/batch'),
				api<{ checks_min: number }>('GET', '/api/subtitles/check')
			]);
			checksMin = c.checks_min || 85;
			rows = r.items;
			threshold = r.threshold;
			measuring = r.measuring ?? [];
			batch = b.batch;
		} catch (e) {
			error = (e as Error).message;
		} finally {
			loading = false;
		}
		restoreScroll();
	}
	load();
	let timer: ReturnType<typeof setTimeout> | undefined;
	$effect(() => {
		clearTimeout(timer);
		if (measuring.length) timer = setTimeout(load, 3000);
		else if (batch?.state === 'running' || rows.some((r) => r.state === 'in_progress')) timer = setTimeout(load, 10000);
	});
	onDestroy(() => clearTimeout(timer));

	const synced = (s: SubtitleState) => s === 'synced' || s === 'validated';
	const libraries = $derived([...new Map(rows.map((r) => [r.library_key, r.library_title])).entries()]);
	const audioLangs = $derived([...new Set(rows.flatMap((r) => r.audio))].toSorted((a, b) => langName(a).localeCompare(langName(b))));
	const inLibrary = $derived(rows.filter((r) => (!library || r.library_key === library) && (!audio || r.audio.includes(audio))));
	// Ignored rows (#195) are out of the counts and the in-sync bar.
	const isIgnored = (r: SubtitleOverviewRow) => r.state === 'ignored' || r.state === 'skipped_audio';
	const ignoredCount = $derived(inLibrary.filter(isIgnored).length);
	const counted = $derived(inLibrary.length - ignoredCount);
	const inSync = $derived(inLibrary.filter((r) => synced(r.state) && !lowAI(r)).length);
	const summary = $derived.by(() => {
		const n = { ok: 0, fix: 0, work: 0, warn: 0 };
		for (const r of inLibrary) if (!isIgnored(r)) n[partOf(r)]++;
		return [
			{ key: 'ok', n: n.ok, cls: 'bg-grass' }, { key: 'fix', n: n.fix, cls: 'bg-cherry' },
			{ key: 'work', n: n.work, cls: 'bg-sky' }, { key: 'warn', n: n.warn, cls: 'bg-sun' }
		];
	});
	const langs = $derived([...new Set(inLibrary.map((r) => r.lang))]);
	const count = (f: Filter) => inLibrary.filter((r) => inFilter(r, f)).length;
	const waiting = $derived(inLibrary.filter((r) => r.state === 'ready').length);
	const running = $derived(inLibrary.filter((r) => r.state === 'in_progress').length);

	// One row per show (its episodes in the filter) or movie, worst first.
	type Group = { key: string; title: string; show: boolean; rows: SubtitleOverviewRow[] };
	const matches = (r: SubtitleOverviewRow, q: string) => r.title.toLowerCase().includes(q) || !!r.show_title?.toLowerCase().includes(q);
	const groups = $derived.by(() => {
		const q = query.trim().toLowerCase();
		const m = new Map<string, Group>();
		for (const r of inLibrary) {
			if (!inFilter(r, filter) || (q && !matches(r, q))) continue;
			const key = r.type === 'episode' ? `show:${r.show_key}` : r.rating_key;
			let g = m.get(key);
			if (!g) m.set(key, (g = { key, title: r.type === 'episode' ? (r.show_title ?? '') : r.title, show: r.type === 'episode', rows: [] }));
			g.rows.push(r);
		}
		return [...m.values()].toSorted((a, b) => worst(a) - worst(b) || b.rows.length - a.rows.length || a.title.localeCompare(b.title));
	});
	const visible = $derived(groups.slice(0, limit));
	// Worst first: no subtitle, then by sync score, then the rest.
	function rank(r: SubtitleOverviewRow) {
		switch (r.state) {
			case 'missing': return -1;
			case 'desync': return r.check?.score ?? 0;
			case 'ready': return 150;
			case 'error': return 200;
			case 'missing_audio': return 250;
			case 'unchecked': return 300;
			case 'in_progress': return 350;
			case 'synced': return 400 + (100 - (r.check?.score ?? 100));
			default: return 600;
		}
	}
	const worst = (g: Group) => Math.min(...g.rows.map(rank));

	// What a row's state says.
	const badges: Record<SubtitleState, { label: string; cls: string }> = {
		missing: { label: 'No subtitle', cls: 'bg-cherry' },
		missing_audio: { label: 'No subtitle', cls: 'bg-sun' },
		missing_no_ref: { label: 'No reference', cls: 'bg-paper' },
		skipped_audio: { label: 'Ignored', cls: 'bg-paper' },
		ignored: { label: 'Ignored', cls: 'bg-paper' },
		desync: { label: 'Out of sync', cls: 'bg-sun' },
		unchecked: { label: 'Not measured', cls: 'bg-paper' },
		error: { label: 'Not measured', cls: 'bg-sun' },
		synced: { label: 'In sync', cls: 'bg-grass' },
		validated: { label: 'Validated', cls: 'bg-grass' },
		no_reference: { label: 'No reference', cls: 'bg-paper' },
		forced_only: { label: 'Forced only', cls: 'bg-paper' },
		in_progress: { label: 'In progress', cls: 'bg-sky' },
		ready: { label: 'Waiting for review', cls: 'bg-sun' }
	};
	function badge(r: SubtitleOverviewRow): { text: string; cls: string } {
		if (r.ai_check && (r.state === 'synced' || r.state === 'validated' || r.state === 'desync'))
			return { text: `${badges[r.state].label} · ✦ ${r.ai_check.score}`, cls: lowAI(r) ? 'bg-sun' : badges[r.state].cls };
		const b = badges[r.state];
		if (r.state === 'skipped_audio') return { text: `⊘ Ignored · ${langName(r.lang)} audio`, cls: b.cls };
		if (r.state === 'ignored') return { text: '⊘ Ignored', cls: b.cls };
		if ((r.state === 'desync' || r.state === 'synced') && r.check) return { text: `${b.label} · ${r.check.score} %`, cls: b.cls };
		return { text: b.label, cls: b.cls };
	}
	function groupBadge(g: Group): { text: string; cls: string } {
		if (!g.show) return badge(g.rows[0]);
		const n = g.rows.length;
		if (filter === 'all') {
			const off = g.rows.filter((r) => inFilter(r, 'attention')).length;
			return off ? { text: `${off} to fix`, cls: 'bg-cherry' } : { text: `${n} episode${n === 1 ? '' : 's'}`, cls: 'bg-paper' };
		}
		if (filter === 'ignored') return badge(g.rows[0]);
		const b = badges[g.rows[0].state];
		return { text: filter === 'attention' ? `${n} to fix` : `${n} ${b.label.toLowerCase()}`, cls: filter === 'attention' ? 'bg-cherry' : b.cls };
	}
	// A show's status bar (#213): every episode of the show in the library and audio filters,
	// whatever the state filter or search, ignored ones left out.
	type Part = { key: 'ok' | 'fix' | 'work' | 'warn'; n: number; cls: string; name: string };
	type Bar = { total: number; parts: Part[]; label: string; dot: string; aria: string };
	const showRows = $derived.by(() => {
		const m = new Map<string, SubtitleOverviewRow[]>();
		for (const r of inLibrary) {
			if (r.type !== 'episode' || isIgnored(r)) continue;
			const k = r.show_key ?? '';
			const l = m.get(k);
			if (l) l.push(r);
			else m.set(k, [r]);
		}
		return m;
	});
	const partOf = (r: SubtitleOverviewRow): Part['key'] =>
		lowAI(r) || r.state === 'missing' || r.state === 'desync' ? 'fix'
			: synced(r.state) ? 'ok'
			: r.state === 'in_progress' || r.state === 'ready' ? 'work'
			: 'warn';
	const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`;
	function showBar(showKey: string): Bar | null {
		const eps = showRows.get(showKey);
		if (!eps?.length) return null;
		const c = { ok: 0, fix: 0, work: 0, warn: 0 };
		const sub = { missing: 0, desync: 0, low: 0, prog: 0, rev: 0, forced: 0, noref: 0, unm: 0, other: 0 };
		for (const r of eps) {
			c[partOf(r)]++;
			if (lowAI(r)) sub.low++;
			else if (r.state === 'missing') sub.missing++;
			else if (r.state === 'desync') sub.desync++;
			else if (r.state === 'in_progress') sub.prog++;
			else if (r.state === 'ready') sub.rev++;
			else if (r.state === 'forced_only') sub.forced++;
			else if (r.state === 'no_reference' || r.state === 'missing_no_ref') sub.noref++;
			else if (r.state === 'unchecked' || r.state === 'error') sub.unm++;
			else if (r.state === 'missing_audio') sub.other++;
		}
		const parts: Part[] = [
			{ key: 'ok', n: c.ok, cls: 'bg-grass', name: 'in sync' },
			{ key: 'fix', n: c.fix, cls: 'bg-cherry', name: 'to fix' },
			{ key: 'work', n: c.work, cls: 'bg-sky', name: 'in progress or waiting for review' },
			{ key: 'warn', n: c.warn, cls: 'bg-sun', name: 'warnings' }
		];
		let label: string, dot: string;
		if (c.fix) [label, dot] = [`${c.fix} to fix`, 'bg-cherry'];
		else if (c.work) [label, dot] = [sub.prog && sub.rev ? `${c.work} being worked on` : sub.rev ? `${c.work} to review` : `${c.work} in progress`, 'bg-sky'];
		else if (c.warn) {
			const one = (sub.forced === c.warn && `${c.warn} forced only`) || (sub.noref === c.warn && `${c.warn} no reference`) || (sub.unm === c.warn && `${c.warn} not measured`);
			[label, dot] = [one || `${c.warn} warnings`, 'bg-sun'];
		} else [label, dot] = ['✓ All in sync', 'bg-grass'];
		// The tooltip: each state with its count.
		const detail = [
			[c.ok, 'in sync'], [sub.missing, 'no subtitle'], [sub.desync, 'out of sync'], [sub.low, 'low ✦ AI check'],
			[sub.prog, 'in progress'], [sub.rev, 'waiting for review'], [sub.forced, 'forced only'], [sub.noref, 'no reference'],
			[sub.unm, 'not measured'], [sub.other, 'no subtitle (audio in that language)']
		].filter(([n]) => n).map(([n, w]) => `${n} ${w}`);
		return { total: eps.length, parts, label, dot, aria: `${plural(eps.length, 'episode')} · ${detail.join(' · ')}` };
	}
	// The row's second line: what it is and why it is in this state.
	function detail(r: SubtitleOverviewRow): string {
		const c = r.check;
		const lang = langName(r.lang);
		const w = r.work;
		switch (r.state) {
			case 'missing': return `no ${lang} subtitle${c?.reference_lang ? ` · reference ${c.reference_kind} ${langName(c.reference_lang)}` : ''}`;
			case 'missing_audio': return `no ${lang} subtitle (the audio is ${lang})`;
			case 'missing_no_ref': return `no ${lang} subtitle, nothing to time one against`;
			case 'desync': return `${lang} ${r.source} · ${c?.score ?? 0} % (threshold ${threshold} %)` + aiNote(r);
			case 'synced': return (r.source === 'embedded' ? `${lang} embedded: in sync by design` : `${lang} ${r.source} · ${c?.score ?? 0} %`) + aiNote(r);
			case 'validated': return `${lang} · no reference, ${r.validated === 'manual' ? 'checked by hand' : 'validated by Plex sync and character names'}`;
			case 'unchecked': return `${lang} ${r.source || 'subtitle'} · measured in the background`;
			case 'error': return "its sync couldn't be measured: re-check it";
			case 'no_reference': return `${lang} subtitle · no reference to measure it against`;
			case 'forced_only': return `only a forced ${lang} subtitle`;
			case 'skipped_audio': return `${lang} audio · the setting skips such videos`;
			case 'ignored': return `ignored by you${r.ignored_at ? `, ${shortDate(r.ignored_at)}` : ''}`;
			case 'in_progress':
				if (w?.kind === 'ai') return `✦ AI translation · ${w.step ?? 'queued'}${w.total ? ` ${w.done ?? 0}/${w.total}` : ''}`;
				return w?.until ? 'Find subtitles · waiting for the download quota' : 'Find subtitles · queued or searching';
			case 'ready': return `${w?.kind === 'ai' ? '✦ AI translation' : 'Find subtitles'}${w && w.score >= 0 ? ` · sync ${w.score} %` : ''}`;
		}
	}
	const aiNote = (r: SubtitleOverviewRow) =>
		r.ai_check ? ` · ✦ AI checks score ${r.ai_check.score}${r.ai_check.verdict === 'match' ? '' : ` (${r.ai_check.verdict.replace('_', ' ')})`}` : '';
	function groupDetail(g: Group): string {
		if (!g.show) {
			const r = g.rows[0];
			return `Movie${r.year ? ` · ${r.year}` : ''} · ${detail(r)}`;
		}
		const seasons = [...new Set(g.rows.map((r) => r.season_index ?? 0))].toSorted((a, b) => a - b);
		const span = seasons.length === 1 ? `season ${seasons[0]}` : `seasons ${seasons[0]}–${seasons.at(-1)}`;
		const n = g.rows.length;
		const ig = g.rows[0].state === 'ignored' && filter === 'ignored' ? ` · ${detail(g.rows[0])}` : '';
		return `Show · ${span} · ${n} episode${n === 1 ? '' : 's'}${ig}`;
	}
	// A row opens the item; a ready one opens the review queue, a running one its job.
	const itemHref = (r: SubtitleOverviewRow) => subtitlesHref(r.rating_key, r.lang);
	const badgeHref = (r: SubtitleOverviewRow) =>
		r.state === 'ready' ? '/subtitles/review' : r.state === 'in_progress' && r.work?.job_id ? `/jobs/${r.work.job_id}` : itemHref(r);

	// A show's row opens in place on its episodes.
	let open = $state(new Set<string>());
	// Import subtitle files… (#253): one season's dialog, also opened from a job's link (?import=id).
	let importing = $state<{ key: string; title: string; id?: string } | null>(null);
	const bySeason = (a: SubtitleOverviewRow, b: SubtitleOverviewRow) => (a.season_index ?? 0) - (b.season_index ?? 0) || (a.episode_index ?? 0) - (b.episode_index ?? 0);
	const importParam = new URLSearchParams(location.search).get('import');
	if (importParam) importing = { key: '', title: '', id: importParam };
	function toggleOpen(key: string) {
		const next = new Set(open);
		if (!next.delete(key)) next.add(key);
		open = next;
	}

	// Selection: whole rows; the bar acts on every item in them.
	let selected = $state(new Set<string>());
	let last = -1;
	function pick(i: number, e: MouseEvent) {
		const on = !selected.has(visible[i].key);
		const next = new Set(selected);
		const [a, b] = e.shiftKey && last >= 0 ? [Math.min(last, i), Math.max(last, i)] : [i, i];
		for (let k = a; k <= b; k++) on ? next.add(visible[k].key) : next.delete(visible[k].key);
		selected = next;
		last = i;
	}
	const picked = $derived(groups.filter((g) => selected.has(g.key)));
	const pickedItems = $derived(picked.flatMap((g) => g.rows));
	const unit = (n: number, show: boolean) => `${n} ${show ? 'episode' : 'item'}${n === 1 ? '' : 's'}`;
	function setFilter(f: Filter) {
		filter = f;
		selected = new Set();
		limit = 100;
	}

	// The plan sheet: each button starts one job; the sheet leaves out what it can't do.
	let plan = $state<{ title: string; subtitle: string; items: PlanItem[]; mode: PlanMode } | null>(null);
	const asPlan = (r: SubtitleOverviewRow): PlanItem => ({
		rating_key: r.rating_key, lang: r.lang, state: r.state,
		label: r.type === 'episode' ? `${r.show_title} ${episodeCode(r)}` : r.title
	});
	function openPlan(mode: PlanMode) {
		const shows = picked.every((g) => g.show);
		const n = pickedItems.length;
		plan = {
			title: `${mode === 'translate' ? '✦ Translate with AI' : mode === 'check' ? '✦ Check with AI' : 'Find subtitles'} · ${unit(n, shows)}`,
			subtitle: picked.length === 1 ? picked[0].title : `${picked.length} ${shows ? 'shows' : 'titles'} · ${unit(n, shows)}`,
			items: pickedItems.map(asPlan),
			mode
		};
	}

	// An item Plex holds more than once (#117): its external tracks per file, "French ×2".
	function tracksOf(langs: string[]): string {
		if (!langs.length) return 'No external subtitle';
		const n = new Map<string, number>();
		for (const l of langs) n.set(l, (n.get(l) ?? 0) + 1);
		return 'External: ' + [...n].map(([l, k]) => `${langName(l)}${k > 1 ? ` ×${k}` : ''}`).join(', ');
	}

	// Delete external subtitles… (#115): counts first, deletes after the red button.
	let deleting = $state<{ keys: string[]; lang: string; unit: string } | null>(null);
	// Re-check: queued on the server, measured in the background.
	async function recheck() {
		error = null;
		try {
			measuring = (await api<{ measuring: string[] }>('POST', '/api/subtitles/recheck', { keys: pickedItems.map((r) => r.rating_key) })).measuring ?? [];
			selected = new Set();
		} catch (e) {
			error = (e as Error).message;
		}
	}
	// Ignore… and Stop ignoring (#195): asks first, then a toast offers Undo.
	let ignoring = $state<{ keys: string[]; title: string; shows: number; movies: number; episodes: number } | null>(null);
	let undo = $state<{ keys: string[]; text: string } | null>(null);
	let status = $state<string | null>(null);
	let undoTimer: ReturnType<typeof setTimeout> | undefined;
	onDestroy(() => clearTimeout(undoTimer));
	const groupKeys = (gs: Group[]) => gs.map((g) => g.rows[0].rating_key); // an episode stands for its show
	function askIgnore() {
		const shows = picked.filter((g) => g.show);
		ignoring = {
			keys: groupKeys(picked), title: picked.length === 1 ? picked[0].title : '',
			// every episode of the shows, not only those in this filter
			shows: shows.length, movies: picked.length - shows.length,
			episodes: rows.filter((r) => r.type === 'episode' && shows.some((g) => g.rows[0].show_key === r.show_key)).length
		};
	}
	function ignored() {
		const p = ignoring!;
		const what = p.title || [p.shows ? `${p.shows} show${p.shows === 1 ? '' : 's'}` : '', p.movies ? `${p.movies} movie${p.movies === 1 ? '' : 's'}` : ''].filter(Boolean).join(' and ');
		showUndo(p.keys, `${what} ignored${p.episodes ? ` · ${p.episodes} episode${p.episodes === 1 ? '' : 's'}` : ''}`);
		selected = new Set();
		load();
	}
	function showUndo(keys: string[], text: string) {
		clearTimeout(undoTimer);
		undo = { keys, text };
		undoTimer = setTimeout(() => (undo = null), 10000);
	}
	async function setIgnore(keys: string[], on: boolean) {
		error = null;
		try {
			await api('POST', '/api/subtitles/ignore', { keys, ignore: on });
		} catch (e) {
			error = (e as Error).message;
		}
		load();
	}
	async function undoIgnore() {
		const u = undo!;
		clearTimeout(undoTimer);
		undo = null;
		await setIgnore(u.keys, false);
	}
	// In the Ignored filter only what you ignored can be stopped; the audio setting is changed in Settings.
	const pickedIgnored = $derived(picked.filter((g) => g.rows[0].state === 'ignored'));
	async function stopIgnoring() {
		const gs = pickedIgnored;
		await setIgnore(groupKeys(gs), false);
		selected = new Set();
		const text = gs.length === 1 ? `${gs[0].title}: no longer ignored` : `${gs.length} no longer ignored`;
		clearTimeout(undoTimer);
		undo = null;
		status = text;
		setTimeout(() => (status = null), 6000);
	}
	const hint = $derived(filters.find((f) => f.value === filter)!.hint);
</script>

<svelte:head><title>Subtitles · Metadatarr</title></svelte:head>

<div class="flex flex-wrap items-end justify-between gap-4">
	<div>
		<h1 class="text-3xl font-semibold">Subtitles</h1>
		{#if !loading}
			<div class="mt-2 flex flex-wrap items-center gap-3 text-sm">
				<span class="text-muted">Every movie and episode{langs.length === 1 ? `, ${langName(langs[0])}` : ''} · {counted} items{#if ignoredCount}{' '}·
					<button type="button" class="text-ink underline" onclick={() => setFilter('ignored')}>⊘ {ignoredCount} ignored</button>{/if}</span>
				<div class="h-3 w-40 overflow-hidden rounded-full border-2 border-line bg-card" role="progressbar" aria-valuemin="0"
					aria-valuemax={counted} aria-valuenow={inSync} aria-label="In sync">
					<div class="flex h-full">
						{#each summary as p (p.key)}
							{#if p.n}<div class="h-full {p.cls} {p.key === 'ok' ? '' : 'border-l-2 border-line'}" style="width:{(p.n / counted) * 100}%;min-width:5px"></div>{/if}
						{/each}
					</div>
				</div>
				<span class="text-muted">{inSync} in sync</span>
			</div>
		{/if}
	</div>
	<div class="flex flex-wrap items-center gap-3 text-sm">
		{#if running}<a href="/jobs" class="underline">{running} in progress</a>{/if}
		{#if batch?.items.length}<a href="/subtitles/batch" class="underline">Last Find subtitles run</a>{/if}
		{#if waiting}
			<a href="/subtitles/review" class="btn-sticker px-4 py-1.5 font-semibold">{waiting} waiting for review · Review</a>
		{/if}
	</div>
</div>

{#if error}<p class="mt-4 text-danger" role="alert">{error}</p>{/if}

<div class="mt-6 flex flex-wrap items-center gap-2 text-sm">
	<div class="hidden flex-wrap gap-1.5 md:flex" role="tablist" aria-label="Filter">
		{#each filters as f (f.value)}
			{@const n = count(f.value)}
			{#if n || f.value === 'all' || f.value === 'attention' || f.value === filter}
				<button type="button" role="tab" aria-selected={filter === f.value} title={f.hint}
					class="rounded-full border-2 border-line px-3 py-0.5 font-semibold {filter === f.value ? 'bg-ink text-paper' : 'bg-card'}"
					onclick={() => setFilter(f.value)}>{f.label} <span class="opacity-70">{n}</span></button>
			{/if}
		{/each}
	</div>
	<select value={filter} onchange={(e) => setFilter(e.currentTarget.value as Filter)} aria-label="Filter" class="input-sticker w-full px-2 py-1.5 md:hidden">
		{#each filters as f (f.value)}<option value={f.value}>{f.label} ({count(f.value)})</option>{/each}
	</select>
	<span class="flex-1"></span>
	{#if libraries.length > 1}
		<select bind:value={library} aria-label="Library" class="input-sticker px-2 py-1">
			<option value="">All libraries</option>
			{#each libraries as [k, t] (k)}<option value={k}>{t}</option>{/each}
		</select>
	{/if}
	{#if audioLangs.length > 1}
		<select bind:value={audio} aria-label="Audio language" class="input-sticker px-2 py-1">
			<option value="">Any audio</option>
			{#each audioLangs as l (l)}<option value={l}>{flag(l)} {langName(l)}</option>{/each}
		</select>
	{/if}
	<input bind:value={query} type="search" aria-label="Search" placeholder="Search a title or show" class="input-sticker w-56 px-3 py-1" />
</div>
<p class="mt-2 text-sm text-muted">
	{hint}
	{#if filter === 'ignored'}The audio setting is in <a href="/settings" class="underline">Settings</a>.{/if}
</p>
{#if measuring.length}
	<p class="mt-1 text-sm" role="status">◐ Re-checking {measuring.length} in the background (only reads from Plex); the list refreshes on its own.</p>
{/if}

{#if loading}
	<p class="mt-4 text-muted">Loading…</p>
{:else if !rows.length}
	<p class="mt-4 card-sticker p-4">No movies or episodes yet: scan a library first.</p>
{:else if !groups.length}
	<p class="mt-4 card-sticker p-4">{query ? 'Nothing matches.' : filter === 'attention' ? 'Nothing to fix: every subtitle is there and in sync. 🎉' : 'Nothing here.'}</p>
{:else}
	<div class="mt-3 card-sticker p-0">
		<ul>
			{#each visible as g, i (g.key)}
				{@const b = groupBadge(g)}
				{@const bar = g.show && filter !== 'ignored' ? showBar(g.rows[0].show_key ?? '') : null}
				{@const opened = g.show && open.has(g.key)}
				{@const r0 = g.rows[0]}
				<li class="border-b border-line/20 last:border-b-0 {selected.has(g.key) ? 'bg-sun/15' : ''}">
					<!-- On a phone the badge and the button go to a second line, under the title. -->
					<div class="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-4 py-2.5 sm:flex-nowrap">
						<input type="checkbox" aria-label="Select {g.title}" checked={selected.has(g.key)} onclick={(e) => pick(i, e)} />
						{#if g.show}
							<button type="button" class="w-4 text-muted" aria-expanded={opened} aria-label="{opened ? 'Close' : 'Open'} {g.title}"
								onclick={() => toggleOpen(g.key)}>{opened ? '▾' : '▸'}</button>
						{:else}<span class="w-4"></span>{/if}
						<img src="/api/items/{g.show ? r0.show_key : r0.rating_key}/image/poster?w=80" alt="" loading="lazy" width="32" height="48"
							class="h-12 w-8 rounded border-2 border-line object-cover" onerror={(e) => ((e.currentTarget as HTMLElement).style.visibility = 'hidden')} />
						<div class="min-w-0 flex-1">
							{#if g.show}
								<button type="button" class="text-left font-semibold hover:underline" onclick={() => toggleOpen(g.key)}>{g.title}</button>
							{:else}
								<a href={itemHref(r0)} class="font-semibold hover:underline">{g.title}</a>
								{@const vs = r0.versions ?? []}
								{#if vs.length > 1}<span class="ml-1 rounded-full border border-line bg-sky/40 px-2 text-xs" title={vs.map((v) => `${v.resolution || 'version'}: ${tracksOf(v.external)}`).join('\n')}>{vs.length} versions · {vs.map((v) => v.resolution).filter(Boolean).join(' / ')}</span>{/if}
							{/if}
							{#if !library && libraries.length > 1}<span class="ml-1 text-xs text-muted">{r0.library_title}</span>{/if}
							<span class="block truncate text-sm text-muted">{groupDetail(g)}</span>
						</div>
						<div class="flex w-full items-center gap-3 pl-7 sm:contents">
							{#if g.show}
								{#if bar}
									<button type="button" class="flex min-w-0 flex-1 items-center gap-2 text-xs sm:w-72 sm:flex-none" title={bar.aria}
										aria-expanded={opened} onclick={() => toggleOpen(g.key)}>
										<span class="flex h-3 min-w-0 flex-1 overflow-hidden rounded-full border-2 border-line bg-paper" role="img" aria-label={bar.aria}>
											{#each bar.parts as p, pi (p.key)}
												{#if p.n}<span class="h-full {p.cls} {pi && bar.parts.slice(0, pi).some((x) => x.n) ? 'border-l-2 border-line' : ''}" style="flex:{p.n} 1 0;min-width:5px"></span>{/if}
											{/each}
										</span>
										<span class="inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap font-semibold text-ink sm:w-28"><span class="inline-block size-2.5 rounded-full border border-line {bar.dot}"></span>{bar.label}</span>
									</button>
								{:else}
									<span class="badge-sticker whitespace-nowrap rounded-full px-2.5 py-0.5 text-xs font-semibold {b.cls}">{b.text}</span>
								{/if}
								<a href="/items/{r0.show_key}" class="btn-sticker whitespace-nowrap bg-card px-3 py-1 text-ink">Open show →</a>
							{:else}
								<a href={badgeHref(r0)} class="badge-sticker whitespace-nowrap rounded-full px-2.5 py-0.5 text-xs font-semibold {b.cls}">{b.text}</a>
								<a href={itemHref(r0)} class="btn-sticker whitespace-nowrap bg-card px-3 py-1 text-ink">Open item →</a>
							{/if}
						</div>
					</div>
					{#if opened}
						<ul class="border-t border-line/20 bg-paper/50 pb-1" aria-label="Episodes of {g.title}">
							{#each g.rows.toSorted((a, b) => (a.season_index ?? 0) - (b.season_index ?? 0) || (a.episode_index ?? 0) - (b.episode_index ?? 0)) as r, ri (r.rating_key)}
								{@const st = badge(r)}
								{#if ri === 0 || g.rows.toSorted(bySeason)[ri - 1].season_index !== r.season_index}
									{@const sr = g.rows.filter((x) => x.season_index === r.season_index)}
									{@const lacking = sr.filter((x) => ['no_reference', 'missing_no_ref', 'missing'].includes(x.state)).length}
									<!-- A season line with its shortcut to import subtitle files (#253, storyboard 20g) -->
									<li class="flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-line/20 bg-card/60 py-1.5 pr-4 pl-10 text-sm font-semibold first:border-t-0 sm:pl-[5.75rem]">
										<span>Season {r.season_index} · {sr.length} episode{sr.length === 1 ? '' : 's'}{lacking ? ` · ${lacking} with no reference` : ''}</span>
										{#if r.season_key}
											<button type="button" class="ml-auto rounded-full border-2 border-line px-3 py-0.5 text-xs {lacking ? 'bg-sun text-ink' : 'bg-card font-normal underline'}"
												onclick={() => (importing = { key: r.season_key ?? '', title: `${g.title} · season ${r.season_index}` })}>⇪ Import subtitle files…</button>
										{/if}
									</li>
								{/if}
								{@const vs = r.versions ?? []}
								<li class="flex items-center gap-3 py-1.5 pr-4 pl-10 text-sm sm:pl-[5.75rem]">
									<span class="w-16 shrink-0 font-mono text-xs text-muted">{episodeCode(r)}</span>
									<a href={itemHref(r)} class="min-w-0 flex-1 truncate hover:underline">{r.title}
										{#if vs.length > 1}<span class="ml-2 rounded-full border border-line bg-sky/40 px-2 text-xs" title="Plex holds {vs.length} files of this episode">{vs.length} versions{vs[0].resolution ? ` · ${vs[0].resolution}` : ''}</span>{/if}</a>
									<span class="hidden w-56 truncate text-xs text-muted sm:block" title={detail(r)}>{detail(r)}</span>
									<a href={badgeHref(r)} class="badge-sticker whitespace-nowrap rounded-full px-2.5 py-0.5 text-xs font-semibold {st.cls}">{st.text}</a>
								</li>
							{/each}
						</ul>
					{/if}
				</li>
			{/each}
		</ul>
		{#if selected.size && filter === 'ignored'}
			<div class="sticky bottom-0 z-10 flex flex-wrap items-center gap-2 rounded-b-[inherit] bg-ink px-4 py-2.5 text-sm text-paper" role="toolbar" aria-label="Selected">
				<b class="mr-1">{picked.length} selected{picked.some((g) => g.show) ? ` · ${unit(pickedItems.length, picked.every((g) => g.show))}` : ''}</b>
				{#if pickedIgnored.length}
					<button type="button" class="btn-sticker px-3 py-1 font-semibold" onclick={stopIgnoring}>Stop ignoring{pickedIgnored.length < picked.length ? ` ${pickedIgnored.length}` : ''}</button>
					<span class="text-xs opacity-80">{pickedIgnored.length === 1 && pickedIgnored[0].show ? `The show comes back with the state it has today.` : 'They come back with the state they have today.'}</span>
				{/if}
				{#if pickedIgnored.length < picked.length}
					<span class="text-xs opacity-80">Skipped by the audio setting: change it in <a href="/settings" class="underline">Settings</a>.</span>
				{/if}
				<span class="flex-1"></span>
				<button type="button" class="px-2 underline" onclick={() => (selected = new Set())}>Clear</button>
			</div>
		{:else if selected.size}
			<div class="sticky bottom-0 z-10 flex flex-wrap items-center gap-2 rounded-b-[inherit] bg-ink px-4 py-2.5 text-sm text-paper" role="toolbar" aria-label="Selected">
				<b class="mr-1">{picked.length} selected · {unit(pickedItems.length, picked.every((g) => g.show))} · each button starts one job</b>
				<button type="button" class="btn-sticker px-3 py-1 font-semibold" onclick={() => openPlan('ai_checks')}>Find subtitles…</button>
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => openPlan('translate')}>✦ Translate with AI…</button>
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => openPlan('check')}
					title="Scores the subtitle Plex has: its sync and the AI's reading of its lines. Nothing is written to Plex.">✦ Check with AI…</button>
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={recheck} title="Measures the sync again, in the background (only reads from Plex)">Re-check</button>
				<button type="button" class="btn-sticker bg-cherry px-3 py-1 text-ink" onclick={() => (deleting = { keys: pickedItems.map((r) => r.rating_key), lang: pickedItems[0].lang, unit: picked.every((g) => g.show) ? 'episode' : 'item' })}>Delete external subtitles…</button>
				<span class="hidden h-6 w-0.5 bg-muted sm:block" aria-hidden="true"></span>
				<button type="button" class="btn-sticker bg-paper px-3 py-1 text-ink" onclick={askIgnore}
					title="Not a job: the shows and movies leave Needs attention and the jobs. Asks first, can be undone.">⊘ Ignore…</button>
				<span class="flex-1"></span>
				<button type="button" class="px-2 underline" onclick={() => (selected = new Set())}>Clear</button>
			</div>
		{/if}
	</div>
	{#if groups.length > limit}
		<button type="button" class="btn-sticker mt-3 bg-card px-3 py-1 text-sm text-ink" onclick={() => (limit += 200)}>Show more ({groups.length - limit} left)</button>
	{/if}
	<p class="mt-2 text-sm text-muted">Worst first. A show opens on its episodes. Tick rows (Shift-click for a range): the bar starts a job on all of them, or ignores them.</p>
{/if}

{#if plan}
	<PlanSheet title={plan.title} subtitle={plan.subtitle} items={plan.items} mode={plan.mode} onclose={() => (plan = null)} />
{/if}
{#if importing}<ImportSubtitleFiles scopeKey={importing.key} scopeTitle={importing.title} importId={importing.id ?? ''} onclose={() => (importing = null)} ondone={load} />{/if}
{#if ignoring}
	<IgnoreDialog {...ignoring} ondone={ignored} onclose={() => (ignoring = null)} />
{/if}
{#if undo || status}
	<div role="status" class="fixed right-4 bottom-4 left-4 z-30 flex items-center gap-4 rounded-2xl bg-ink px-4 py-3 text-paper shadow-[4px_4px_0_var(--color-sun)] sm:left-auto">
		<span class="flex-1">{undo?.text ?? status}</span>
		{#if undo}<button type="button" class="font-semibold text-sun underline" onclick={undoIgnore}>Undo</button>{/if}
	</div>
{/if}
{#if deleting}
	<DeleteExternalDialog keys={deleting.keys} lang={deleting.lang} unit={deleting.unit}
		ondone={() => { selected = new Set(); load(); }} onclose={() => (deleting = null)} />
{/if}
