<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon from '#lib/components/Icon.svelte';

	// What a row of a list opens beside it. Under 1280 px it covers the list.
	let { href, onclose, width = 'w-[min(520px,100%)] xl:w-[clamp(470px,38vw,680px)]', children }: {
		href: string; // the same on a page of its own
		onclose: () => void;
		width?: string;
		children: Snippet;
	} = $props();
</script>

<svelte:window onkeydown={(e) => e.key === 'Escape' && !e.defaultPrevented && !document.querySelector('dialog[open]') && onclose()} />
<aside aria-label="Details" class="absolute inset-y-0 right-0 z-20 flex {width} flex-col border-l border-line bg-menu shadow-2xl xl:static xl:shrink-0 xl:shadow-none">
	<div class="flex shrink-0 items-center gap-2 border-b border-line py-1.5 pr-2 pl-4">
		<a {href} class="text-sm text-link underline underline-offset-2">Open full page ↗</a>
		<button type="button" class="ml-auto grid size-8 place-items-center rounded-lg text-muted hover:text-ink" aria-label="Close the details" title="Close (Esc)" onclick={onclose}><Icon name="close" /></button>
	</div>
	<div class="@container min-h-0 flex-1 overflow-y-auto">{@render children()}</div>
</aside>
