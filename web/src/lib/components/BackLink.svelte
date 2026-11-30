<script lang="ts">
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

<a
	href={prev?.url ?? href}
	{onclick}
	title="Back to {name}"
	class="btn-sticker inline-block max-w-full truncate bg-card px-2.5 py-0.5 text-sm text-ink align-middle">← {name}</a
>
