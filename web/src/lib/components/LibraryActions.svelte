<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, episodeCode, type BulkAction } from '#lib/api.ts';
	import AITextDialog from '#lib/components/AITextDialog.svelte';
	import DeleteExternalDialog from '#lib/components/DeleteExternalDialog.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import IgnoreDialog from '#lib/components/IgnoreDialog.svelte';
	import Menu from '#lib/components/Menu.svelte';
	import PlanSheet, { type PlanItem, type PlanMode } from '#lib/components/PlanSheet.svelte';
	import { needsOf, type Entry, type Sub } from '#lib/library.ts';

	// What can be done with the ticked items. A button counts the items that
	// need it; nothing is written before the dialog or the review that follows.
	let { entries, view, phone, onnotice, onmeasuring, onchanged }: {
		entries: Entry[];
		view: string;
		phone: boolean;
		onnotice: (text: string, undo?: () => void) => void;
		onmeasuring: (keys: string[]) => void;
		onchanged: () => void; // done with the selection: read the list again
	} = $props();

	const needs = $derived(needsOf(entries));
	const n = (count: number, word: string) => `${count} ${word}${count === 1 ? '' : /(ch|x)$/.test(word) ? 'es' : 's'}`;

	let plan = $state<{ mode: PlanMode; subs: Sub[] } | null>(null);
	let texts = $state(false);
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

	type Action = { id: string; count: number; label: string; run: () => void };
	const getSubs = $derived<Action>({ id: 'subs', count: needs.getSubs.length, label: `Get subtitles for ${needs.getSubs.length}…`, run: () => (plan = { mode: 'ai_checks', subs: needs.subs }) });
	const logos = $derived<Action>({ id: 'logos', count: needs.logos.length, label: `Add ${n(needs.logos.length, 'logo')}…`, run: () => bulk('logo', needs.logos) });
	const translate = $derived<Action>({ id: 'texts', count: needs.texts.length, label: `Translate ${n(needs.texts.length, 'text')}…`, run: () => (texts = true) });
	const match = $derived<Action>({ id: 'match', count: needs.matches.length, label: `Confirm ${n(needs.matches.length, 'match')}…`, run: () => bulk('match', needs.matches) });
	// The view's own action first; a view about one thing shows that one only.
	const offered = $derived((view === 'logos' ? [logos, getSubs, translate, match] : view === 'unmatched' ? [match, logos, getSubs, translate] : [getSubs, logos, translate, match]).filter((a) => a.count));
	const shown = $derived(offered.slice(0, ['subtitles', 'logos', 'unmatched'].includes(view) ? 1 : 3));
	const rest = $derived(offered.slice(shown.length));
	const keys = $derived(needs.titles.map((t) => t.rating_key));

	const asPlan = ({ row: r }: Sub): PlanItem => ({ rating_key: r.rating_key, lang: r.lang, state: r.state, label: r.type === 'episode' ? `${r.show_title} ${episodeCode(r)}` : r.title });
	const planTitles = { ai_checks: 'Get subtitles', manual: 'Get subtitles', translate: 'Translate with AI', check: 'Check with AI' };
</script>

{#snippet row(label: string, run: () => void, hint = '')}
	<button type="button" class="block w-full rounded-md px-2.5 py-1.5 text-left hover:bg-subtle max-md:min-h-11" onclick={run}>{label}{#if hint}<span class="block text-xs text-muted">{hint}</span>{/if}</button>
{/snippet}

{#each shown as a, i (a.id)}
	<button type="button" class="btn {i === 0 ? 'btn-main max-md:w-full' : ''} max-md:flex-1" onclick={a.run}>{a.label}</button>
{/each}
<Menu up={phone} class="btn" width="w-72" label="More actions">
	{#snippet button()}<Icon name="more" /><span class="max-md:sr-only">More</span>{/snippet}
	{#each rest as a (a.id)}{@render row(a.label, a.run)}{/each}
	{#if needs.subs.length}
		{@render row('Translate with AI…', () => (plan = { mode: 'translate', subs: needs.subs }), 'From the subtitle in another language')}
		{@render row('Check the lines with AI…', () => (plan = { mode: 'check', subs: needs.subs }), 'Gives a score, writes nothing to Plex')}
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
	{#if entries.length && !needs.texts.length}{@render row('Write texts with AI…', () => (texts = true))}{/if}
</Menu>
{#if error}<p class="w-full text-sm text-danger" role="alert">{error}</p>{/if}

{#if plan}
	<PlanSheet mode={plan.mode} title="{planTitles[plan.mode]} · {n(plan.subs.length, plan.subs.every((s) => s.row.type === 'episode') ? 'episode' : 'item')}"
		subtitle={entries.length === 1 ? (entries[0].show?.title ?? entries[0].item.title) : `${entries.length} selected`} items={plan.subs.map(asPlan)} onclose={() => (plan = null)} />
{/if}
{#if texts}<AITextDialog items={entries.map((e) => e.item)} onclose={() => (texts = false)} />{/if}
{#if deleting}
	<DeleteExternalDialog keys={needs.subs.map((s) => s.row.rating_key)} lang={needs.subs[0].row.lang} ondone={onchanged} onclose={() => (deleting = false)} />
{/if}
{#if ignoring}
	<IgnoreDialog keys={needed.map((r) => r.rating_key)} title={needed.length === 1 ? (needed[0].show_title ?? needed[0].title) : ''}
		shows={needed.filter((r) => r.show_key).length} movies={needed.filter((r) => !r.show_key).length} ondone={ignored} onclose={() => (ignoring = false)} />
{/if}
