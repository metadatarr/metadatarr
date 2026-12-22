<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, episodeCode, type BulkAction, type LinkRow } from '#lib/api.ts';
	import AITextDialog from '#lib/components/AITextDialog.svelte';
	import CheckLines from '#lib/components/CheckLines.svelte';
	import DeleteExternalDialog from '#lib/components/DeleteExternalDialog.svelte';
	import FixTextsDialog from '#lib/components/FixTextsDialog.svelte';
	import GetSubtitles, { type Way } from '#lib/components/GetSubtitles.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import IgnoreDialog from '#lib/components/IgnoreDialog.svelte';
	import KeepTextsDialog from '#lib/components/KeepTextsDialog.svelte';
	import Menu from '#lib/components/Menu.svelte';
	import { mergeLinks, needsOf, type Entry, type Sub } from '#lib/library.ts';
	import type { Wanted } from '#lib/subtitles.ts';

	// What can be done with the ticked items. A button counts the items that
	// need it; nothing is written before the dialog or the review that follows.
	let { entries, view, lang, phone, onnotice, onmeasuring, onchanged }: {
		entries: Entry[];
		view: string;
		lang: string; // the library language, in words
		phone: boolean;
		onnotice: (text: string, undo?: () => void) => void;
		onmeasuring: (keys: string[]) => void;
		onchanged: () => void; // done with the selection: read the list again
	} = $props();

	const needs = $derived(needsOf(entries));
	const n = (count: number, word: string) => `${count} ${word}${count === 1 ? '' : /(ch|x)$/.test(word) ? 'es' : 's'}`;

	let getting = $state<{ way?: Way } | null>(null);
	let checking = $state(false);
	let texts = $state(false);
	let fixing = $state(false);
	let keeping = $state(false);
	let deleting = $state(false);
	let ignoring = $state(false);
	let error = $state('');

	async function bulk(action: BulkAction, keys: string[]) {
		error = '';
		try {
			await api('POST', '/api/bulk', { action, field: '', keys });
			goto('/review/batch');
		} catch (e) {
			error = (e as Error).message;
		}
	}
	async function measure() {
		error = '';
		try {
			onmeasuring((await api<{ measuring: string[] }>('POST', '/api/subtitles/recheck', { keys: needs.subs.map((s) => s.row.rating_key) })).measuring ?? []);
		} catch (e) {
			error = (e as Error).message;
		}
	}
	// An ignore is set on the show or film; one episode stands for its show.
	const owners = (subs: Sub[]) => [...new Map(subs.map((s) => [s.row.show_key || s.row.rating_key, s.row])).values()];
	const needed = $derived(owners(needs.subs.filter((s) => s.row.state !== 'ignored')));
	async function ignore(keys: string[], on: boolean) {
		try {
			await api('POST', '/api/subtitles/ignore', { keys, ignore: on });
			onchanged();
		} catch (e) {
			error = (e as Error).message;
		}
	}
	function ignored() {
		const rows = needed;
		const keys = rows.map((r) => r.rating_key);
		onnotice(`${rows.length === 1 ? (rows[0].show_title ?? rows[0].title) : `${rows.length} titles`}: no subtitle needed`, () => ignore(keys, false));
		onchanged();
	}
	async function unignore() {
		const rows = owners(needs.ignored);
		await ignore(rows.map((r) => r.rating_key), false);
		if (!error) onnotice(`${rows.length === 1 ? (rows[0].show_title ?? rows[0].title) : `${rows.length} titles`}: subtitle needed again`);
	}

	// Keeps the failing texts of the selection, with an Undo notice.
	function kept(rows: { rating_key: string; field: string }[]) {
		onnotice(`${n(rows.length, 'text')} kept. Nothing was written to Plex.`, async () => {
			try {
				await api('POST', '/api/kept', { rows });
				onchanged();
			} catch (e) {
				error = (e as Error).message;
			}
		});
		onchanged();
	}

	// In "No hard link" (#287): the paths, and "No link needed".
	const links = $derived(view === 'hardlink' ? mergeLinks(entries.flatMap((e) => e.links ?? [])) : undefined);
	async function copyPaths() {
		error = '';
		const paths = links?.paths ?? [];
		try {
			await navigator.clipboard.writeText(paths.join('\n'));
			onnotice(`${n(paths.length, 'file path')} copied`);
		} catch {
			error = 'The browser did not let us copy the paths.';
		}
	}
	async function ignoreLinks(rows: LinkRow[], on: boolean) {
		try {
			const r = await api<{ rows: LinkRow[] }>('POST', '/api/hardlinks/ignore', on ? { keys: links!.unlinked, ignore: true } : { rows, ignore: false });
			onchanged();
			if (on) onnotice('No longer flagged. Nothing changed on the disk.', () => ignoreLinks(r.rows, false));
		} catch (e) {
			error = (e as Error).message;
		}
	}

	type Action = { id: string; count: number; label: string; run: () => void };
	const getSubs = $derived<Action>({ id: 'subs', count: needs.getSubs.length, label: `Get subtitles for ${needs.getSubs.length}…`, run: () => (getting = {}) });
	const logos = $derived<Action>({ id: 'logos', count: needs.logos.length, label: `Add ${n(needs.logos.length, 'logo')}…`, run: () => bulk('logo', needs.logos) });
	const fix = $derived<Action>({ id: 'texts', count: needs.texts.count, label: `Fix ${n(needs.texts.count, 'text')}…`, run: () => (fixing = true) });
	const match = $derived<Action>({ id: 'match', count: needs.matches.length, label: `Confirm ${n(needs.matches.length, 'match')}…`, run: () => bulk('match', needs.matches) });
	// The view's own action first; a view about one thing shows that one only.
	const offered = $derived((view === 'logos' ? [logos, getSubs, fix, match] : view === 'unmatched' ? [match, logos, getSubs, fix] : [getSubs, logos, fix, match]).filter((a) => a.count));
	const shown = $derived(offered.slice(0, view === 'hardlink' ? 0 : ['subtitles', 'logos', 'unmatched'].includes(view) ? 1 : 3));
	const rest = $derived(offered.slice(shown.length));
	const keys = $derived(needs.titles.map((t) => t.rating_key));

	const wanted = $derived<Wanted[]>(needs.subs.map(({ row: r }) => ({ rating_key: r.rating_key, lang: r.lang, state: r.state, label: r.type === 'episode' ? `${r.show_title} ${episodeCode(r)}` : r.title })));
	// Files can be matched to episodes when they are all from one show.
	const show = $derived.by(() => {
		const [first] = needs.subs;
		return first?.row.show_key && needs.subs.every((s) => s.row.show_key === first.row.show_key) ? { key: first.row.show_key, title: first.row.show_title ?? '' } : undefined;
	});
