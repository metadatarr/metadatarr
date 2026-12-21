<script lang="ts">
	import JobCheck from '#lib/components/JobCheck.svelte';
	import JobFind from '#lib/components/JobFind.svelte';
	import JobGroup from '#lib/components/JobGroup.svelte';
	import JobTranslation from '#lib/components/JobTranslation.svelte';

	// A job, beside the list or on its page. view: "12" (a translation), "batch/…"
	// (several, or their plan), "check" (the AI check), "find" (the search).
	let { view, full = false, onchanged = () => {}, ongone = () => {} }: {
		view: string;
		full?: boolean; // its own page: every request too
		onchanged?: () => void;
		ongone?: () => void; // it was removed
	} = $props();
</script>

{#key view}
	<div class="flex flex-col gap-4 {full ? '' : 'p-4'}">
		{#if view === 'check'}<JobCheck {ongone} />
		{:else if view === 'find'}<JobFind {ongone} />
		{:else if view.startsWith('batch/')}<JobGroup batch={view.slice(6)} {ongone} />
		{:else}<JobTranslation id={view} {full} {onchanged} />{/if}
	</div>
{/key}
