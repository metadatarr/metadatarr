<script lang="ts">
	import type { Tone } from '#lib/library.ts';
	import StatusChip from '#lib/components/StatusChip.svelte';

	// The top of a job: its name, what it does, where it is.
	let { title, href, line, tone, label, share = null }: {
		title: string;
		href?: string; // the item
		line: string;
		tone: Tone;
		label: string;
		share?: number | null; // while it runs, 0 to 1
	} = $props();
</script>

<header>
	<h2 class="text-xl leading-snug [overflow-wrap:anywhere]">{#if href}<a {href} class="hover:underline">{title}</a>{:else}{title}{/if}</h2>
	<p class="mb-1.5 text-sm text-muted">{line}</p>
	<StatusChip {tone} {label} />
	{#if share !== null}<div class="mt-4 h-1.5 overflow-hidden rounded-full bg-subtle"><div class="h-full bg-run transition-[width]" style="width: {Math.max(2, share * 100)}%"></div></div>{/if}
</header>
