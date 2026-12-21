<script lang="ts">
	import { page } from '$app/state';
	import SubtitleEditor from '#lib/components/SubtitleEditor.svelte';

	const { key = '', lang = '' } = $derived(page.params);
	const draft = $derived(page.url.searchParams.get('draft') ?? '');
</script>

{#if draft}{#key `${key} ${draft}`}<SubtitleEditor itemKey={key} {lang} {draft} />{/key}{/if}
