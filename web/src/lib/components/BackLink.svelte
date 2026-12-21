<script lang="ts">
	import Icon from '#lib/components/Icon.svelte';
	import { previous } from '#lib/nav.svelte.ts';

	// href/label: the parent page, used when there is no previous page (new tab, bookmark).
	let { href, label }: { href: string; label: string } = $props();

	const prev = $derived(previous());
	const name = $derived(prev ? prev.title || 'Back' : label);

	function onclick(e: MouseEvent) {
		if (prev && e.button === 0 && !(e.ctrlKey || e.metaKey || e.shiftKey)) {
			e.preventDefault();
			history.back();
		}
	}
</script>

<a href={prev?.url ?? href} {onclick} aria-label="Back to {name}" title="Back to {name}"
	class="flex size-9 shrink-0 items-center justify-center rounded-lg border border-line bg-card hover:bg-subtle max-md:size-11"><Icon name="back" /></a>
