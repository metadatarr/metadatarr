<script lang="ts">
	import { onMount } from 'svelte';
	import { api, usd, type AIJobList } from '#lib/api.ts';
	import { catalog, loadCatalog } from '#lib/catalog.svelte.ts';
	import { checksMin } from '#lib/checksMin.svelte.ts';
	import Icon, { type IconName } from '#lib/components/Icon.svelte';
	import Libraries from '#lib/components/Libraries.svelte';
	import Poster from '#lib/components/Poster.svelte';
	import Screen from '#lib/components/Screen.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { frame, refreshStatus } from '#lib/frame.svelte.ts';
	import { jobKinds, jobRows, type JobRow, type JobState } from '#lib/jobs.ts';
	import { addedOf, applyFilters, misses, problemsOf, sortRows, toRows, viewHref, views, type Filters, type Tone } from '#lib/library.ts';
	import { Scans } from '#lib/scans.svelte.ts';
	import { session } from '#lib/session.svelte.ts';
	import { ago } from '#lib/time.ts';

	const server = $derived(session.me?.server);
	const scans = new Scans(async () => {
		await loadCatalog();
		refreshStatus();
	});
	onMount(() => {
		scans.poll();
		return () => scans.stop();
	});

	// The jobs, read again when the status says that something moved.
	let jobs = $state.raw<JobRow[]>([]);
	$effect(() => {
		if (!frame.status) return;
		api<AIJobList>('GET', '/api/jobs').then((r) => (jobs = jobRows(r).filter((j) => !j.lab)), () => {}); // the Jobs page tells why
	});
	const running = $derived(jobs.filter((j) => j.state === 'running'));
	const latest = $derived(jobs.filter((j) => j.state !== 'running' && !j.estimated).slice(0, 5));
	const kindOf = (j: JobRow) => jobKinds.find((k) => k.key === j.kind)!.label.replace('✦ ', '');
	const chip = (j: JobRow): { tone: Tone; label: string } =>
		j.state === 'waiting' ? { tone: 'wait', label: 'Review' } : j.label === 'Uploaded' ? { tone: 'ok', label: 'In Plex' } : { tone: ({ done: 'neutral', failed: 'danger' } as Record<JobState, Tone>)[j.state], label: j.label };

	// ---- What to do next
	const kept = (view: string, filters: Filters = {}) => applyFilters(catalog.entries, { ...views.find((v) => v.id === view)!.filters, ...filters }, '');
	const toFix = { state: ['missing', 'desync', 'low'] };
	const found = { logo: ['in_language', 'other_language'] };
	type Step = { icon: IconName; count: number; title: string; why: string; button: string; href: string };
	const steps = $derived.by<Step[]>(() => {
		const subs = kept('subtitles', toFix);
		const { missing = 0, desync = 0, low = 0 } = subs.counts.state;
		const logos = kept('logos');
		const { in_language = 0, other_language = 0 } = logos.counts.logo;
		const without = logos.kept.length - in_language - other_language;
		const links = kept('unmatched');
		const { suggested = 0 } = links.counts.link;
		return [
			{ icon: 'review', count: frame.status?.review ?? 0, title: 'Check finished results', why: 'Nothing goes to Plex until you say so', button: 'Check them', href: '/subtitles/review' },
			{
				icon: 'show', count: subs.kept.length, title: `Get good ${catalog.lang} subtitles`.replace('  ', ' '), button: 'Choose items', href: viewHref('subtitles', toFix),
				why: [missing && `${missing} ha${missing === 1 ? 's' : 've'} none`, desync && `${desync} appear${desync === 1 ? 's' : ''} too early or too late`, low && `${low} may have wrong lines`].filter(Boolean).join(', ')
			},
			{
				icon: 'image', count: in_language + other_language, title: 'Add missing logos', button: 'See logos', href: viewHref('logos', found),
				why: `A logo is ready to use${without ? `; none was found for ${without} more` : ''}`
			},
			{
				icon: 'library', count: links.kept.length, title: 'Tell us what these are', button: 'Match them', href: viewHref('unmatched'),
				why: suggested ? `${suggested} only need${suggested === 1 ? 's' : ''} your yes` : 'No match on TMDB, so nothing can be filled in'
			}
		].filter((s) => s.count > 0) as Step[];
	});

	// ---- New this week
	const added = $derived(kept('new').kept);
	const incomplete = $derived(added.filter(misses));
	const newest = $derived(sortRows(toRows(incomplete.length ? incomplete : added, true), { by: 'added', desc: true }).slice(0, 6));

	const scan = $derived(scans.scan);
	const phases = { plex: 'Reading from Plex', tmdb: 'Linking with TMDB', fanart: 'Looking up logos and square art' };
