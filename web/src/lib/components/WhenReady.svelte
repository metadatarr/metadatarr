<script module lang="ts">
	const KEY = 'metadatarr.whenReady';
	/** The last choice; checking first until the user chose. */
	export function lastChoice(): boolean {
		try {
			return localStorage.getItem(KEY) !== 'write';
		} catch {
			return true;
		}
	}
</script>

<script lang="ts">
	import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';

	// What happens to a new subtitle: the user checks it, or it goes to Plex when its score is good.
	let { review = $bindable(), many, scored = true, disabled = false }: {
		review: boolean; // every one waits in Review
		many: boolean;
		scored?: boolean; // AI can score it: needed to write it alone
		disabled?: boolean;
	} = $props();

	loadChecksMin();
	const name = $props.id();
	function pick(v: boolean) {
		review = v;
		try {
			localStorage.setItem(KEY, v ? 'check' : 'write');
		} catch {
			// storage unavailable: asked again next time
		}
	}
</script>

<fieldset class="mt-4" {disabled}>
	<legend class="font-semibold">When {many ? 'they are' : 'it is'} ready</legend>
	<label class="mt-1 flex min-h-10 items-center gap-3 max-md:min-h-11"><input type="radio" {name} class="size-4 shrink-0" checked={review || !scored} onchange={() => pick(true)} />Let me check {many ? 'them before they go' : 'it before it goes'} to Plex</label>
	<label class="flex min-h-10 items-center gap-3 max-md:min-h-11 {scored ? '' : 'text-muted'}"><input type="radio" {name} class="size-4 shrink-0" disabled={!scored} checked={!review && scored} onchange={() => pick(false)} />
		{many ? 'Write good ones to Plex for me' : 'Write it to Plex for me if it is good'} (score of {checksMin.value} or more)</label>
	{#if !scored}<p class="pl-7 text-sm text-muted">AI gives the score: <a href="/settings/ai" class="text-link underline underline-offset-2">set it up in Settings</a> first.</p>
	{:else if !review}<p class="pl-7 text-sm text-muted">{many ? 'The others wait in Review.' : 'If not, it waits in Review.'} You can delete it from Plex later.</p>{/if}
</fieldset>
