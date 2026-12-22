<script lang="ts">
	import type { CheckResult, ItemDetail } from '#lib/api.ts';
	import type { Tab } from '#lib/components/ItemDetailView.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { chooseHref, isChild, isVideo, matchHref, setKept, type ImageKind } from '#lib/item.ts';
	import { ago } from '#lib/time.ts';
	import type { Tone } from '#lib/library.ts';

	// Every check of the item: what fails first, with where to fix it.
	let { item, ontab, onchanged }: { item: ItemDetail; ontab: (t: Tab) => void; onchanged: (updated: ItemDetail) => void } = $props();

	// The texts the user keeps (#285): their check does not count; shown first.
	const keptField = (c: CheckResult) => item.kept?.find((k) => `${k.field}_in_target_lang` === c.id);
	let busy = $state(false);
	let error = $state('');
	async function recheck(field: string) {
		busy = true;
		error = '';
		try {
			onchanged(await setKept(item.rating_key, field, false));
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}

	const chipOf = (c: CheckResult): { tone: Tone; label: string; rank: number } =>
		keptField(c) ? { tone: 'neutral', label: 'Kept by you', rank: -1 }
			: c.result === 'pass' ? { tone: 'ok', label: 'Good', rank: 2 }
			: c.result === 'na' ? { tone: 'neutral', label: 'Does not apply', rank: 3 }
				: c.severity === 'warning' ? { tone: 'warn', label: 'To improve', rank: 1 } : { tone: 'danger', label: 'To fix', rank: 0 };
	const rows = $derived(item.checks.map((c) => ({ ...c, s: chipOf(c) })).sort((a, b) => a.s.rank - b.s.rank || b.weight - a.weight));
	const failing = $derived(rows.filter((r) => r.result === 'fail').length);
	const kept = $derived(item.kept?.length ?? 0);

	const images: Record<string, ImageKind> = {
		has_poster: 'poster', has_thumb: 'poster', poster_resolution: 'poster', has_background: 'background', background_resolution: 'background',
		has_logo: 'logo', logo_resolution: 'logo', has_square_art: 'square'
	};
	const texts = ['has_summary', 'has_tagline', 'generic_title', 'title_in_target_lang', 'summary_in_target_lang'];
	const hrefOf = (id: string) => (images[id] ? chooseHref(item, images[id]) : id === 'tmdb_linked' && !isChild(item) ? matchHref(item.rating_key) : '');
	const tabOf = (id: string): Tab | '' => (texts.includes(id) ? 'text' : id === 'subtitle_target_lang' && isVideo(item) ? 'subtitles' : '');
</script>

<div class="max-w-[62rem]">
	<p class="mb-3">{failing ? `${failing} check${failing > 1 ? 's' : ''} to fix.` : kept ? `Every check is good, and you kept ${kept} text${kept > 1 ? 's' : ''} as ${kept > 1 ? 'they are' : 'it is'}.` : 'Every check is good.'} The health is the share of points earned; each check counts for its points. <a href="/settings/checks#checks" class="text-link underline underline-offset-2">Choose the checks</a></p>
	{#if error}<p class="mb-3 text-danger" role="alert">{error}</p>{/if}
	<ul class="panel divide-y divide-line">
		{#each rows as c (c.id)}
			{@const k = keptField(c)}
			<li class="flex min-h-12 flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2">
				<span class="@3xl:w-32"><StatusChip tone={c.s.tone} label={c.s.label} /></span>
				<span class="min-w-0 flex-1 basis-40 @max-3xl:order-first @max-3xl:basis-full @max-3xl:font-medium {c.result === 'na' && !k ? 'text-muted' : ''}">{c.name}
					{#if k}<span class="block text-sm text-muted [overflow-wrap:anywhere]">You kept {k.field === 'title' ? `“${k.text}”` : 'your summary'} {ago(k.kept_at)}.</span>{/if}</span>
				<span class="text-sm text-muted">{k ? 'Not counted' : `${c.weight} point${c.weight === 1 ? '' : 's'}`}</span>
				<span class="ml-auto min-w-20 text-right">
					{#if k}<button type="button" class="btn" disabled={busy} onclick={() => recheck(k.field)}>Check it again<span class="sr-only">: {c.name}</span></button>
					{:else if c.result === 'fail'}
						{@const href = hrefOf(c.id)}
						{@const tab = tabOf(c.id)}
						{#if href}<a {href} class="btn">Fix…<span class="sr-only"> {c.name}</span></a>{:else if tab}<button type="button" class="btn" onclick={() => ontab(tab)}>Fix…<span class="sr-only"> {c.name}</span></button>{/if}
					{/if}
				</span>
			</li>
		{/each}
	</ul>
</div>
