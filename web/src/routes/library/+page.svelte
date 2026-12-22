<script lang="ts">
	import { onDestroy } from 'svelte';
	import { afterNavigate, beforeNavigate, goto, snapshot } from '$app/navigation';
	import { page } from '$app/state';
	import { api, type CheckView } from '#lib/api.ts';
	import { catalog, loadCatalog, loadSubtitles } from '#lib/catalog.svelte.ts';
	import { checksMin } from '#lib/checksMin.svelte.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import ImportPicker from '#lib/components/ImportPicker.svelte';
	import ImportSubtitleFiles from '#lib/components/ImportSubtitleFiles.svelte';
	import ItemPanel from '#lib/components/ItemPanel.svelte';
	import LibraryActions from '#lib/components/LibraryActions.svelte';
	import LibraryFilters from '#lib/components/LibraryFilters.svelte';
	import LibraryRows from '#lib/components/LibraryRows.svelte';
	import Menu from '#lib/components/Menu.svelte';
	import Screen from '#lib/components/Screen.svelte';
	import StatesHelp from '#lib/components/StatesHelp.svelte';
	import { bytes } from '#lib/api.ts';
	import { langName } from '#lib/flags.ts';
	import { frame, refreshStatus } from '#lib/frame.svelte.ts';
	import {
		applyFilters, columnNames, facets, facetShort, fill, fixedOptions, fromQuery, misses, needsOf, OTHER_AUDIO, sameFilters, sizeOf, sortRows, subStates, toQuery, toRows,
		views as builtIn, type Column, type Facet, type Filters, type Option, type Row, type SortKey, type View
	} from '#lib/library.ts';
	import { leave, savedQuery, saveQuery, setTrail } from '#lib/nav.svelte.ts';

	// Every item of every library, in one list (#257): a view is a set of
	// filters, a sort and columns; a row opens beside the list.
	const STORE = 'library';

	function stored<T>(key: string, fallback: T): T {
		try {
			return JSON.parse(localStorage.getItem(`metadatarr.library.${key}`) ?? 'null') ?? fallback;
		} catch {
			return fallback;
		}
	}
	function store(key: string, value: unknown) {
		try {
			localStorage.setItem(`metadatarr.library.${key}`, JSON.stringify(value));
		} catch {
			// storage unavailable: kept for this page only
		}
	}

	// ---- Data
	let checks = $state.raw<CheckView[]>([]);
	let failed = $state('');
	const loading = $derived(!catalog.loaded && !failed);
	const fail = (e: unknown) => (failed = (e as Error).message);
	async function load() {
		try {
			const [c] = await Promise.all([api<{ checks: CheckView[] }>('GET', '/api/checks'), loadCatalog()]);
			checks = c.checks;
			failed = '';
		} catch (e) {
			fail(e);
		}
	}
	load();
	// Work in the background shows up on its own; a finished scan reads everything again.
	let timer: ReturnType<typeof setTimeout> | undefined;
	$effect(() => {
		clearTimeout(timer);
		const wait = catalog.measuring.length ? 3000 : catalog.working ? 10_000 : 0;
		if (wait) timer = setTimeout(() => loadSubtitles().catch(fail), wait);
	});
	onDestroy(() => clearTimeout(timer));
	const scanning = $derived(frame.status?.scan?.status === 'running');
	let wasScanning = false;
	$effect(() => {
		if (wasScanning && !scanning) load();
		wasScanning = scanning;
	});
	async function scan() {
		try {
			await api('POST', '/api/scans', { library_key: filters.library?.length === 1 ? filters.library[0] : '' });
		} catch (e) {
			fail(e);
		}
		refreshStatus();
	}

	// ---- View, filters and sort, kept in the URL
	let own = $state<View[]>(stored('views', []));
	// Nothing about hard links shows without the media folders (#287).
	const views = $derived([...builtIn.filter((v) => v.id !== 'hardlink' || catalog.hardlinks), ...own]);
	const first = new URLSearchParams(location.search);
	const start = fromQuery(['view', ...facets, 'q'].some((k) => first.has(k)) ? first : savedQuery(STORE), [...builtIn, ...stored<View[]>('views', [])]);
	let view = $state.raw(start.view);
	let filters = $state.raw<Filters>(start.filters);
	let sort = $state.raw(start.sort);
	let query = $state(start.query);
	let opened = $state(first.get('item') ?? '');
	let importing = $state<{ key: string; title: string; id?: string } | null>(first.has('import') ? { key: '', title: '', id: first.get('import')! } : null);

	// A library of the menu is a link to this same page.
	afterNavigate((nav) => {
		if (nav.type === 'enter' || nav.from?.url.pathname !== '/library' || !nav.to?.url.search) return;
		({ view, filters, sort, query } = fromQuery(nav.to.url.searchParams, views));
		opened = nav.to.url.searchParams.get('item') ?? '';
		reset();
	});
	$effect(() => {
		const list = toQuery(view, filters, sort, query);
		const qs = new URLSearchParams(list);
		if (opened) {
			qs.set('item', opened);
			// The opened item keeps its own place (tab, draft…).
			const now = new URLSearchParams(location.search);
			for (const k of ['tab', 'lang', 'draft']) if (now.has(k)) qs.set(k, now.get(k)!);
		}
		saveQuery(STORE, qs, list);
	});

	let limit = $state(200);
	snapshot<number>({ id: 'library-rows', capture: () => limit, restore: (n) => (limit = n) });
	function reset() {
		selected = new Set();
		limit = 200;
		document.querySelector('[data-scroll]')?.scrollTo(0, 0);
	}
	function setView(v: View) {
		({ view, filters, sort } = { view: v, filters: v.filters, sort: v.sort });
		query = '';
		sheet = null;
		reset();
	}
	function setFilters(f: Filters) {
		filters = f;
		reset();
	}
	const changed = $derived(!sameFilters(filters, view.filters));
	function setSort(by: SortKey) {
		// Figures and dates start from what matters most: the lowest score, the newest.
		sort = { by, desc: sort.by === by ? !sort.desc : by === 'added' || by === 'updated' || by === 'size' };
	}

	// ---- The list
	const min = $derived(checksMin.value);
	const { entries, libraries, lang } = $derived(catalog);
	const byKey = $derived(new Map(entries.map((e) => [e.item.rating_key, e])));
	const result = $derived(applyFilters(entries, filters, query));
	const unlinkedOnly = $derived(view.id === 'hardlink');
	const rows = $derived(sortRows(toRows(result.kept, view.id === 'new'), sort, unlinkedOnly));
	const visible = $derived(rows.slice(0, limit));
	const viewCounts = $derived(Object.fromEntries(views.map((v) => [v.id, applyFilters(entries, v.filters, '').kept.length])));
	const inLang = $derived(lang || "the library's language");

	const options = $derived.by<Record<Facet, Option[]>>(() => {
		const fixed = (f: Facet) => fixedOptions[f]!.map((o) => ({ ...o, label: fill(o.label, min, inLang) }));
		const audio = Object.keys(result.counts.audio).concat(filters.audio ?? []).filter((l) => l !== OTHER_AUDIO);
		return {
			hardlink: catalog.hardlinks ? fixed('hardlink') : [],
			state: subStates.map((s) => ({ value: s.value, label: fill(s.label, min, ''), tone: s.tone })),
			missing: fixed('missing'), type: fixed('type'), added: fixed('added'), link: fixed('link'), logo: fixed('logo'), score: fixed('score'),
			library: libraries.map((l) => ({ value: l.key, label: l.title })),
			audio: [{ value: OTHER_AUDIO, label: `Not ${inLang}` }, ...[...new Set(audio)].map((l) => ({ value: l, label: langName(l) })).sort((a, b) => a.label.localeCompare(b.label))],
			check: checks.filter((c) => c.enabled).map((c) => ({ value: c.id, label: c.name }))
		};
	});
	const checkNames = $derived(Object.fromEntries(checks.map((c) => [c.id, c.name])));
	const sub = $derived.by(() => {
		const n = result.kept.length;
		if (loading) return '';
		if (view.id === 'new' && !changed) return `${n} added in the last 7 days, newest first`;
		if (view.id === 'hardlink') {
			const size = rows.reduce((s, r) => s + (sizeOf(r, true) ?? 0), 0);
			return `${n.toLocaleString()} film${n === 1 ? '' : 's'} and episodes · ${bytes(size)}`.replace('films and episodes', n === 1 ? 'film or episode' : 'films and episodes');
		}
		return `${view.id === 'subtitles' && lang ? `${lang} · ` : ''}${n.toLocaleString()} item${n === 1 ? '' : 's'}`;
	});

	// More rows as the end comes near.
	let more = $state<HTMLElement>();
	$effect(() => {
		if (!more) return;
		const seen = new IntersectionObserver((es) => es[0].isIntersecting && (limit += 200), { root: document.querySelector('[data-scroll]'), rootMargin: '600px' });
		seen.observe(more);
		return () => seen.disconnect();
	});

	// ---- Columns, kept per view
	let chosen = $state<Record<string, Column[]>>(stored('columns', {}));
	const linkColumns: Column[] = ['hardlink', 'size'];
	const columns = $derived((chosen[view.id] ?? view.columns).filter((c) => catalog.hardlinks || !linkColumns.includes(c)));
	function toggleColumn(c: Column) {
		const all = Object.keys(columnNames) as Column[];
		chosen = { ...chosen, [view.id]: columns.includes(c) ? columns.filter((x) => x !== c) : all.filter((x) => x === c || columns.includes(x)) };
		store('columns', chosen);
	}

	// A link to the view from before the folders were removed.
	$effect(() => {
		if (catalog.loaded && view.id === 'hardlink' && !catalog.hardlinks) setView(builtIn[0]);
	});

	// ---- Selection
	let selected = $state.raw(new Set<string>());
	let picking = $state(false);
	// "Fix these…" of the Overview opens a view with what misses something ticked.
	let tick = first.has('tick');
	$effect(() => {
		if (!tick || !catalog.loaded) return;
		tick = false;
		selected = new Set(result.kept.filter(misses).map((e) => e.item.rating_key));
		picking = phone;
	});
	const picked = $derived([...selected].flatMap((k) => byKey.get(k) ?? []));
	const needy = $derived.by(() => {
		const n = needsOf(picked);
		return view.id === 'hardlink' || n.getSubs.length + n.logos.length + n.texts.count + n.matches.length > 0;
	});
	function select(keys: string[], on: boolean) {
		const next = new Set(selected);
		for (const k of keys) if (on) next.add(k); else next.delete(k);
		selected = next;
	}
	function stopPicking() {
		picking = false;
		selected = new Set();
	}
	$effect(() => {
		frame.busy = phone && picking;
		return () => (frame.busy = false);
	});

	// ---- Opening an item
	const media = matchMedia('(max-width: 767px)');
	let phone = $state(media.matches);
	const resized = () => (phone = media.matches);
	media.addEventListener('change', resized);
	onDestroy(() => media.removeEventListener('change', resized));
	// The part of the item the view is about.
	const tabOf = (r: Row) => (r.open.type !== 'movie' && r.open.type !== 'episode' ? '' : view.id === 'subtitles' ? 'subtitles' : view.id === 'logos' ? 'images' : '');
	const open = (r: Row) => leave(() => show(r));
	function show(r: Row) {
		const tab = tabOf(r);
		if (phone) {
			goto(`/items/${r.open.rating_key}${tab ? `?tab=${tab}` : ''}`);
			return;
		}
		const qs = new URLSearchParams(location.search);
		if (!qs.has('tab') && tab) qs.set('tab', tab);
		qs.delete('lang');
		qs.delete('draft');
		qs.set('item', r.open.rating_key);
		saveQuery(STORE, qs, toQuery(view, filters, sort, query));
		opened = r.open.rating_key;
	}
	// Previous and Next on the item's page walk through these rows.
	beforeNavigate((nav) => {
		if (nav.to?.url.pathname.startsWith('/items/')) setTrail({ name: view.name, keys: [...new Set(rows.map((r) => r.open.rating_key))] });
	});
	const panelTab = $derived(page.url.searchParams.get('tab'));

	// ---- Dialogs and notices
	let sheet = $state<Facet | 'views' | null>(null);
	let help = $state<Facet | null>(null);
	let choosing = $state(false);
	let naming = $state(false);
	let name = $state('');
	const nameTaken = $derived(views.some((v) => v.name.toLowerCase() === name.trim().toLowerCase()));
	function saveView(e: SubmitEvent) {
		e.preventDefault();
		if (!name.trim() || nameTaken) return;
		const v: View = { ...view, id: `own-${Date.now()}`, name: name.trim(), filters, sort, columns, own: true };
		own = [...own, v];
		store('views', own);
		view = v;
		naming = false;
		name = '';
	}
	function deleteView(v: View) {
		const before = own;
		own = own.filter((x) => x.id !== v.id);
		store('views', own);
		if (view.id === v.id) setView(builtIn[0]);
		notify(`View “${v.name}” deleted`, () => {
			own = before;
			store('views', own);
		});
	}

	let notice = $state<{ text: string; undo?: () => void } | null>(null);
	let noticeTimer: ReturnType<typeof setTimeout> | undefined;
	onDestroy(() => clearTimeout(noticeTimer));
	function notify(text: string, undo?: () => void) {
		clearTimeout(noticeTimer);
		notice = { text, undo };
		noticeTimer = setTimeout(() => (notice = null), 10_000);
	}

	let search = $state<HTMLInputElement>();
	let searching = $state(false); // phone: the search field is open
	$effect(() => {
		if (searching) search?.focus();
	});
	const mac = navigator.platform.startsWith('Mac');
	function onkeydown(e: KeyboardEvent) {
		if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
			e.preventDefault();
			search?.focus();
		}
	}
	const active = $derived(facets.filter((f) => filters[f]?.length));
	const openedShow = $derived.by(() => {
		const e = byKey.get(opened);
		return e?.show?.rating_key ?? (e?.item.type === 'show' ? e.item.rating_key : '');
	});
