<script lang="ts">
	import { afterNavigate, snapshot } from '$app/navigation';
	import type { Snippet } from 'svelte';
	import BackLink from '#lib/components/BackLink.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import { frame } from '#lib/frame.svelte.ts';

	// A page inside the frame: the top bar (title, actions) over the content,
	// which scrolls on its own and returns to its place on Back.
	let { title, sub = '', back, listed, wide = false, flush = false, ontitle, header, meta, actions, side, bar, panel, foot, dock, children }: {
		title: string;
		sub?: string;
		back?: { href: string; label: string }; // the parent page
		listed?: string; // what the status bar says is on screen
		wide?: boolean; // tables and studios use the full width
		flush?: boolean; // no space around the content: a list from edge to edge
		ontitle?: () => void; // on a phone the title opens a choice
		header?: Snippet; // replaces the top bar's content
		side?: Snippet; // stays left of the content
		bar?: Snippet; // stays above it
		panel?: Snippet; // stays right of it
		foot?: Snippet; // stays under it
		dock?: Snippet; // stays under all of them
		meta?: Snippet; // beside the title, e.g. a status
		actions?: Snippet;
		children: Snippet;
	} = $props();

	$effect(() => {
		frame.listed = listed ?? title;
	});

	let box = $state<HTMLElement>();
	let content = $state<HTMLElement>();

	// Rows load after the page shows: keep trying until the content is tall
	// enough, unless the user scrolls first.
	let wanted: number | null = null;
	function restore() {
		if (wanted === null || !box || box.scrollHeight - box.clientHeight < wanted) return;
		box.scrollTop = wanted;
		wanted = null;
	}
	const forget = () => (wanted = null);
	snapshot<number>({
		id: 'screen-scroll',
		capture: () => box?.scrollTop ?? 0,
		restore: (y) => {
			wanted = y || null;
			restore();
		}
	});
	$effect(() => {
		if (!content) return;
		const seen = new ResizeObserver(restore);
		seen.observe(content);
		return () => seen.disconnect();
	});
	// Another item in the same page starts at the top.
	afterNavigate((nav) => {
		if (nav.type !== 'popstate' && nav.type !== 'enter' && nav.from?.url.pathname !== nav.to?.url.pathname && !nav.to?.url.hash) box?.scrollTo(0, 0);
	});
</script>

<header class="flex min-h-[60px] shrink-0 flex-wrap items-center gap-x-3 gap-y-2 border-b border-line px-4 py-2.5">
	{#if header}{@render header()}{:else}
		{#if back}<BackLink {...back} />{/if}
		<div class="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5 max-md:flex-1 max-md:basis-40">
			<h1 class="text-2xl leading-snug [overflow-wrap:anywhere] md:text-lg">
				{#if ontitle}
					<button type="button" class="flex min-h-10 items-center gap-1 text-left text-[clamp(17px,5.2vw,22px)] font-semibold whitespace-nowrap md:hidden" onclick={ontitle}>{title}<Icon name="down" size={16} class="text-muted" /></button>
					<span class="max-md:hidden">{title}</span>
				{:else}{title}{/if}
			</h1>
			{#if sub}<span class="text-sm text-muted">{sub}</span>{/if}
			{@render meta?.()}
		</div>
		{#if actions}<div class="flex flex-wrap items-center gap-2 md:ml-auto">{@render actions()}</div>{/if}
	{/if}
</header>
<div class="relative flex min-h-0 flex-1 max-md:flex-col">
	{@render side?.()}
	<div class="flex min-h-0 min-w-0 flex-1 flex-col">
		{@render bar?.()}
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div bind:this={box} data-scroll class="relative min-h-0 flex-1 overflow-x-hidden overflow-y-auto" onwheel={forget} ontouchmove={forget} onkeydown={forget} onpointerdown={forget}>
			<div bind:this={content} class="screen {flush ? '' : 'px-4 pt-4 pb-10'} {wide || flush ? '' : 'max-w-5xl'}">
				{@render children()}
			</div>
		</div>
		{@render foot?.()}
	</div>
	{@render panel?.()}
</div>
{@render dock?.()}

<style>
	/* The padding above is the gap: a page's first block keeps no margin of its own. */
	.screen > :global(:first-child) {
		margin-top: 0;
	}
</style>
