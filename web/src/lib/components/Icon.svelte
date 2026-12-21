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
		back: '<path d="M15 5l-7 7 7 7"/>'
	};
	export type IconName = keyof typeof paths;
</script>

<script lang="ts">
	let { name, size = 18, class: cls = '' }: { name: IconName; size?: number; class?: string } = $props();
</script>

<svg aria-hidden="true" width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8"
	stroke-linecap="round" stroke-linejoin="round" class="shrink-0 {cls}">{@html paths[name]}</svg>
