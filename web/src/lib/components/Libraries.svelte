<script lang="ts">
	import type { Library } from '#lib/api.ts';
	import { lacks, libraryHref } from '#lib/library.ts';
	import type { Scans } from '#lib/scans.svelte.ts';
	import { ago } from '#lib/time.ts';

	// The scanned libraries: health, what each lacks most (a link to it), Scan.
	let { libraries, scans, lang }: { libraries: Library[]; scans: Scans; lang: string } = $props();

	const plural = (n: number, word: string) => `${n.toLocaleString()} ${word}${n === 1 ? '' : 's'}`;
	function counts(l: Library): string {
		const c = l.counts;
		return [
			...(l.type === 'movie' ? [plural(c.movie ?? 0, 'film')] : [plural(c.show ?? 0, 'show'), plural(c.season ?? 0, 'season'), plural(c.episode ?? 0, 'episode')]),
			...(c.collection ? [plural(c.collection, 'collection')] : [])
		].join(', ');
	}
	const color = (score: number) => (score >= 80 ? 'bg-grass' : score >= 50 ? 'bg-sun' : 'bg-cherry');
</script>

<section class="@container panel overflow-hidden max-md:-mx-4 max-md:rounded-none max-md:border-x-0" aria-labelledby="libraries">
	<h2 id="libraries" class="border-b border-line px-4 py-2.5 text-lg">Libraries</h2>
	<ul class="divide-y divide-line">
		{#each libraries as l (l.key)}
			{@const score = l.health?.average_score ?? null}
			<li class="grid grid-cols-[1fr_auto] items-center gap-x-4 gap-y-1 px-4 py-2.5 @3xl:grid-cols-[minmax(0,1.1fr)_170px_minmax(0,1.6fr)_90px_auto]">
				<div class="min-w-0">
					<a href={libraryHref(l.key)} class="font-semibold hover:underline">{l.title}</a>
					<span class="block text-xs text-muted">{counts(l)}</span>
				</div>
				<div class="flex items-center gap-2.5 @max-3xl:col-start-1" title="Share of the checks its items pass">
					<span class="h-1.5 w-28 overflow-hidden rounded-full bg-subtle" aria-hidden="true"><span class="block h-full {color(score ?? 0)}" style="width:{score ?? 0}%"></span></span>
					<span class="font-mono text-xs"><span class="sr-only">Health </span>{score === null ? '–' : `${Math.round(score)} %`}</span>
				</div>
				<p class="text-sm text-muted @max-3xl:col-span-2">
					{#each l.health?.top_failing ?? [] as f, i (f.id)}{i ? ', ' : ''}<a href={libraryHref(l.key, f.id)} class="hover:text-ink hover:underline">{lacks(f, lang)}</a>{:else}Nothing missing{/each}
				</p>
				<span class="text-xs text-muted @max-3xl:hidden" title={l.scanned_at ? new Date(l.scanned_at).toLocaleString() : ''}>{l.scanned_at ? ago(l.scanned_at) : 'Never read'}</span>
				<button type="button" class="btn @max-3xl:col-start-2 @max-3xl:row-start-1 @max-3xl:row-span-2" aria-label="Scan {l.title}" disabled={scans.blocked} onclick={() => scans.start(l.key)}>Scan</button>
			</li>
		{/each}
	</ul>
</section>
