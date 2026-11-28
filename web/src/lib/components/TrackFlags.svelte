<script lang="ts">
	import { flag, langName } from '#lib/flags.ts';

	// The languages of one kind of track (audio, embedded or external subtitles)
	// as flags (#131, #37): the scored track (library language) highlighted, the
	// reference outlined, the library language and the reference first, at most
	// `limit` shown ("+N" for the rest). `dim`: languages with no readable track
	// (image subtitles); `notes`: extra hover text per language.
	let {
		langs,
		lang,
		scored = false,
		refLang = '',
		dim = [],
		notes = {},
		limit = 4
	}: {
		langs: string[];
		lang: string;
		scored?: boolean;
		refLang?: string;
		dim?: string[];
		notes?: Record<string, string>;
		limit?: number;
	} = $props();

	const all = $derived(langs.toSorted((a, b) => weight(a) - weight(b)));
	const weight = (l: string) => (l === lang ? 0 : l === refLang ? 1 : 2);
</script>

<span class="inline-flex flex-wrap gap-1 text-sm">
	{#each all.slice(0, limit) as l (l)}
		{@const isScored = scored && l === lang}
		{@const ref = l === refLang}
		<span class="rounded border px-1 py-0.5
			{isScored ? 'border-line bg-sun font-bold text-on-fill' : ref ? 'border-dashed border-current' : 'border-transparent'}
			{(isScored || ref || l === lang) && !dim.includes(l) ? '' : dim.includes(l) ? 'opacity-35 grayscale' : 'opacity-60'}"
			title="{langName(l)} ({l}){isScored ? ' · scored track' : ref ? ' · reference track the score compares with' : ''}{notes[l] ? ` · ${notes[l]}` : ''}">{flag(l)}</span>
	{:else}<span class="text-muted">—</span>{/each}
	{#if all.length > limit}<span class="px-1 py-0.5 text-muted" title={all.slice(limit).map(langName).join(', ')}>+{all.length - limit}</span>{/if}
</span>
