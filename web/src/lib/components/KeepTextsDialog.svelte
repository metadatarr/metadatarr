<script lang="ts">
	import { api } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';

	// "Keep these texts as they are…" (#285): asks first. Nothing is written to Plex.
	let { keys, count, lang, ondone, onclose }: {
		keys: string[];
		count: number;
		lang: string;
		ondone: (rows: { rating_key: string; field: string }[]) => void;
		onclose: () => void;
	} = $props();

	let busy = $state(false);
	let error = $state('');
	const plural = (n: number) => `${n} text${n === 1 ? '' : 's'}`;

	async function keep() {
		busy = true;
		error = '';
		try {
			ondone((await api<{ rows: { rating_key: string; field: string }[] }>('POST', '/api/kept', { keys })).rows);
			onclose();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
</script>

<Dialog title="Keep {plural(count)} as {count === 1 ? 'it is' : 'they are'}?" {onclose}>
	<ul class="list-disc space-y-1 pl-5">
		<li>{count === 1 ? 'It leaves' : 'They leave'} “Text not in {lang}” and no longer {count === 1 ? 'lowers' : 'lower'} the health.</li>
		<li>A text that changes in Plex later is checked again.</li>
		<li>Nothing is written to Plex.</li>
	</ul>
	<p class="mt-3 text-muted">To undo it later, filter the Library on “Text kept by you”.</p>
	{#if error}<p class="mt-3 text-danger" role="alert">{error}</p>{/if}
	{#snippet foot()}
		<button type="button" class="btn" onclick={onclose}>Cancel</button>
		<button type="button" class="btn btn-main" disabled={busy} onclick={keep}>{busy ? 'Saving…' : `Keep ${plural(count)}`}</button>
	{/snippet}
</Dialog>
