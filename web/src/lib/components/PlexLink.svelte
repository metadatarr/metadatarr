<script lang="ts">
	import type { Snippet } from 'svelte';
	import { session } from '#lib/session.svelte.ts';

	// An item of the selected server in Plex Web (app.plex.tv).
	let { ratingKey, type, class: cls, children }: { ratingKey: string; type: string; class: string; children: Snippet } = $props();

	const server = $derived(session.me?.server?.id ?? '');
	const href = $derived(
		`https://app.plex.tv/desktop/#!/server/${server}/details?key=${encodeURIComponent(
			`/library/${type === 'collection' ? 'collections' : 'metadata'}/${ratingKey}`
		)}`
	);
</script>

{#if server}<a {href} target="_blank" rel="noopener" class={cls}>{@render children()}</a>{/if}
