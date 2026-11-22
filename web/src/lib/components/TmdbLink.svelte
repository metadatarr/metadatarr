<script lang="ts">
	// "Open in TMDB" with a TMDB-style wordmark (brand gradient on TMDB navy).
	// Clicks don't bubble, so it can sit inside a clickable row.
	let { href }: { href: string } = $props();
	// Unique per instance: a gradient defined inside a hidden copy (table vs cards) would not render.
	const uid = $props.id();
	const gid = `tmdb-gradient-${uid}`;
</script>

<a {href} target="_blank" rel="noopener" onclick={(e) => e.stopPropagation()}
	class="inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg border-2 border-line bg-[#0d253f] px-2 py-0.5 text-xs font-semibold text-white hover:brightness-125">
	<svg viewBox="0 0 70 20" class="h-3" aria-hidden="true">
		<defs>
			<linearGradient id={gid} x1="0" x2="1">
				<stop offset="0" stop-color="#90cea1" />
				<stop offset="0.56" stop-color="#3cbec9" />
				<stop offset="1" stop-color="#00b3e5" />
			</linearGradient>
		</defs>
		<text x="0" y="17" textLength="50" font-size="20" font-weight="800" font-family="system-ui, sans-serif"
			fill="url(#{gid})">TMDB</text>
		<rect x="54" y="4" width="16" height="13" rx="6.5" fill="url(#{gid})" />
	</svg>
	Open in TMDB
</a>