</script>

<svelte:head><title>Overview · Metadatarr</title></svelte:head>

{#snippet bar(share: number | null)}
	<div class="mt-1.5 h-1.5 overflow-hidden rounded-full bg-subtle"><div class="h-full bg-sky transition-[width]" style="width:{Math.round((share ?? 0) * 100)}%"></div></div>
{/snippet}

<Screen title="Overview" sub={server ? `Plex · ${server.name}` : ''} listed={catalog.loaded ? `${catalog.entries.length.toLocaleString()} items` : 'Overview'} wide>
	{#snippet actions()}
		<button type="button" class="btn" disabled={scans.blocked} onclick={() => scans.start()}><Icon name="scan" size={16} /><span class="max-md:sr-only">Scan all libraries</span></button>
	{/snippet}

	{#if scans.error}<p class="mb-3 text-danger" role="alert">{scans.error}</p>{/if}
	{#if scans.stale}
		<p class="mb-3 flex flex-wrap items-center gap-2" role="status">Status unavailable. {#if scans.updated}Last updated {scans.updated}.{/if} Retrying…
			<button type="button" class="text-link underline" disabled={scans.reading} onclick={scans.poll}>Refresh status</button></p>
	{/if}
	{#if scan && !scans.running && (scan.status === 'failed' || scan.message)}
		<p class="panel mb-3 px-4 py-2.5" role="status">{#if scan.status === 'failed'}<span class="text-danger">The last scan failed: {scan.error}</span>
			{:else}<span class="text-warn">{scan.message}</span> <a href="/settings" class="text-link underline">Open settings</a>{/if}</p>
	{/if}

	<div class="grid grid-cols-[minmax(0,1fr)] items-start gap-4 xl:grid-cols-[minmax(0,1fr)_360px]">
		<div class="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 max-xl:contents">
			{#if !catalog.loaded}
				{#if !scans.stale && !scans.running}<p class="text-muted">Loading…</p>{/if}
			{:else if !catalog.libraries.length}
				{#if !scans.running}
					<div class="panel p-8 text-center"><p class="text-lg font-semibold">No library read yet</p>
						<p class="mt-1 mb-4 text-muted">Metadatarr reads your films and shows from Plex, then says what they lack. It changes nothing.</p>
						<button type="button" class="btn btn-main" disabled={scans.blocked} onclick={() => scans.start()}>Read my libraries</button></div>
				{/if}
			{:else}
				<section class="panel overflow-hidden max-md:-mx-4 max-md:-mt-4 max-md:rounded-none max-md:border-x-0 max-md:border-t-0 max-md:bg-transparent" aria-labelledby="next">
					<h2 id="next" class="border-b border-line px-4 py-2.5 text-lg max-md:sr-only">What to do next</h2>
					<ul class="divide-y divide-line">
						{#each steps as s, i (s.title)}
							<li class="relative flex min-h-[62px] items-center gap-3.5 px-4 py-2">
								<Icon name={s.icon} class="text-muted" />
								<span class="w-14 text-right text-2xl max-md:order-last max-md:w-auto">{s.count.toLocaleString()}</span>
								<span class="min-w-0 flex-1"><b class="block font-semibold">{s.title}</b><span class="block text-sm text-muted">{s.why}</span></span>
								<a href={s.href} class="btn {i === 0 ? 'btn-main' : ''} max-md:sr-only max-md:after:absolute max-md:after:inset-0">{s.button}</a>
								<Icon name="right" size={16} class="order-last text-muted md:hidden" />
							</li>
						{:else}<li class="px-4 py-5"><b class="block font-semibold">Nothing to do</b><span class="text-muted">Every item has what Metadatarr can find for it.</span></li>{/each}
					</ul>
				</section>

				<section class="overflow-hidden md:panel" aria-labelledby="new">
					<div class="flex flex-wrap items-center gap-x-2.5 gap-y-1 md:border-b md:border-line md:py-1.5 md:pr-3 md:pl-4">
						<div class="mr-auto md:flex md:items-baseline md:gap-2.5"><h2 id="new" class="text-lg">New this week</h2>
							<span class="text-sm text-muted">{added.length ? `${added.length} added, ${incomplete.length ? `${incomplete.length} miss${incomplete.length === 1 ? 'es' : ''} something` : 'nothing missing'}` : 'Plex got nothing new in the last 7 days'}</span></div>
						{#if added.length}<a href={viewHref('new')} class="px-2 py-1.5 font-semibold hover:underline max-md:min-h-11 max-md:content-center {incomplete.length ? 'max-md:hidden' : ''}">See all {added.length}</a>{/if}
						{#if incomplete.length}<a href="{viewHref('new')}&tick=missing" class="btn">Fix {incomplete.length === 1 ? 'it' : `these ${incomplete.length}`}…</a>{/if}
					</div>
					<ul class="max-md:mt-2 max-md:flex max-md:gap-3 max-md:overflow-x-auto md:grid md:grid-cols-2 xl:grid-cols-3">
						{#each newest as r (r.key)}
							{@const lacking = problemsOf(r, checksMin.value)}
							<li class="relative flex min-w-0 gap-3 max-md:w-28 max-md:shrink-0 max-md:flex-col max-md:gap-1.5 md:px-3.5 md:py-3">
								<Poster row={r} width={240} class="h-[58px] w-10 rounded max-md:h-[150px] max-md:w-28" />
								<div class="min-w-0">
									<a href="/items/{r.open.rating_key}" class="block truncate font-semibold after:absolute after:inset-0 hover:underline">{r.title}</a>
									<span class="block truncate text-xs leading-5 text-muted">{r.detail}<span class="max-md:hidden">{r.detail ? ' · ' : ''}{ago(new Date(addedOf(r) * 1000).toISOString())}</span></span>
									<span class="flex flex-wrap gap-1" title={lacking.map((s) => s.label).join(', ')}>
										{#if lacking.length}<StatusChip {...lacking[0]} />{#if lacking.length > 1}<StatusChip tone="neutral" label="+{lacking.length - 1}" />{/if}
										{:else}<StatusChip tone="ok" label="Complete" />{/if}</span>
								</div>
							</li>
						{/each}
					</ul>
				</section>
			{/if}
			{#if catalog.libraries.length}<div class="order-2 min-w-0"><Libraries libraries={catalog.libraries} {scans} lang={catalog.lang} /></div>{/if}
		</div>

		<div class="grid grid-cols-[minmax(0,1fr)] gap-4 max-xl:contents">
			{#if running.length || scans.running}
				<section class="panel order-1" aria-labelledby="running">
					<h2 id="running" class="border-b border-line px-4 py-2.5 text-lg">Running now</h2>
					<ul class="divide-y divide-line px-4">
						{#if scan && scans.running}
							<li class="py-3" aria-live="polite">
								<div class="flex justify-between gap-3"><b class="font-semibold">Scan · {phases[scan.phase]}</b><span class="font-mono text-xs text-muted">{scan.done} / {scan.total || '?'}</span></div>
								{@render bar(scan.total ? scan.done / scan.total : 0)}
							</li>
						{/if}
						{#each running.slice(0, 4) as j (j.key)}
							<li class="py-3">
								<a href={j.href} class="flex justify-between gap-3 hover:underline"><b class="truncate font-semibold">{kindOf(j)} · {j.title}</b></a>
								{@render bar(j.share)}
								<span class="mt-1 block text-sm text-muted">{[j.step, j.progress].filter(Boolean).join(' · ')}</span>
							</li>
						{/each}
						{#if running.length > 4}<li class="py-3"><a href="/jobs?state=running" class="text-link hover:underline">{running.length - 4} more</a></li>{/if}
					</ul>
				</section>
			{/if}
			{#if latest.length}
				<section class="panel order-3" aria-labelledby="latest">
					<h2 id="latest" class="border-b border-line px-4 py-2.5 text-lg">Latest activity</h2>
					<ul class="divide-y divide-line px-4">
						{#each latest as j (j.key)}
							<li class="flex items-center gap-2.5 py-2.5"><StatusChip {...chip(j)} /><a href={j.href} class="min-w-0 flex-1 truncate hover:underline" title="{kindOf(j)} · {j.title}">{j.kind === 'translate' ? '' : `${kindOf(j)} · `}{j.title}</a><span class="shrink-0 text-xs text-muted">{ago(j.updated)}</span></li>
						{/each}
					</ul>
				</section>
			{/if}
			{#if frame.status && (frame.status.balance !== null || frame.status.spent_month > 0)}
				<section class="panel order-4" aria-labelledby="spend">
					<h2 id="spend" class="border-b border-line px-4 py-2.5 text-lg">AI spend</h2>
					<dl class="grid grid-cols-[1fr_auto] gap-y-1.5 px-4 py-3 text-muted [&_dd]:font-mono [&_dd]:text-ink">
						<dt>This month</dt><dd>{usd(frame.status.spent_month)}</dd>
						{#if frame.status.balance !== null}<dt>OpenRouter balance</dt><dd>{usd(frame.status.balance)}</dd>{/if}
					</dl>
				</section>
			{/if}
		</div>
	</div>
</Screen>