</script>

{#snippet row(label: string, run: () => void, hint = '')}
	<button type="button" class="block w-full rounded-md px-2.5 py-1.5 text-left hover:bg-subtle max-md:min-h-11" onclick={run}>{label}{#if hint}<span class="block text-xs text-muted">{hint}</span>{/if}</button>
{/snippet}

{#if links?.unlinked.length}
	<button type="button" class="btn max-md:flex-1" onclick={copyPaths}>{phone ? `Copy ${n(links.paths.length, 'path')}` : `Copy ${n(links.paths.length, 'file path')}`}</button>
	<button type="button" class="btn max-md:flex-1" onclick={() => ignoreLinks([], true)}>{phone ? 'No link needed' : `No link needed for ${links.unlinked.length}`}</button>
{/if}
{#each shown as a, i (a.id)}
	<button type="button" class="btn {i === 0 ? 'btn-main max-md:w-full' : ''} max-md:flex-1" onclick={a.run}>{a.label}</button>
{/each}
<Menu up={phone} class="btn" width="w-72" label="More actions">
	{#snippet button()}<Icon name="more" /><span class="max-md:sr-only">More</span>{/snippet}
	{#each rest as a (a.id)}{@render row(a.label, a.run)}{/each}
	{#if needs.texts.count}{@render row('Keep these texts as they are…', () => (keeping = true), 'They stop counting as a problem')}{/if}
	{#if needs.subs.length}
		{@render row('Translate with AI…', () => (getting = { way: 'translate' }), 'From the subtitle in another language')}
		{@render row('Check the lines with AI…', () => (checking = true), 'Gives a score, writes nothing to Plex')}
		{@render row('Measure the sync again', measure, 'In the background, reads only')}
		{#if needed.length}{@render row('No subtitle needed…', () => (ignoring = true))}{/if}
		{#if needs.ignored.length}{@render row('A subtitle is needed again', unignore)}{/if}
		{@render row('Delete external subtitles…', () => (deleting = true))}
	{/if}
	{#if keys.length}
		{#if needs.subs.length}<hr class="my-1.5 border-line" />{/if}
		{@render row(`Best logo for ${keys.length}…`, () => bulk('logo', keys), 'You check each one before it is written')}
		{@render row(`Best poster for ${keys.length}…`, () => bulk('poster', keys))}
		{@render row(`Best background for ${keys.length}…`, () => bulk('background', keys))}
	{/if}
	{#if entries.length}{@render row('Write texts with AI…', () => (texts = true))}{/if}
</Menu>
{#if error}<p class="w-full text-sm text-danger" role="alert">{error}</p>{/if}

{#if getting}<GetSubtitles items={wanted} way={getting.way} {show} onclose={() => (getting = null)} />{/if}
{#if checking}<CheckLines items={wanted} onclose={() => (checking = false)} />{/if}
{#if texts}<AITextDialog items={entries.map((e) => e.item)} onclose={() => (texts = false)} />{/if}
{#if fixing}<FixTextsDialog keys={needs.texts.keys} onclose={() => (fixing = false)} />{/if}
{#if keeping}<KeepTextsDialog keys={needs.texts.keys} count={needs.texts.count} {lang} ondone={kept} onclose={() => (keeping = false)} />{/if}
{#if deleting}
	<DeleteExternalDialog keys={needs.subs.map((s) => s.row.rating_key)} lang={needs.subs[0].row.lang} ondone={onchanged} onclose={() => (deleting = false)} />
{/if}
{#if ignoring}
	<IgnoreDialog keys={needed.map((r) => r.rating_key)} title={needed.length === 1 ? (needed[0].show_title ?? needed[0].title) : ''}
		shows={needed.filter((r) => r.show_key).length} movies={needed.filter((r) => !r.show_key).length} ondone={ignored} onclose={() => (ignoring = false)} />
{/if}
