<script lang="ts">
	import Icon from '#lib/components/Icon.svelte';
	import { facetNames, facets, single, type Counts, type Facet, type Filters, type Option, type View } from '#lib/library.ts';

	// The views and the filters, each choice with how many items it would keep.
	// A column of cards beside the list; with sheet, one group at a time (phone).
	let { views, view, filters, counts, viewCounts, options, sheet, onview, onfilters, onsave, ondelete, onhelp }: {
		views: View[];
		view: View;
		filters: Filters;
		counts: Counts;
		viewCounts: Record<string, number>;
		options: Record<Facet, Option[]>;
		sheet?: Facet | 'views'; // the group shown first
		onview: (v: View) => void;
		onfilters: (f: Filters) => void;
		onsave: () => void;
		ondelete: (v: View) => void;
		onhelp: (of: Facet) => void;
	} = $props();

	// The view's own groups first and open; the others follow, open once used.
	// Hard links are a group only with the media folders in the container.
	const groups = $derived([...view.facets, ...facets.filter((f) => !view.facets.includes(f))].filter((f) => f !== 'hardlink' || options.hardlink.length));
	let toggled = $state<Partial<Record<Facet, boolean>>>({});
	const isOpen = (f: Facet) => toggled[f] ?? (view.facets.includes(f) || !!filters[f]?.length);
	// svelte-ignore state_referenced_locally
	let tab = $state<Facet | 'views'>(sheet ?? 'views');

	function toggle(f: Facet, value: string) {
		const now = filters[f] ?? [];
		const next = now.includes(value) ? now.filter((v) => v !== value) : single.includes(f) ? [value] : [...now, value];
		onfilters({ ...filters, [f]: next });
	}
	// A choice with nothing behind it only takes space, unless it is on.
	const shown = (f: Facet) => options[f].filter((o) => counts[f][o.value] || filters[f]?.includes(o.value) || (view.facets.includes(f) && f !== 'type'));
	const dots = { ok: 'bg-grass', warn: 'bg-sun', danger: 'bg-cherry', run: 'bg-sky', wait: 'bg-wait', neutral: 'bg-muted' };
	const line = $derived(sheet ? 'min-h-11 border-b border-line' : 'min-h-[29px]');
</script>

{#snippet viewList()}
	{#each views as v (v.id)}
		<div class="group flex items-center rounded-md {line} {v.id === view.id ? 'bg-select font-semibold' : 'hover:bg-subtle'}">
			<button type="button" aria-current={v.id === view.id ? 'true' : undefined} class="flex min-w-0 flex-1 items-center gap-2 self-stretch px-2 text-left" onclick={() => onview(v)}>
				<span class="min-w-0 flex-1 truncate">{v.name}</span>
				<span class="font-mono text-xs {v.id === view.id ? 'text-link' : 'text-muted'}">{(viewCounts[v.id] ?? 0).toLocaleString()}</span>
			</button>
			{#if v.own}
				<button type="button" class="grid size-7 shrink-0 place-items-center text-muted hover:text-danger max-md:size-11" aria-label="Delete the view {v.name}" title="Delete this view" onclick={() => ondelete(v)}><Icon name="close" size={14} /></button>
			{/if}
		</div>
	{/each}
	<button type="button" class="flex w-full items-center gap-2 rounded-md px-2 text-left text-muted hover:text-ink {line}" onclick={onsave}><Icon name="plus" size={14} />Save current filters…</button>
{/snippet}

{#snippet choices(f: Facet)}
	{#if f === 'state' || f === 'hardlink'}<button type="button" class="px-1 pb-1 text-xs text-muted underline-offset-2 hover:text-ink hover:underline max-md:min-h-11 max-md:text-sm" onclick={() => onhelp(f)}>What do these mean?</button>{/if}
	{#each shown(f) as o (o.value)}
		<label class="flex cursor-pointer items-center gap-2.5 rounded-md px-1 hover:bg-subtle {line}">
			<input type="checkbox" checked={filters[f]?.includes(o.value) ?? false} onchange={() => toggle(f, o.value)} />
			{#if o.tone}<span class="size-2 shrink-0 rounded-full {dots[o.tone]}" aria-hidden="true"></span>{/if}
			<span class="min-w-0 flex-1 truncate">{o.label}</span>
			<span class="font-mono text-xs text-muted">{(counts[f][o.value] ?? 0).toLocaleString()}</span>
		</label>
	{:else}<p class="px-1 py-1 text-xs text-muted">Nothing to choose here.</p>{/each}
{/snippet}

{#if sheet}
	<div role="tablist" aria-label="Filter groups" class="-mx-1 mb-3 flex gap-1 overflow-x-auto rounded-lg bg-subtle p-1">
		{#each ['views', ...groups] as const as g (g)}
			<button type="button" role="tab" aria-selected={tab === g} class="min-h-10 shrink-0 rounded-md px-3.5 font-medium {tab === g ? 'bg-card text-ink' : 'text-muted'}"
				onclick={() => (tab = g)}>{g === 'views' ? 'Views' : facetNames[g]}{#if g !== 'views' && filters[g]?.length}<span class="ml-1.5 font-mono text-xs">{filters[g].length}</span>{/if}</button>
		{/each}
	</div>
	<div class="min-h-72">{#if tab === 'views'}{@render viewList()}{:else}{@render choices(tab)}{/if}</div>
{:else}
	<section class="panel p-2" aria-labelledby="views-title">
		<h2 id="views-title" class="px-1 pt-0.5 pb-1 text-sm">Views</h2>
		{@render viewList()}
	</section>
	{#each groups as f (f)}
		<section class="panel px-3 py-2">
			<h2 class="text-sm">
				<button type="button" class="flex w-full items-center py-0.5 text-left font-semibold" aria-expanded={isOpen(f)} onclick={() => (toggled[f] = !isOpen(f))}>
					<span class="flex-1">{facetNames[f]}</span>
					{#if !isOpen(f) && filters[f]?.length}<span class="mr-2 font-mono text-xs text-link">{filters[f].length}</span>{/if}
					<Icon name={isOpen(f) ? 'down' : 'right'} size={14} class="text-muted" />
				</button>
			</h2>
			{#if isOpen(f)}<div class="pt-1">{@render choices(f)}</div>{/if}
		</section>
	{/each}
{/if}
