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
		<svg viewBox="0 0 46 20" class="h-3" aria-hidden="true">
			<text x="0" y="16" textLength="30" font-size="18" font-weight="800" font-family="system-ui, sans-serif"
				fill="#ffffff">ple</text>
			<!-- The "x", on the letters' x-height (6.5 to the 16 baseline): a white "<" whose arms
				continue the orange ">" chevron's arms at the same angle, so they form one X. -->
			<polygon points="42,6.5 45.6,6.5 40.6,11.25 45.6,16 42,16 37,11.25" fill="#ffffff" />
			<polygon points="32,6.5 35.6,6.5 40.6,11.25 35.6,16 32,16 37,11.25" fill="#e5a00d" />
		</svg>
	</a>
{/if}
