<script lang="ts">
	// mood "reel": film reel with a magnifying glass (brand); "happy": smiling sun (empty states).
	let { mood = 'reel', class: cls = '' }: { mood?: 'reel' | 'happy'; class?: string } = $props();
</script>

<svg viewBox="0 0 40 40" class={cls} aria-hidden="true">
	{#if mood === 'reel'}
		<circle cx="17" cy="17" r="13" fill="#fff" stroke="var(--color-line)" stroke-width="3" />
		<circle cx="17" cy="11" r="3" fill="var(--color-line)" />
		<circle cx="11" cy="19" r="3" fill="var(--color-line)" />
		<circle cx="23" cy="19" r="3" fill="var(--color-line)" />
		<line x1="27" y1="27" x2="36" y2="36" stroke="var(--color-line)" stroke-width="5" stroke-linecap="round" />
	{:else}
		<circle cx="20" cy="20" r="16" fill="var(--color-sun)" stroke="var(--color-line)" stroke-width="3" />
		<circle cx="14" cy="17" r="2" fill="var(--color-line)" />
		<circle cx="26" cy="17" r="2" fill="var(--color-line)" />
		<path d="M13 24 Q20 31 27 24" fill="none" stroke="var(--color-line)" stroke-width="3" stroke-linecap="round" />
	{/if}
</svg>
