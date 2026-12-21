<script lang="ts">
	import { page } from '$app/state';

	// The two lists under Library, until they become views of one list (#257, step 2).
	const views = [
		{ href: '/subtitles', label: 'Subtitles' },
		{ href: '/logos', label: 'Missing logos' }
	];
</script>

<nav aria-label="Views" class="mb-4 flex gap-5 border-b border-line">
	{#each views as v (v.href)}
		{@const on = page.url.pathname === v.href}
		<a href={v.href} aria-current={on ? 'page' : undefined}
			class="-mb-px border-b-2 pt-0 pb-2.5 {on ? 'border-accent font-semibold' : 'border-transparent text-muted hover:text-ink'}">{v.label}</a>
	{/each}
</nav>
