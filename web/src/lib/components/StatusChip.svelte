<script lang="ts">
	import type { Tone } from '#lib/library.ts';

	// A status in words on its color; with href, a link to where it is handled.
	let { tone, label, title, href }: { tone: Tone; label: string; title?: string; href?: string } = $props();
	const colors: Record<Tone, string> = {
		ok: 'bg-ok-soft text-ok', warn: 'bg-warn-soft text-warn', danger: 'bg-danger-soft text-danger',
		run: 'bg-run-soft text-run', wait: 'bg-wait-soft text-wait', neutral: 'bg-neutral-soft text-neutral'
	};
	const cls = $derived(`inline-flex items-center gap-1.5 rounded px-2 text-xs leading-5 font-semibold whitespace-nowrap ${colors[tone]}`);
</script>

{#snippet inner()}<span class="size-1.5 shrink-0 rounded-full bg-current" aria-hidden="true"></span>{label}{/snippet}
{#if href}<a {href} {title} class="{cls} hover:underline">{@render inner()}</a>{:else}<span {title} class={cls}>{@render inner()}</span>{/if}
