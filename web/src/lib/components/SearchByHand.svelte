<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, editorHref, type ItemDetail, type SubtitleCandidate, type SubtitleCandidates, type SubtitleDraftView } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { langName } from '#lib/flags.ts';
	import { makeDraft } from '#lib/subtitles.ts';

	// Every subtitle found for a film or an episode, best guess first, to pick one
	// (#174). Other words search OpenSubtitles.com: Plex's search takes none.
	let { itemKey, lang, label, onclose }: { itemKey: string; lang: string; label: string; onclose: () => void } = $props();

	let list = $state.raw<SubtitleCandidates | null>(null);
	let busy = $state('');
	let error = $state('');
	let words = $state('');
	let season = $state('');
	let episode = $state('');
	let isEpisode = $state(false);
	let tried = $state.raw<Record<string, SubtitleDraftView>>({}); // downloaded, with a poor fit
	const base = $derived(`/api/items/${itemKey}/subtitles`);
	const id = (c: SubtitleCandidate) => `${c.source}:${c.id}`;

	async function run(doing: string, what: () => Promise<unknown>) {
		busy = doing;
		error = '';
		try {
			await what();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	const search = (extra: Record<string, string> = {}) => run('Searching…', async () => (list = await api<SubtitleCandidates>('GET', `${base}/candidates?${new URLSearchParams({ lang, ...extra })}`)));
	search();
	// svelte-ignore state_referenced_locally
	api<{ item: ItemDetail }>('GET', `/api/items/${itemKey}`).then(({ item }) => {
		isEpisode = item.type === 'episode';
		words = item.show?.title ?? item.title;
		if (isEpisode) [season, episode] = [item.season_index, item.episode_index].map((n) => (n ? String(n) : ''));
	}).catch(() => {});
	function byWords(e: SubmitEvent) {
		e.preventDefault();
		search({ q: words.trim(), ...(isEpisode && season ? { season } : {}), ...(isEpisode && episode ? { episode } : {}) });
	}
	// A good one opens at once; a poor one says so here, beside the others.
	const use = (c: SubtitleCandidate) => run(id(c), async () => {
		const v = tried[id(c)] ?? (await makeDraft(itemKey, lang, { candidate: id(c) }));
		if (v.poor && !tried[id(c)]) {
			tried = { ...tried, [id(c)]: v };
			if (list?.quota && typeof v.downloads_left === 'number') list = { ...list, quota: { ...list.quota, remaining: v.downloads_left } };
		} else goto(editorHref(itemKey, lang, v.draft.id));
	});
</script>

<Dialog title="{langName(lang)} subtitles for {label}" width="md:w-[52rem]" {onclose}>
	<form class="flex flex-wrap items-end gap-2" onsubmit={byWords}>
		<label class="min-w-0 flex-1 basis-52 text-sm text-muted">Other words: another title, a release name<input type="search" class="field mt-1 w-full" bind:value={words} maxlength="200" required /></label>
		{#if isEpisode}
			<label class="w-20 text-sm text-muted">Season<input class="field mt-1 w-full" inputmode="numeric" pattern="[0-9]*" bind:value={season} /></label>
			<label class="w-20 text-sm text-muted">Episode<input class="field mt-1 w-full" inputmode="numeric" pattern="[0-9]*" bind:value={episode} /></label>
		{/if}
		<button class="btn" disabled={!!busy || !words.trim()}>Search</button>
	</form>
	<p class="mt-2 text-sm text-muted">Searching is free. Using a file from OpenSubtitles.com takes one of your downloads{list?.quota ? `: ${list.quota.remaining} of ${list.quota.allowed} left today` : ''}.</p>
	{#if error}<p class="mt-3 text-danger" role="alert">{error}</p>{/if}
	{#if busy === 'Searching…'}<p class="py-6 text-center text-muted" role="status">Searching…</p>
	{:else if list}
		{#each Object.entries(list.errors) as [source, why] (source)}<p class="mt-2 text-sm text-warn">{source === 'plex' ? 'Plex' : 'OpenSubtitles.com'} did not answer: {why}</p>{/each}
		{#if !list.opensubtitles}<p class="mt-2 text-sm text-muted">OpenSubtitles.com is not searched: <a href="/settings/connections#opensubtitles" class="text-link underline underline-offset-2">add its key in Settings</a>.</p>{/if}
		<p class="mt-4 flex flex-wrap items-center gap-x-3 font-semibold">{list.candidates.length} found{list.query ? ` for “${list.query}”` : ''}
			{#if list.query}<button type="button" class="font-normal text-link underline underline-offset-2" onclick={() => search()}>Show the first results again</button>{/if}</p>
		<ul class="mt-2 divide-y divide-line">
			{#each list.candidates as c (id(c))}
				{@const poor = tried[id(c)]}
				<li class="flex flex-wrap items-center gap-x-3 gap-y-1.5 py-2.5 {c.name_check === 'other' && !c.hash_match ? 'text-muted' : ''}">
					<div class="min-w-0 flex-1 basis-64">
						<p class="[overflow-wrap:anywhere]">{c.release || 'No name'}</p>
						<p class="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-muted">
							{#if c.hash_match}<StatusChip tone="ok" label="Made for this file" />{:else if c.name_check === 'same'}<StatusChip tone="ok" label={c.name_says || 'Right name'} />{:else if c.name_check === 'other'}<StatusChip tone="danger" label="Says {c.name_says}" />{/if}
							{#if c.fps_match < 0}<StatusChip tone="warn" label="Another frame rate" />{/if}
							<span>{[c.source === 'plex' ? `Plex${c.provider ? `, ${c.provider}` : ''}` : `OpenSubtitles.com, ${c.downloads.toLocaleString()} downloads`, c.hearing_impaired ? 'for the deaf' : '', c.machine_made ? 'translated by a machine' : ''].filter(Boolean).join(' · ')}</span>
						</p>
						{#if poor}<p class="mt-1 text-sm text-warn" role="status">{poor.length ? 'Its length does not match the video.' : `Its timing does not fit the video: ${poor.analysis.score} %.`} Try another one.</p>{/if}
					</div>
					<button type="button" class="btn" disabled={!!busy} onclick={() => use(c)}>{busy === id(c) ? 'Reading it…' : poor ? 'Open it anyway' : 'Use this one'}</button>
				</li>
			{:else}<li class="py-3 text-muted">No {langName(lang)} subtitle was found. Try other words, or translate one with AI.</li>{/each}
		</ul>
	{/if}
</Dialog>
