<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, type ListItem } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import { lacksText } from '#lib/library.ts';

	// AI drafts of one text field for several items. Each costs a request, and
	// is checked on the review page before it goes to Plex.
	let { items, onclose }: { items: ListItem[]; onclose: () => void } = $props();

	const fields = [
		{ value: 'summary', label: 'Summary', can: (it: ListItem) => it.type !== 'season' },
		{ value: 'title', label: 'Title', can: (it: ListItem) => it.type !== 'season' },
		{ value: 'tagline', label: 'Tagline', can: (it: ListItem) => it.type === 'movie' }
	];
	const choices = $derived(fields.map((f) => {
		const all = items.filter(f.can);
		return { ...f, all, lacking: all.filter((it) => lacksText(it, f.value)) };
	}));
	// svelte-ignore state_referenced_locally
	let field = $state((choices.find((c) => c.lacking.length) ?? choices[0]).value);
	let every = $state(false);
	const chosen = $derived(choices.find((c) => c.value === field)!);
	const some = $derived(every || !chosen.lacking.length ? chosen.all : chosen.lacking);
	const extra = $derived(chosen.all.length - chosen.lacking.length);
	let busy = $state(false);
	let error = $state('');

	async function start() {
		busy = true;
		error = '';
		try {
			await api('POST', '/api/bulk', { action: 'ai_text', field, keys: some.map((it) => it.rating_key) });
			goto('/review/batch');
		} catch (e) {
			error = (e as Error).message;
			busy = false;
		}
	}
</script>

<Dialog title="Write texts with AI" {onclose}>
	<fieldset>
		<legend class="text-muted">Which text?</legend>
		{#each choices as c (c.value)}
			<label class="mt-1 flex min-h-9 items-center gap-2.5 max-md:min-h-11 {c.all.length ? '' : 'opacity-50'}">
				<input type="radio" name="ai-field" value={c.value} bind:group={field} disabled={!c.all.length} />
				<span class="flex-1">{c.label}</span>
				<span class="text-xs text-muted">{c.all.length ? `${c.lacking.length} empty or not in your language` : 'none here has one'}</span>
			</label>
		{/each}
	</fieldset>
	{#if chosen.lacking.length && extra}
		<label class="mt-3 flex min-h-9 items-center gap-2.5 border-t border-line pt-3"><input type="checkbox" bind:checked={every} />Also rewrite the {extra} that already {extra === 1 ? 'has' : 'have'} one</label>
	{/if}
	<p class="mt-3 rounded-lg bg-subtle px-3 py-2">{some.length} request{some.length === 1 ? '' : 's'} to your AI model, paid with your OpenRouter credit. You check every text before it goes to Plex.</p>
	{#if error}<p class="mt-3 text-danger" role="alert">{error}</p>{/if}
	{#snippet foot()}
		<button type="button" class="btn btn-main" disabled={busy || !some.length} onclick={start}>{busy ? 'Starting…' : `Write ${some.length}`}</button>
	{/snippet}
</Dialog>