</script>

<svelte:window {onkeydown} />
<svelte:head><title>{view.name} · Library · Metadatarr</title></svelte:head>

{#snippet searchField(cls: string)}
	<span class="relative {cls}">
		<Icon name="search" size={16} class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" />
		<input bind:this={search} bind:value={query} type="search" class="field w-full pl-9 {phone ? '' : 'pr-14'}" aria-label="Search" placeholder="Search title, show, language…" oninput={() => (limit = 200)} />
		{#if !phone && !query}<kbd class="pointer-events-none absolute top-1/2 right-2.5 -translate-y-1/2 rounded border border-line px-1.5 font-mono text-[11px] text-muted">{mac ? '⌘K' : 'Ctrl K'}</kbd>{/if}
	</span>
{/snippet}
{#snippet filterList(first?: Facet | 'views')}
	<LibraryFilters {views} {view} {filters} counts={result.counts} {viewCounts} {options} sheet={first} onview={setView} onfilters={setFilters}
		onsave={() => { sheet = null; naming = true; }} ondelete={deleteView} onhelp={(f) => (help = f)} />
{/snippet}
{#snippet theActions()}
	<LibraryActions entries={picked} view={view.id} lang={inLang} {phone} onnotice={notify} onmeasuring={(keys) => { catalog.measuring = keys; stopPicking(); }} onchanged={() => { stopPicking(); load(); }} />
{/snippet}

{#snippet pickHeader()}
	<button type="button" class="min-h-11 font-semibold text-link" onclick={stopPicking}>Cancel</button>
	<h1 class="flex-1 text-center text-xl">{selected.size} selected</h1>
	<button type="button" class="min-h-11 font-semibold text-link" onclick={() => (selected = new Set(result.kept.map((e) => e.item.rating_key)))}>All {result.kept.length}</button>
{/snippet}

{#snippet side()}
	<aside aria-label="Filters" class="hidden w-[262px] shrink-0 flex-col gap-2.5 overflow-y-auto border-r border-line p-3 lg:flex">
		<div class="flex items-center justify-between px-0.5">
			<span class="text-lg font-semibold">Filters</span>
			<button type="button" class="text-sm text-link hover:underline {changed || query ? '' : 'invisible'}" title="Back to the view's own filters" onclick={() => { setFilters(view.filters); query = ''; }}>Clear</button>
		</div>
		{@render filterList()}
	</aside>
{/snippet}

{#snippet bar()}
	{#if phone}
		{#if searching}<div class="shrink-0 px-4 pt-2">{@render searchField('block')}</div>{/if}
		{#if !picking}
			<div class="flex shrink-0 gap-2 overflow-x-auto px-4 py-2">
				<button type="button" class="btn rounded-full {active.length ? 'border-accent text-link' : ''}" onclick={() => (sheet = view.facets[0])}><Icon name="filter" size={16} />Filters · {active.length}</button>
				{#each view.facets as f (f)}
					{@const on = filters[f] ?? []}
					<button type="button" class="btn rounded-full font-normal text-muted" onclick={() => (sheet = f)}>{facetShort[f]}
						<b class="text-ink">{on.length === 0 ? 'All' : on.length === 1 ? (options[f].find((o) => o.value === on[0])?.label ?? on[0]) : on.length}</b><Icon name="down" size={14} /></button>
				{/each}
			</div>
		{/if}
		<p class="shrink-0 border-b border-line px-4 pb-2 text-xs text-muted {picking ? 'pt-2' : ''}">{loading ? 'Loading…' : sub}</p>
	{:else if selected.size}
		<div class="flex shrink-0 flex-wrap items-center gap-2 border-b border-line bg-select px-3.5 py-2" role="toolbar" aria-label="Selected items">
			<b>{selected.size} selected</b>
			{#if !needy}<span class="text-muted">Nothing is missing here.</span>{/if}
			<span class="flex-1"></span>
			{@render theActions()}
			<button type="button" class="px-3 py-1 font-semibold" onclick={() => (selected = new Set())}>Clear</button>
		</div>
	{/if}
	{#if failed}<p class="shrink-0 px-4 py-2 text-danger" role="alert">{failed}</p>{/if}
	{#if catalog.measuring.length}<p class="shrink-0 border-b border-line px-4 py-1.5 text-xs text-muted" role="status">Measuring the sync of {catalog.measuring.length} in the background. The list updates on its own.</p>{/if}
{/snippet}

{#snippet foot()}
	{#if notice}
		<div role="status" class="panel absolute bottom-4 left-1/2 z-30 flex w-max max-w-[92%] -translate-x-1/2 items-center gap-4 px-4 py-2.5 shadow-xl">
			<span>{notice.text}</span>
			{#if notice.undo}<button type="button" class="font-semibold text-link underline" onclick={() => { notice?.undo?.(); notice = null; }}>Undo</button>{/if}
		</div>
	{/if}
	{#if phone && picking}
		<div class="flex shrink-0 flex-wrap items-center gap-2 border-t border-line bg-menu px-4 pt-3 pb-[calc(12px+env(safe-area-inset-bottom))]" role="toolbar" aria-label="Selected items">
			{#if selected.size}{@render theActions()}{:else}<p class="min-h-11 content-center text-muted">Tap the items to work on.</p>{/if}
		</div>
	{/if}
{/snippet}

{#snippet panel()}
	{#if opened && !phone}
		<ItemPanel itemKey={opened} href="/items/{opened}{panelTab ? `?tab=${panelTab}` : ''}" onclose={() => leave(() => (opened = ''))} onchanged={load} />
	{/if}
{/snippet}

{#snippet actions()}
	{#if phone}
		<button type="button" class="grid size-11 place-items-center" aria-label="Search" aria-expanded={searching} onclick={() => { searching = !searching; if (!searching) query = ''; }}><Icon name="search" size={20} /></button>
		<button type="button" class="min-h-11 px-1 font-semibold text-link" onclick={() => (picking = true)}>Select</button>
		<Menu class="grid size-11 place-items-center" label="More">
			{#snippet button()}<Icon name="more" />{/snippet}
			<button type="button" class="block min-h-11 w-full rounded-md px-2.5 text-left" onclick={() => (choosing = true)}>Import files…</button>
			<button type="button" class="block min-h-11 w-full rounded-md px-2.5 text-left" disabled={scanning} onclick={scan}>{scanning ? 'Scanning…' : 'Scan Plex now'}</button>
		</Menu>
	{:else}
		{@render searchField('w-44 xl:w-[330px]')}
		<button type="button" class="btn lg:hidden" onclick={() => (sheet = 'views')}><Icon name="filter" size={16} />Filters</button>
		<Menu stay label="Columns" width="w-56">
			{#snippet button()}<Icon name="columns" size={16} /><span class="max-xl:hidden">Columns</span>{/snippet}
			{#each Object.entries(columnNames).filter(([c]) => catalog.hardlinks || !linkColumns.includes(c as Column)) as [c, label] (c)}
				<label class="flex min-h-8 cursor-pointer items-center gap-2.5 rounded-md px-2 hover:bg-subtle"><input type="checkbox" checked={columns.includes(c as Column)} onchange={() => toggleColumn(c as Column)} />{c === 'state' ? 'Subtitle state' : fill(label, min, lang || 'Library')}</label>
			{/each}
		</Menu>
		<button type="button" class="btn" title="Import subtitle files" onclick={() => (choosing = true)}><Icon name="upload" size={16} /><span class="max-xl:sr-only">Import files…</span></button>
		<button type="button" class="btn" disabled={scanning} title="Read {filters.library?.length === 1 ? 'this library' : 'every library'} from Plex again" onclick={scan}><Icon name="scan" size={16} /><span class="max-xl:sr-only">{scanning ? 'Scanning…' : 'Scan'}</span></button>
	{/if}
{/snippet}

<Screen title={view.name} sub={phone ? '' : sub} flush listed={loading ? 'Loading' : `${result.kept.length} items${selected.size ? ` · ${selected.size} selected` : ''}`}
	ontitle={() => (sheet = 'views')} header={phone && picking ? pickHeader : undefined} {actions} {side} {bar} {foot} {panel}>
	{#if loading}
		<p class="p-4 text-muted">Loading…</p>
	{:else if !entries.length}
		<div class="p-8 text-center"><p class="text-lg font-semibold">No library read yet</p><p class="mt-1 mb-4 text-muted">Metadatarr lists your films and shows once it has read them from Plex.</p>
			<button type="button" class="btn btn-main" disabled={scanning} onclick={scan}>{scanning ? 'Scanning…' : 'Scan Plex'}</button></div>
	{:else if !rows.length}
		<div class="p-8 text-center">
			<p class="text-lg font-semibold">{query || changed ? 'Nothing matches' : view.id === 'new' ? 'Nothing was added in the last 7 days' : 'Nothing left to fix here'}</p>
			{#if query || changed}<button type="button" class="btn mt-4" onclick={() => { setFilters(view.filters); query = ''; }}>Clear the search and filters</button>{/if}
		</div>
	{:else}
		<LibraryRows rows={visible} {entries} columns={opened && !phone ? columns.filter((c) => view.compact.includes(c)) : columns} {sort} {selected} opened={phone ? '' : opened} {lang} {min} threshold={catalog.threshold} {phone} {picking} {checkNames} {unlinkedOnly}
			onopen={open} onselect={select} onsort={setSort} />
		{#if rows.length > limit}<div bind:this={more} class="p-4 text-center text-sm text-muted">Loading more…</div>{/if}
	{/if}
</Screen>

{#if sheet}
	{#key sheet}
		<Dialog title="Filters" onclose={() => (sheet = null)}>
			{#snippet extra()}{#if changed}<button type="button" class="min-h-9 text-link" onclick={() => setFilters(view.filters)}>Clear</button>{/if}{/snippet}
			{@render filterList(sheet!)}
			{#snippet foot()}
				<button type="button" class="btn" onclick={() => { sheet = null; naming = true; }}>Save as view…</button>
				<button type="button" class="btn btn-main" onclick={() => (sheet = null)}>Show {result.kept.length} items</button>
			{/snippet}
		</Dialog>
	{/key}
{/if}
{#if help}<StatesHelp lang={lang} {min} links={help === 'hardlink'} onclose={() => (help = null)} />{/if}
{#if naming}
	<Dialog title="Save the current filters" onclose={() => (naming = false)}>
		<form id="save-view" onsubmit={saveView}>
			<label class="block" for="view-name">Name of the view</label>
			<!-- svelte-ignore a11y_autofocus -->
			<input id="view-name" class="field mt-1 w-full" maxlength="40" autofocus bind:value={name} />
			<p class="mt-2 text-sm {nameTaken ? 'text-danger' : 'text-muted'}">{nameTaken ? 'A view already has this name.' : 'It keeps the filters, the sort and the columns, in this browser.'}</p>
		</form>
		{#snippet foot()}<button type="submit" form="save-view" class="btn btn-main" disabled={!name.trim() || nameTaken}>Save view</button>{/snippet}
	</Dialog>
{/if}
{#if choosing}<ImportPicker {entries} show={openedShow} onpick={(key, title) => { choosing = false; importing = { key, title }; }} onclose={() => (choosing = false)} />{/if}
{#if importing}<ImportSubtitleFiles scopeKey={importing.key} scopeTitle={importing.title} importId={importing.id ?? ''} onclose={() => (importing = null)} ondone={load} />{/if}
