<script lang="ts">
	import Thumb from '#lib/components/Thumb.svelte';
	import type { Row } from '#lib/library.ts';

	// The poster of a line (an episode: its show's), or a plain box without one.
	let { row, width, class: cls }: { row: Row; width: number; class: string } = $props();
	const key = $derived((row.open.type === 'episode' && row.entries[0].show?.rating_key) || row.open.rating_key);
</script>

<Thumb src="/api/items/{key}/image/poster?w={width}&v={encodeURIComponent(row.open.scanned_at)}" class={cls} />
