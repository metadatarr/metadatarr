<script lang="ts">
	import type { Snippet } from 'svelte';

	// A button that opens a small panel under it (or above, with up). It closes
	// on Escape, on a click elsewhere, and, unless it stays, on a click inside.
	let { button, children, label, up = false, start = false, stay = false, class: cls = 'btn', width = 'w-64' }: {
		button: Snippet;
		children: Snippet;
		label?: string;
		up?: boolean;
		start?: boolean; // from the button's left edge
		stay?: boolean;
		class?: string;
		width?: string;
	} = $props();

	let open = $state(false);
	let root = $state<HTMLElement>();
	let trigger = $state<HTMLButtonElement>();
	// Under its button's right edge, moved when that would leave the screen.
	const inside = (panel: HTMLElement) => {
		const out = 8 - panel.getBoundingClientRect().left;
		if (out > 0 && !start) panel.style.right = `${-out}px`;
	};
	function onkeydown(e: KeyboardEvent) {
		if (e.key !== 'Escape' || !open) return;
		e.stopPropagation();
		open = false;
		trigger?.focus();
	}
</script>

<svelte:window onpointerdown={(e) => open && !root?.contains(e.target as Node) && (open = false)} />
<!-- svelte-ignore a11y_no_static_element_interactions -->
<div bind:this={root} class="relative" {onkeydown}>
	<button bind:this={trigger} type="button" class={cls} aria-label={label} aria-expanded={open} onclick={() => (open = !open)}>{@render button()}</button>
	{#if open}
		<!-- svelte-ignore a11y_click_events_have_key_events -->
		<div class="panel absolute {start ? 'left-0' : 'right-0'} z-40 max-h-[70vh] {width} overflow-y-auto p-1.5 shadow-xl {up ? 'bottom-full mb-2' : 'top-full mt-2'}" {@attach inside}
			onclick={(e) => !stay && (e.target as Element).closest('button, a') && (open = false)}>{@render children()}</div>
	{/if}
</div>
