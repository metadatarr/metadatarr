<script lang="ts">
	import type { Snippet } from 'svelte';
	import { page } from '$app/state';
	import type { Setting } from '#lib/api.ts';
	import { settings } from '#lib/settings.svelte.ts';

	// One setting: what it does on the left, its control on the right. A change
	// is saved as it is made, and the row says so.
	type Save = (changes: Record<string, string | null>) => Promise<void>;
	let { id, label, st, onsaved, help, children }: {
		id?: string; // where "Find a setting…" goes; the setting's key by default
		label: string;
		st?: Setting;
		onsaved?: () => void;
		help?: Snippet;
		children: Snippet<[Save, boolean]>; // save, and whether it can't be changed now
	} = $props();

	const row = $derived(id ?? st?.key);
	const here = $derived(!!row && page.url.hash === `#${row}`);
	let el = $state<HTMLElement>();
	$effect(() => {
		if (here) el?.scrollIntoView({ block: 'center' });
	});

	let phase = $state<'' | 'saving' | 'saved' | 'failed'>('');
	let error = $state('');
	let last: Record<string, string | null> = {};
	const save: Save = async (changes) => {
		last = changes;
		phase = 'saving';
		try {
			await settings.save(changes);
			phase = 'saved';
			onsaved?.();
		} catch (e) {
			error = (e as Error).message;
			phase = 'failed';
		}
	};
</script>

<div bind:this={el} id={row} class="flex flex-wrap items-center gap-x-6 gap-y-2 px-4 py-3 {here ? 'bg-select' : ''}">
	<div class="min-w-0 flex-1 basis-60"><b class="font-semibold">{label}</b>
		{#if help}<p class="text-sm text-muted">{@render help()}</p>{/if}
		{#if st?.read_only}<p class="text-sm text-muted [overflow-wrap:anywhere]">Set by {st.env ?? 'the server'}, so it cannot be changed here.</p>{/if}
		{#if phase === 'failed'}<p class="text-sm text-danger" role="alert">Not saved: {error}. <button type="button" class="underline underline-offset-2" onclick={() => save(last)}>Try again</button></p>{/if}
	</div>
	<div class="flex flex-wrap items-center gap-2">
		<span class="text-sm text-muted empty:hidden" role="status">{phase === 'saving' ? 'Saving…' : phase === 'saved' ? 'Saved' : ''}</span>
		{@render children(save, !!st?.read_only || phase === 'saving')}
	</div>
</div>
