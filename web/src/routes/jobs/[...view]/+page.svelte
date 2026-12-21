<script lang="ts">
	import { page } from '$app/state';
	import JobView from '#lib/components/JobView.svelte';
	import Screen from '#lib/components/Screen.svelte';
	import { replace } from '#lib/nav.svelte.ts';

	// A job on its own page: what the list shows beside it, and every request.
	const view = $derived(page.params.view ?? '');
	const title = $derived(view === 'find' ? 'Find subtitles' : view === 'check' ? 'AI check' : view.startsWith('batch/') ? 'AI translations' : `Job ${view}`);
</script>

<svelte:head><title>{title} · Metadatarr</title></svelte:head>

<Screen {title} back={{ href: '/jobs', label: 'Jobs' }}>
	<JobView {view} full ongone={() => replace('/jobs')} />
</Screen>
