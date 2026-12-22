<script lang="ts">
	import type { FileLink, ItemDetail } from '#lib/api.ts';
	import FileLinks from '#lib/components/FileLinks.svelte';
	import Icon, { type IconName } from '#lib/components/Icon.svelte';
	import TmdbLink from '#lib/components/TmdbLink.svelte';
	import type { Tab } from '#lib/components/ItemDetailView.svelte';
	import { langName } from '#lib/flags.ts';
	import { bestOf, choicesFor, chooseHref, chooseLabel, imagesFor, isChild, isVideo, matchHref, nounOf, textFields, whereFrom } from '#lib/item.ts';
	import type { Status } from '#lib/library.ts';

	// What to fix first, then the facts.
	let { item, subtitle, files, links, onlinks, ontab }: {
		item: ItemDetail;
		subtitle: Status | null;
		files: string[];
		links?: FileLink[]; // with the media folders in the container (#287)
		onlinks: (links: FileLink[]) => void;
		ontab: (t: Tab) => void;
	} = $props();

	const noun = $derived(nounOf(item));
	const lang = $derived(item.target_language ? langName(item.target_language) : '');
	type Todo = { icon: IconName; title: string; why: string; action: string; href?: string; tab?: Tab };
	const todos = $derived.by<Todo[]>(() => {
		const out: Todo[] = [];
		if (item.link.status !== 'linked' && !isChild(item)) {
			const n = item.link.candidates?.length ?? 0;
			out.push({
				icon: 'search', title: n ? 'Tell us which one it is on TMDB' : 'It is not matched to TMDB', action: 'Find the match…', href: matchHref(item.rating_key),
				why: `Once we know, we can find its logo, images and ${lang || 'translated'} text.`
			});
		}
		if (subtitle && subtitle.tone !== 'ok' && subtitle.tone !== 'neutral' && isVideo(item))
			out.push({ icon: 'show', title: `${lang} subtitle: ${subtitle.label.toLowerCase()}`, why: 'Its tab says what can be done.', action: 'Open the subtitles', tab: 'subtitles' });
		if (subtitle && subtitle.tone !== 'ok' && subtitle.tone !== 'neutral' && !isVideo(item) && (item.seasons || item.episodes))
			out.push({ icon: 'show', title: `${lang} subtitles: ${subtitle.label.toLowerCase()}`, why: 'The list shows which ones.', action: item.seasons ? 'See the seasons' : 'See the episodes', tab: item.seasons ? 'seasons' : 'episodes' });
		// Several images are one line: the Images tab lists them.
		const bad = imagesFor(item).filter((im) => im.status.tone !== 'ok').map((im) => ({ ...im, all: choicesFor(item, im.kind) }));
		if (bad.length === 1) {
			const [im] = bad;
			const name = im.label.toLowerCase();
			out.push({
				icon: 'image', title: im.has ? `The ${name} is too small` : `The ${name} is missing`, action: `${chooseLabel(im)}…`, href: chooseHref(item, im.kind),
				why: bestOf(item, im.kind, im.all) ? `${whereFrom(im.all)}.` : im.kind === 'logo' ? 'None was found, AI can make one.' : 'None was found.'
			});
		} else if (bad.length) {
			const found = bad.filter((im) => bestOf(item, im.kind, im.all)).length;
			out.push({
				icon: 'image', title: bad.map((im) => `${im.label}: ${im.status.label.toLowerCase()}`).join(', '), action: 'Fix the images', tab: 'images',
				why: found ? `We found ${found === bad.length ? 'one for each' : `one for ${found} of them`}.` : 'None was found.'
			});
		}
		const texts = textFields(item).filter((f) => f.needs);
		if (texts.length) out.push({
			icon: 'settings', title: texts.map((f) => `${f.label}: ${f.status.label.toLowerCase()}`).join(', '), action: 'Fix the text', tab: 'text',
			why: texts.some((f) => f.tmdb) ? 'TMDB has some of it.' : 'You can write it, or let AI propose it.'
		});
		return out;
	});

	// The badge next to the name already opens TMDB.
	const guids = $derived(item.link.status === 'linked' ? item.guids.filter((g) => !g.startsWith('tmdb:')) : item.guids);
	const siteOf = (g: string): string => {
		const [scheme, id] = g.split('://');
		const show = item.type === 'show';
		if (scheme === 'tmdb' && !isChild(item)) return `https://www.themoviedb.org/${show ? 'tv' : item.type === 'collection' ? 'collection' : 'movie'}/${id}`;
		if (scheme === 'imdb') return `https://www.imdb.com/title/${id}/`;
		if (scheme === 'tvdb') return `https://thetvdb.com/dereferrer/${show ? 'series' : item.type}/${id}`;
		return '';
	};
	const siteName: Record<string, string> = { tmdb: 'TMDB', imdb: 'IMDb', tvdb: 'TVDB' };
	const when = (iso: string) => new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
	const facts = $derived([
		['Audio', item.audio_languages.map(langName).join(', ')],
		['Subtitles', isVideo(item) ? item.subtitle_languages.map(langName).join(', ') || 'None' : ''],
		['Original language', item.tmdb?.original_language ? langName(item.tmdb.original_language) : ''],
		['Checked in', lang || 'No language set'],
		['Genres', item.genres.join(', ')],
		['Studio', item.studio],
		['Rating', item.content_rating],
		['Released', item.originally_available],
		['Read from Plex', when(item.scanned_at)],
		['TMDB data from', item.tmdb ? when(item.tmdb.fetched_at) : '']
	].filter(([, v]) => v));

	let copied = $state('');
	const copy = (name: string) => navigator.clipboard?.writeText(name).then(() => (copied = name)).catch(() => {});
