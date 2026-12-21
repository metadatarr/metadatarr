<script lang="ts">
	import { page } from '$app/state';
	import Icon from '#lib/components/Icon.svelte';
	import { destinationHref, destinationOf, destinations, frame, toggleMenu } from '#lib/frame.svelte.ts';
	import { libraryHref } from '#lib/library.ts';
	import { logout, session } from '#lib/session.svelte.ts';

	const here = $derived(destinationOf(page.url.pathname));
	const narrow = $derived(frame.collapsed);
	const item = 'flex items-center gap-2.5 rounded-lg px-2.5 hover:bg-subtle';
</script>

<aside class="hidden shrink-0 flex-col border-r border-line bg-menu px-2.5 py-3.5 md:flex {narrow ? 'w-[60px]' : 'w-[228px]'}">
	<div class="flex items-center gap-2.5 px-2.5 pb-3 {narrow ? 'flex-col px-0' : ''}">
		<a href="/" class="flex items-center gap-2.5 text-[18px] leading-7 font-semibold" aria-label="Metadatarr">
			<Icon name="brand" size={22} class="text-link" />{#if !narrow}Metadatarr{/if}
		</a>
		<button type="button" class="rounded text-muted hover:text-ink {narrow ? 'mt-1' : 'ml-auto'}" onclick={toggleMenu}
			aria-expanded={!narrow} aria-label={narrow ? 'Expand the menu' : 'Collapse the menu'} title={narrow ? 'Expand the menu' : 'Collapse the menu'}>
			<Icon name="menu" /></button>
	</div>

	<nav aria-label="Main" class="flex flex-col gap-0.5">
		{#each destinations as d (d.href)}
			{@const on = here === d.href}
			<a href={destinationHref(d.href)} aria-current={on ? 'page' : undefined} title={narrow ? d.label : undefined}
				class="{item} py-[7px] {on ? 'bg-subtle font-semibold' : 'font-medium'}">
				<Icon name={d.icon} class={on ? 'text-link' : 'text-muted'} />
				<span class={narrow ? 'sr-only' : ''}>{d.label}</span>
				{#if d.href === '/subtitles/review' && frame.status?.review}
					<span class="ml-auto text-xs font-normal text-muted {narrow ? 'sr-only' : ''}">{frame.status.review}<span class="sr-only"> to check</span></span>
				{:else if d.href === '/jobs' && frame.failed}
					<span class="ml-auto text-xs font-normal text-muted" title="Job status unavailable"><span aria-hidden="true">?</span><span class="sr-only">Job status unavailable</span></span>
				{:else if d.href === '/jobs' && frame.status?.running}
					<span class="ml-auto text-xs font-normal text-muted {narrow ? 'sr-only' : ''}">{frame.status.running} running</span>
				{/if}
			</a>
		{/each}
	</nav>

	{#if frame.status?.libraries.length}
		<div class="mx-1.5 my-3 h-px bg-line"></div>
		<nav aria-label="Libraries" class="flex min-h-0 flex-col gap-0.5 overflow-y-auto">
			{#if !narrow}<div class="px-2.5 pb-1 text-[11px] font-semibold tracking-[0.08em] text-muted" aria-hidden="true">LIBRARIES</div>{/if}
			{#each frame.status.libraries as l (l.key)}
				{@const on = page.url.pathname === '/library' && page.url.searchParams.get('library') === l.key}
				<a href={libraryHref(l.key)} aria-current={on ? 'page' : undefined} title={l.title}
					class="{item} shrink-0 py-2 {on ? 'bg-subtle font-semibold' : ''}">
					<Icon name={l.type === 'movie' ? 'library' : 'show'} size={16} class="text-muted" />
					<span class={narrow ? 'sr-only' : 'min-w-0 truncate'}>{l.title}</span>
					{#if !narrow}<span class="ml-auto text-xs font-normal text-muted">{l.count.toLocaleString()}</span>{/if}
				</a>
			{/each}
		</nav>
	{/if}

	<div class="mt-auto flex items-center gap-2 border-t border-line px-2.5 pt-2.5 text-xs text-muted {narrow ? 'justify-center px-0' : ''}">
		{#if !narrow}
			<div class="min-w-0 flex-1">
				{#if frame.version}
					{#if frame.openNotes}
						<button type="button" class="block hover:text-ink hover:underline" title="What's new" onclick={frame.openNotes}>Version v{frame.version}</button>
					{:else}<span class="block">Version {frame.version}</span>{/if}
				{/if}
				{#if session.me?.server}
					<span class="flex items-center gap-1.5"><span class="size-[7px] shrink-0 rounded-full bg-grass" aria-hidden="true"></span>
						<span class="truncate">Plex · {session.me.server.name}</span></span>
				{/if}
			</div>
		{/if}
		<button type="button" class="rounded p-1 hover:text-ink" onclick={logout} aria-label="Sign out"
			title="Sign out{session.me?.user ? ` (${session.me.user.username})` : ''}"><Icon name="signout" size={16} /></button>
	</div>
</aside>
