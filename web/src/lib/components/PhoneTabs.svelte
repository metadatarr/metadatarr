<script lang="ts">
	import { page } from '$app/state';
	import Icon from '#lib/components/Icon.svelte';
	import { destinationHref, destinationOf, destinations, frame } from '#lib/frame.svelte.ts';

	const here = $derived(destinationOf(page.url.pathname));
</script>

{#if !frame.busy}
<nav aria-label="Main" class="flex shrink-0 border-t border-line bg-menu pb-[env(safe-area-inset-bottom)] md:hidden">
	{#each destinations as d (d.href)}
		{@const on = here === d.href}
		{@const n = d.href === '/subtitles/review' ? frame.status?.review : d.href === '/jobs' ? frame.status?.running : 0}
		<a href={destinationHref(d.href)} aria-current={on ? 'page' : undefined}
			class="relative flex min-w-0 flex-1 flex-col items-center gap-[3px] pt-2 pb-1.5 text-[11px] {on ? 'font-semibold text-link' : 'font-medium text-muted'}">
			<Icon name={d.icon} size={22} />{d.label}
			{#if n}
				<span class="absolute top-1 left-[56%] rounded-full px-[5px] text-[10px] {d.href === '/jobs' ? 'bg-run-soft text-run' : 'bg-wait-soft text-wait'}">{n}<span
					class="sr-only">{d.href === '/jobs' ? ' running' : ' to check'}</span></span>
			{/if}
		</a>
	{/each}
</nav>
{/if}
