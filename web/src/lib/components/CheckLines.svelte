<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, type AIStatus, type ApiError, type SubtitleState } from '#lib/api.ts';
	import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import type { Wanted } from '#lib/subtitles.ts';

	// "Check the lines with AI" (#157): a score for the subtitle Plex has. Nothing is written to Plex.
	let { items, onclose }: { items: Wanted[]; onclose: () => void } = $props();

	loadChecksMin();
	const can: SubtitleState[] = ['synced', 'desync', 'unchecked', 'error', 'ready', 'in_progress'];
	const able = $derived(items.filter((x) => can.includes(x.state)));
	let ready = $state<boolean | null>(null);
	api<AIStatus>('GET', '/api/ai/status').then((s) => (ready = s.configured && !!s.models?.subtitle)).catch(() => (ready = false));
	let busy = $state(false);
	let error = $state('');
	async function start() {
		busy = true;
		error = '';
		try {
			await api('POST', '/api/subtitles/check', { keys: able.map((x) => x.rating_key) });
			goto('/jobs/check');
		} catch (e) {
			if ((e as ApiError).status === 409 && (e as Error).message.includes('already running')) goto('/jobs/check');
			else error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
</script>

<Dialog title="Check the lines with AI" {onclose}>
	<p>AI reads about 30 lines beside the subtitle in another language, and gives a score: is it the right film, is it on time, does it say the same thing?</p>
	<p class="mt-2">{items.length === 1 ? 'It shows' : 'They show'} as “Score under {checksMin.value}” when some lines may be wrong. Nothing is written to Plex.</p>
	<p class="mt-2 text-muted">Usually well under $0.01 each.{items.length > able.length ? ` ${items.length - able.length} of ${items.length} are left out: no subtitle in your language, or nothing to compare it with.` : ''}</p>
	{#if ready === false}<p class="mt-3 text-warn">AI is not set up for subtitles. <a href="/settings/ai" class="underline underline-offset-2">Open Settings</a></p>{/if}
	{#if error}<p class="mt-3 text-danger" role="alert">{error}</p>{/if}
	{#snippet foot()}
		<button type="button" class="btn" onclick={onclose}>Cancel</button>
		<button type="button" class="btn btn-main" disabled={busy || !ready || !able.length} onclick={start}>{busy ? 'Starting…' : items.length === 1 ? 'Check it' : `Check ${able.length}`}</button>
	{/snippet}
</Dialog>