</script>

<div class="grid gap-4 @4xl:grid-cols-[minmax(0,1fr)_minmax(280px,360px)]">
	<div class="flex min-w-0 flex-col gap-4">
		<section class="panel overflow-hidden" aria-labelledby="todo-title">
			<h3 id="todo-title" class="border-b border-line px-4 py-2.5 text-lg">What to do next</h3>
			{#each todos as t, i (t.title)}
				<div class="flex flex-wrap items-center gap-3 px-4 py-3 {i ? 'border-t border-line' : ''}">
					<Icon name={t.icon} class="text-muted" />
					<div class="min-w-0 flex-1 basis-44"><p class="font-semibold">{t.title}</p><p class="text-sm text-muted">{t.why}</p></div>
					{#if t.href}<a href={t.href} class="btn {i ? '' : 'btn-main'}">{t.action}</a>
					{:else}<button type="button" class="btn {i ? '' : 'btn-main'}" onclick={() => ontab(t.tab!)}>{t.action}</button>{/if}
				</div>
			{:else}<p class="px-4 py-3 text-muted">Nothing to fix for this {noun}.</p>{/each}
		</section>
		{#if links?.length}
			<FileLinks itemKey={item.rating_key} {links} onchange={onlinks} />
		{:else if files.length}
			<section class="panel px-4 py-3" aria-labelledby="file-title">
				<h3 id="file-title" class="text-lg">{files.length > 1 ? 'Files' : 'File'}</h3>
				{#each files as f (f)}
					<div class="mt-1.5 flex items-center gap-3"><p class="min-w-0 flex-1 font-mono text-sm [overflow-wrap:anywhere] text-muted">{f}</p>
						<button type="button" class="btn shrink-0" aria-label="Copy the file name" onclick={() => copy(f)}>{copied === f ? 'Copied' : 'Copy'}</button></div>
				{/each}
			</section>
		{/if}
	</div>
	<div class="flex min-w-0 flex-col gap-4">
		<section class="panel px-4 py-3" aria-labelledby="link-title">
			<h3 id="link-title" class="text-lg">On the web</h3>
			{#if item.link.status === 'linked'}
				<p class="mt-1.5 flex flex-wrap items-center gap-2">
					<span>{item.tmdb?.title ?? `TMDB ${item.link.id}`}{item.tmdb?.year ? ` (${item.tmdb.year})` : ''}</span><TmdbLink href={item.link.url ?? ''} />
				</p>
				<p class="text-sm text-muted">{item.link.source === 'manual' ? 'Matched by you.' : 'Matched automatically.'}</p>
			{:else}<p class="mt-1.5 text-muted">Not matched to TMDB.</p>{/if}
			{#if guids.length || item.fanart?.found}
				<p class="mt-2 flex flex-wrap gap-x-3 gap-y-1 text-sm">
					{#each guids as g (g)}
						{@const href = siteOf(g)}
						{#if href}<a {href} target="_blank" rel="noopener" class="text-link underline underline-offset-2">{siteName[g.split(':')[0]]}</a>{:else}<span class="text-muted">{g}</span>{/if}
					{/each}
					{#if item.fanart?.found}<a href={item.fanart.url} target="_blank" rel="noopener" class="text-link underline underline-offset-2">fanart.tv</a>{/if}
				</p>
			{/if}
			{#if item.link.status === 'linked' && !isChild(item)}<a href={matchHref(item.rating_key)} class="btn mt-3">Change the match…</a>{/if}
		</section>
		<section class="panel px-4 py-3" aria-labelledby="facts-title">
			<h3 id="facts-title" class="text-lg">Details</h3>
			<dl class="mt-1.5 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-sm">
				{#each facts as [k, v] (k)}<dt class="text-muted">{k}</dt><dd class="text-right [overflow-wrap:anywhere]">{v}</dd>{/each}
			</dl>
		</section>
	</div>
</div>
