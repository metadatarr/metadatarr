<script lang="ts" module>
	// The storyboard's line icons, drawn on a 24 px grid.
	const paths = {
		brand: '<circle cx="10" cy="10" r="7"/><path d="M15.5 15.5L21 21"/>',
		overview: '<path d="M3 11l9-7 9 7"/><path d="M5 10v10h14V10"/>',
		library: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M7 4v16M17 4v16M3 9h4M3 15h4M17 9h4M17 15h4"/>',
		show: '<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M7 15h4M13 15h4M7 11h10"/>',
		review: '<path d="M3 13h5l2 3h4l2-3h5"/><path d="M5 5h14l2 8v6H3v-6z"/>',
		jobs: '<path d="M3 12h4l3-8 4 16 3-8h4"/>',
		settings: '<path d="M4 6h10M18 6h2M4 12h4M12 12h8M4 18h12M20 18h0"/><circle cx="16" cy="6" r="2"/><circle cx="10" cy="12" r="2"/><circle cx="18" cy="18" r="2"/>',
		menu: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4v16"/>',
		signout: '<path d="M15 4h4v16h-4"/><path d="M10 8l-4 4 4 4M6 12h10"/>',
		search: '<circle cx="11" cy="11" r="6"/><path d="M16 16l4 4"/>',
		columns: '<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4v16M15 4v16"/>',
		upload: '<path d="M12 16V4M7 9l5-5 5 5"/><path d="M4 15v5h16v-5"/>',
		scan: '<path d="M20 12a8 8 0 1 1-2.3-5.7"/><path d="M20 3v4h-4"/>',
		more: '<path d="M5 12h.01M12 12h.01M19 12h.01" stroke-width="3"/>',
		close: '<path d="M6 6l12 12M18 6L6 18"/>',
		plus: '<path d="M12 5v14M5 12h14"/>',
		down: '<path d="M6 9l6 6 6-6"/>',
		right: '<path d="M9 6l6 6-6 6"/>',
		filter: '<path d="M4 6h16M7 12h10M10 18h4"/>',
		image: '<rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="9" cy="10" r="2"/><path d="M21 16l-5-5-9 9"/>',
		ai: '<path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z"/>',
		undo: '<path d="M8 5L4 9l4 4"/><path d="M4 9h10a5 5 0 0 1 0 10h-3"/>',
		redo: '<path d="M16 5l4 4-4 4"/><path d="M20 9H10a5 5 0 0 0 0 10h3"/>',
		play: '<path d="M7 5l12 7-12 7z"/>',
		minus: '<path d="M5 12h14"/>',
		full: '<path d="M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5"/>',
		back: '<path d="M15 5l-7 7 7 7"/>',
		pause: '<path d="M8 5v14M16 5v14" stroke-width="3"/>',
		prev: '<path d="M6 5v14M19 5l-10 7 10 7z"/>',
		next: '<path d="M18 5v14M5 5l10 7-10 7z"/>',
		repeat: '<path d="M17 3l4 4-4 4"/><path d="M3 11v-1a3 3 0 0 1 3-3h15M7 21l-4-4 4-4"/><path d="M21 13v1a3 3 0 0 1-3 3H3"/>',
		check: '<path d="M5 12l5 5L19 7"/>',
		pencil: '<path d="M4 20l1-4L16 5l3 3L8 19z"/><path d="M13 8l3 3"/>',
		trash: '<path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13"/>'
	};
	export type IconName = keyof typeof paths;
</script>

<script lang="ts">
	let { name, size = 18, class: cls = '' }: { name: IconName; size?: number; class?: string } = $props();
</script>

<svg aria-hidden="true" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"
	stroke-linecap="round" stroke-linejoin="round" class="shrink-0 {cls}">{@html paths[name]}</svg>
