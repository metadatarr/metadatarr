<script lang="ts">
	import { session } from '#lib/session.svelte.ts';

	// "Open in Plex" (Plex Web on app.plex.tv) for an item of the selected server.
	// Clicks don't bubble, so it can sit inside a clickable row.
	let { ratingKey, type }: { ratingKey: string; type: string } = $props();

	const server = $derived(session.me?.server?.id ?? '');
	const href = $derived(
		`https://app.plex.tv/desktop/#!/server/${server}/details?key=${encodeURIComponent(
			`/library/${type === 'collection' ? 'collections' : 'metadata'}/${ratingKey}`
		)}`
	);
</script>

{#if server}
	<a {href} target="_blank" rel="noopener" title="Open in Plex" aria-label="Open in Plex"
		onclick={(e) => e.stopPropagation()}
		class="inline-flex h-6 shrink-0 items-center gap-1 rounded-lg border-2 border-line bg-[#1f1f1f] px-2 hover:brightness-125">
		<svg viewBox="0 0 48 20" class="h-3" aria-hidden="true">
			<text x="0" y="16" textLength="30" font-size="18" font-weight="800" font-family="system-ui, sans-serif"
				fill="#ffffff">ple</text>
			<polygon points="33,1 40,1 47,10 40,19 33,19 40,10" fill="#e5a00d" />
		</svg>
	</a>
{/if}
