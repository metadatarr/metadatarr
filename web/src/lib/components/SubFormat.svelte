<script lang="ts">
	// A subtitle's format as a small tag: text (SRT, ASS…) or PGS, an image track used for its timing only (#67).
	import { subFormat } from '#lib/flags.ts';

	let { codec }: { codec: string } = $props();
	const name = $derived(subFormat(codec));
	const image = $derived(name === 'PGS');
</script>

{#if codec}
	<span class="rounded border px-1 font-mono text-[10px] leading-4 {image ? 'border-sun bg-sun/20 text-ink' : 'border-line/60'}"
		title={image ? 'PGS image subtitle: used for its timing only (no text)' : `${name} text subtitle`}>{name}</span>
{/if}
