<script lang="ts">
	import type { Snippet } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import BackLink from '#lib/components/BackLink.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Screen from '#lib/components/Screen.svelte';
	import { findSettings, sections, settings } from '#lib/settings.svelte.ts';

	// A page of Settings: the sections beside it, "Find a setting…" above. On a
	// phone the sections are a page of their own, which this goes back to.
	let { title, parent, root = false, wide = false, actions, children }: {
		title: string;
		parent?: { href: string; label: string }; // the section a deeper page belongs to
		root?: boolean; // the phone's list of sections
		wide?: boolean;
		actions?: Snippet;
		children: Snippet;
	} = $props();

	const current = $derived(parent?.href ?? page.url.pathname);
	settings.load();

	let query = $state('');
	let find = $state<HTMLElement>();
	const found = $derived(findSettings(query));
	function open(href: string) {
		query = '';
		goto(href);
	}
</script>

<svelte:head><title>{title === 'Settings' ? '' : `${title} · `}Settings · Metadatarr</title></svelte:head>
<svelte:window onpointerdown={(e) => query && !find?.contains(e.target as Node) && (query = '')} />

{#snippet head()}
	{#if parent}<BackLink {...parent} />{:else if !root}<span class="md:hidden"><BackLink href="/settings" label="Settings" /></span>{/if}
	<h1 class="min-w-0 text-2xl md:text-lg">{#if !parent && !root}<span class="max-md:hidden">Settings</span><span class="md:hidden">{title}</span>{:else}{title}{/if}</h1>
	{#if !parent && !root}<span class="text-sm text-muted max-md:hidden">{title}</span>{/if}
	<div class="ml-auto flex flex-wrap items-center gap-2 {root ? 'max-md:ml-0 max-md:w-full' : ''}">
		{@render actions?.()}
		<div bind:this={find} class="relative {root ? 'max-md:w-full' : 'max-md:hidden'}">
			<Icon name="search" size={16} class="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted" />
			<input type="search" class="field w-64 pl-9 max-md:w-full" placeholder="Find a setting…" aria-label="Find a setting" bind:value={query}
				onkeydown={(e) => { if (e.key === 'Enter' && found[0]) open(found[0].href); else if (e.key === 'Escape') query = ''; }} />
			{#if query.trim()}
				<ul class="panel absolute top-full right-0 left-0 z-40 mt-1.5 p-1.5 shadow-xl">
					{#each found as x (x.href)}<li><a href={x.href} class="block rounded-lg px-3 py-2 hover:bg-subtle" onclick={() => (query = '')}>{x.label}</a></li>
					{:else}<li class="px-3 py-2 text-sm text-muted">Nothing by that name.</li>{/each}
				</ul>
			{/if}
		</div>
	</div>
{/snippet}

{#snippet side()}
	<nav aria-label="Settings sections" class="w-[262px] shrink-0 space-y-1 overflow-y-auto border-r border-line p-3 max-lg:w-52 max-md:hidden">
		{#each sections as s (s.href)}
			<a href={s.href} aria-current={current === s.href ? 'page' : undefined} class="block rounded-lg px-3 py-2 {current === s.href ? 'bg-select' : 'hover:bg-subtle'}">
				<span class="font-semibold">{s.label}</span><span class="block text-xs text-muted">{s.about}</span></a>
		{/each}
	</nav>
{/snippet}

<Screen title={title} header={head} {side} {wide} flush={root}>
	{#if settings.error && !settings.ready}
		<p class="text-danger {root ? 'p-4' : ''}" role="alert">The settings could not be read: {settings.error}. <button type="button" class="text-link underline underline-offset-2" onclick={settings.load}>Try again</button></p>
	{:else if !settings.ready}<p class="text-muted {root ? 'p-4' : ''}">Loading…</p>
	{:else}{@render children()}{/if}
</Screen>
