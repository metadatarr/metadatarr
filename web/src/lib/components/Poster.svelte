<script lang="ts">
	import type { Row } from '#lib/library.ts';

	// The poster of a line (an episode: its show's), or a plain box without one.
	let { row, width, class: cls }: { row: Row; width: number; class: string } = $props();
	const key = $derived((row.open.type === 'episode' && row.entries[0].show?.rating_key) || row.open.rating_key);
</script>

<span class="block shrink-0 overflow-hidden bg-subtle {cls}"><img src="/api/items/{key}/image/poster?w={width}&v={encodeURIComponent(row.open.scanned_at)}" alt="" loading="lazy" class="size-full object-cover"
	onerror={(e) => ((e.currentTarget as HTMLElement).style.visibility = 'hidden')} /></span>
