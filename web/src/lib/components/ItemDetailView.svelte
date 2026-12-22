<script module lang="ts">
	export type Tab = 'overview' | 'images' | 'subtitles' | 'seasons' | 'episodes' | 'text' | 'checks' | 'history';
</script>

<script lang="ts">
	import { onDestroy } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';
	import { beforeNavigate, goto, replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { api, episodeCode, type FileLink, type ItemDetail } from '#lib/api.ts';
	import { catalog, loadCatalog, loadSubtitles } from '#lib/catalog.svelte.ts';
	import ConfirmWrite from '#lib/components/ConfirmWrite.svelte';
	import Dialog from '#lib/components/Dialog.svelte';
	import ItemChecks from '#lib/components/ItemChecks.svelte';
	import ItemHistory from '#lib/components/ItemHistory.svelte';
	import ItemImages from '#lib/components/ItemImages.svelte';
	import ItemKids from '#lib/components/ItemKids.svelte';
	import ItemOverview from '#lib/components/ItemOverview.svelte';
	import ItemSubtitles from '#lib/components/ItemSubtitles.svelte';
	import ItemText from '#lib/components/ItemText.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import SubtitleNeeds from '#lib/components/SubtitleNeeds.svelte';
	import { checksMin } from '#lib/checksMin.svelte.ts';
	import { langName } from '#lib/flags.ts';
	import { failingChecks, isVideo, plexImage, textFields, titleOf, type TextKey } from '#lib/item.ts';
	import { imageStatus, linkStatus, subStatus, textStatus, type Links } from '#lib/library.ts';
	import { holdLeaving } from '#lib/nav.svelte.ts';
	import { PlexWrite } from '#lib/plexWrite.svelte.ts';

	// An item: what it is, then a tab per part of it. The page and the Library's
	// details panel show the same. onchanged gets the item as Plex has it now.
	let { item, onchanged }: { item: ItemDetail; onchanged: (updated: ItemDetail) => void } = $props();

	const phone = new MediaQuery('max-width: 767px');
	const lang = $derived(page.url.searchParams.get('lang') || item.target_language || '');
	const kids = $derived<Tab | null>(isVideo(item) ? (lang ? 'subtitles' : null) : item.seasons ? 'seasons' : item.episodes ? 'episodes' : null);
	const names: Record<Tab, string> = {
		overview: 'Overview', images: 'Images', subtitles: 'Subtitles', seasons: 'Seasons', episodes: 'Episodes', text: 'Text', checks: 'Checks', history: 'History'
	};
	const tabs = $derived<Tab[]>([
		'overview', ...(phone.current ? [...(kids ? [kids] : []), 'images' as Tab] : ['images' as Tab, ...(kids ? [kids] : [])]), 'text', 'checks', 'history'
	]);
	// The picked tab is kept here too, so a tap always switches even if the
	// address cannot change (seen on iOS Safari); an outside change of ?tab= wins.
	let picked = $state<Tab | null>(null);
	$effect(() => {
		page.url.searchParams.get('tab');
		picked = null;
	});
	const tab = $derived.by<Tab>(() => {
		const t = picked ?? page.url.searchParams.get('tab');
		const known = t === 'art' ? 'images' : t; // the tab's old address
		return tabs.find((x) => x === known) ?? 'overview';
	});
	function setTab(t: Tab) {
		picked = t;
		const u = new URL(location.href);
		u.searchParams.set('tab', t);
		if (t !== 'subtitles') {
			u.searchParams.delete('lang');
			u.searchParams.delete('draft');
		}
		try {
			replaceState(u, page.state);
		} catch {
			// the pick above already switched the tab
		}
	}
	let bar = $state<HTMLElement>();
	$effect(() => {
		tab;
		bar?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest', inline: 'center' });
	});
	function onkeydown(e: KeyboardEvent) {
		const step = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0;
		if (!step) return;
		e.preventDefault();
		setTab(tabs[(tabs.indexOf(tab) + step + tabs.length) % tabs.length]);
		bar?.querySelectorAll<HTMLElement>('[role="tab"]')[tabs.indexOf(tab)]?.focus();
	}

	// ---- Changes
	const plex = new PlexWrite();
	const fields = $derived(textFields(item));
	// The texts typed and not saved: they survive a change of tab.
	let drafts = $state<Partial<Record<TextKey, string>>>({});
	const changed = $derived(fields.filter((f) => drafts[f.key] !== undefined && drafts[f.key] !== f.value).length);
	let leaving = $state<(() => void) | null>(null);
	$effect(() => {
		if (changed) return holdLeaving((go) => (leaving = go));
	});
	let sure = false;
	beforeNavigate((nav) => {
		if (!changed || sure || nav.willUnload || !nav.to || nav.to.url.pathname === page.url.pathname) return;
		const { to, type } = nav;
		const delta = nav.type === 'popstate' ? nav.delta : 0;
		nav.cancel();
		leaving = () => (type === 'popstate' && delta ? history.go(delta) : goto(to.url));
	});
	function go() {
		sure = true;
		drafts = {};
		const next = leaving;
		leaving = null;
		next?.();
	}
	async function write(...args: Parameters<PlexWrite['write']>) {
		const updated = await plex.write(...args);
		if (updated) onchanged(updated);
		return !!updated;
	}

	// ---- What the header says
	if (!catalog.loaded) loadCatalog().catch(() => {}); // only the subtitle states are lost
	const subs = $derived(catalog.entries.find((e) => e.item.rating_key === item.rating_key)?.subs ?? []);
	const failing = $derived({ failing: failingChecks(item) });
	const subtitle = $derived(subStatus(subs, checksMin.value));
	let file = $state.raw<{ files: string[]; duration_ms: number; links?: FileLink[] } | null>(null);
	// The header flags a file without a hard link (#287).
	const unlinked = $derived.by(() => {
		const links = file?.links ?? [];
		const bad = links.filter((f) => f.state === 'unlinked').length;
		if (!bad) return null;
		return linkStatus({ state: 'unlinked', items: [item.rating_key], unlinked: [item.rating_key], files: links.length, unlinkedFiles: bad } as Links);
	});
	const chips = $derived([...(unlinked ? [unlinked] : []), ...(subtitle && subtitle.tone !== 'neutral' ? [subtitle] : []), ...imageStatus(failing), ...textStatus(failing, item.target_language)]);
	function setLinks(links: FileLink[]) {
		file = { ...file!, links };
		onchanged(item); // the list beside reads again
	}
	let alive = true;
	onDestroy(() => (alive = false));
	$effect(() => {
		const key = item.rating_key;
		file = null;
		if (isVideo(item)) api<typeof file>('GET', `/api/items/${key}/file`).then((f) => alive && key === item.rating_key && (file = f)).catch(() => {});
	});
	const duration = $derived.by(() => {
		const min = Math.round((file?.duration_ms ?? 0) / 60_000);
		return min >= 60 ? `${Math.floor(min / 60)} h ${String(min % 60).padStart(2, '0')}` : min ? `${min} min` : '';
	});
	const facts = $derived([
		item.library_title, item.audio_languages.length ? `${item.audio_languages.map(langName).join(', ')} audio` : '', item.genres[0] ?? '', duration
	].filter(Boolean).join(' · '));
	const wide = $derived(item.type === 'episode');
</script>

<svelte:window onbeforeunload={(e) => { if (changed) e.preventDefault(); }} />

<header class="flex flex-wrap items-start gap-x-5 gap-y-3 border-line bg-menu px-4 pt-4 @3xl:px-6">
	<span class="block shrink-0 overflow-hidden rounded-md bg-subtle {wide ? 'aspect-video w-36' : 'aspect-[2/3] w-[72px] @3xl:w-16'}">
		{#if item.has_poster}{#key item.scanned_at}<img src={plexImage(item, 'poster', 300)} alt="" class="size-full object-cover" onerror={(e) => ((e.currentTarget as HTMLElement).style.visibility = 'hidden')} />{/key}{/if}
	</span>
	<div class="min-w-0 flex-1 basis-48">
		{#if item.show || item.parent}
			<p class="text-sm text-muted">
				{#if item.show}<a href="/items/{item.show.rating_key}" class="hover:text-ink hover:underline">{item.show.title}</a> /{/if}
				{#if item.parent}<a href="/items/{item.parent.rating_key}" class="hover:text-ink hover:underline">{item.parent.title}</a>{/if}
			</p>
		{/if}
		<h2 class="text-3xl leading-tight [overflow-wrap:anywhere]">
			{#if item.type === 'episode'}<span class="font-normal text-muted">{episodeCode(item)}</span>{/if}
			{titleOf(item)}
			{#if item.year}<span class="font-normal text-muted">{item.year}</span>{/if}
		</h2>
		<p class="mt-0.5 text-sm text-muted">{facts}</p>
		<div class="mt-1.5 flex flex-wrap gap-1.5">
			{#each chips as c (c.label)}<StatusChip tone={c.tone} label={c.label} />{:else}{#if item.score === 100}<StatusChip tone="ok" label="Nothing to fix" />{/if}{/each}
		</div>
	</div>
	{#if item.score !== null}
		{@const s = Math.round(item.score)}
		<button type="button" class="w-[150px] self-center text-left max-md:hidden @max-3xl:hidden" title="See the checks" onclick={() => setTab('checks')}>
			<span class="flex justify-between text-sm text-muted">Health <span class="font-mono text-ink">{s} %</span></span>
			<span class="mt-1.5 block h-1.5 overflow-hidden rounded-full bg-subtle"><span class="block h-full rounded-full {s >= 80 ? 'bg-grass' : s >= 50 ? 'bg-sun' : 'bg-cherry'}" style="width: {s}%"></span></span>
		</button>
		<p class="w-full text-sm text-muted @3xl:md:hidden">Health <span class="font-mono text-ink">{s} %</span></p>
	{/if}
</header>
<!-- svelte-ignore a11y_interactive_supports_focus -->
<div bind:this={bar} class="tabs sticky top-0 z-10 flex gap-6 overflow-x-auto border-b border-line bg-menu px-4 whitespace-nowrap @3xl:px-6" role="tablist" aria-label="Parts of the item" {onkeydown}>
	{#each tabs as t (t)}
		<button type="button" role="tab" id="tab-{t}" aria-selected={tab === t} aria-controls="tab-body" tabindex={tab === t ? 0 : -1}
			class="flex min-h-11 shrink-0 items-center gap-1.5 border-b-2 {tab === t ? 'border-accent font-semibold' : 'border-transparent text-muted hover:text-ink'}"
			onclick={() => setTab(t)}>{names[t]}{#if t === 'text' && changed}<span class="size-1.5 rounded-full bg-run" title="Changes not saved"></span>{/if}</button>
	{/each}
</div>

<div id="tab-body" role="tabpanel" aria-labelledby="tab-{tab}" class="px-4 py-4 @3xl:px-6">
	{#if plex.error}<p class="mb-3 rounded-lg bg-danger-soft px-3 py-2 text-danger" role="alert">{plex.error}</p>{/if}
	{#if tab === 'overview'}<ItemOverview {item} {subtitle} files={file?.files ?? []} links={file?.links} onlinks={setLinks} ontab={setTab} />
	{:else if tab === 'images'}<ItemImages {item} busy={plex.busy} {write} />
	{:else if tab === 'text'}<ItemText {item} {fields} bind:drafts {changed} busy={plex.busy} {write} {onchanged} />
	{:else if tab === 'checks'}<ItemChecks {item} ontab={setTab} {onchanged} />
	{:else if tab === 'history'}<ItemHistory {item} />
	{:else if tab === 'subtitles'}{#key lang}<ItemSubtitles {item} {lang} sub={subs.find((s) => s.row.lang === lang)} onhistory={() => setTab('history')} />{/key}
	{:else}
		<div class="grid gap-5 @5xl:grid-cols-[minmax(0,1fr)_300px]">
			<div class="min-w-0 *:first:mt-0"><ItemKids {item} /></div>
			<SubtitleNeeds {item} onchanged={() => loadSubtitles().catch(() => {})} />
		</div>
	{/if}
</div>

<ConfirmWrite {plex} />
{#if leaving}
	<Dialog title="Leave without saving?" width="md:w-[28rem]" onclose={() => (leaving = null)}>
		<p>{changed === 1 ? 'One text was changed and is' : `${changed} texts were changed and are`} not in Plex yet.</p>
		{#snippet foot()}
			<button type="button" class="btn" onclick={go}>Leave, forget the changes</button>
			<button type="button" class="btn btn-main" onclick={() => (leaving = null)}>Stay here</button>
		{/snippet}
	</Dialog>
{/if}

<style>
	.tabs {
		scrollbar-width: none;
	}
</style>
