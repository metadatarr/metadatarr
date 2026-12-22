<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, usd, type AIStatus } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import { langName } from '#lib/flags.ts';

	// "Fix N texts…" (#285): where the texts may come from. TMDB first, AI for
	// those it does not have. Each is checked on the review page before Plex.
	let { keys, onclose }: { keys: string[]; onclose: () => void } = $props();

	let plan = $state<{ texts: number; tmdb: number; lang: string } | null>(null);
	let status = $state<AIStatus | null>(null);
	let useTMDB = $state(true);
	let useAI = $state(true);
	let busy = $state(false);
	let error = $state('');

	async function load() {
		try {
			const [p, s] = await Promise.all([
				api<{ texts: number; tmdb: number; lang: string }>('POST', '/api/bulk/texts', { keys }),
				api<AIStatus>('GET', '/api/ai/status').catch(() => null)
			]);
			plan = p;
			status = s;
		} catch (e) {
			error = (e as Error).message;
		}
	}
	load();

	const lang = $derived(plan?.lang ? langName(plan.lang) : 'your language');
	const fromTMDB = $derived(plan && useTMDB ? plan.tmdb : 0);
	const forAI = $derived(plan ? plan.texts - fromTMDB : 0);
	const hasAI = $derived(!!status?.configured);
	const fromAI = $derived(hasAI && useAI ? forAI : 0);
	const total = $derived(fromTMDB + fromAI);
	const plural = (n: number) => `${n} text${n === 1 ? '' : 's'}`;
	const price = $derived.by(() => {
		const each = status?.costs?.translation ?? status?.costs?.web ?? status?.costs?.metadata;
		return each === undefined ? 'A fraction of a cent each' : `About ${usd(each * forAI)}`;
	});

	async function start() {
		busy = true;
		error = '';
		try {
			await api('POST', '/api/bulk', { action: 'fix_texts', keys, tmdb: fromTMDB > 0, ai: fromAI > 0 });
			goto('/review/batch');
		} catch (e) {
			error = (e as Error).message;
			busy = false;
		}
	}
</script>

<Dialog title={plan ? `Fix ${plural(plan.texts)} not in ${lang}` : 'Fix texts'} {onclose}>
	{#if plan}
		<p class="text-muted">Choose where the {lang} text may come from.</p>
		<label class="mt-2 flex min-h-11 items-start gap-2.5 py-1.5 {plan.tmdb ? '' : 'opacity-50'}">
			<input type="checkbox" class="mt-1 size-4" bind:checked={useTMDB} disabled={!plan.tmdb} />
			<span>TMDB, for {plan.tmdb} of them<span class="block text-sm text-muted">Free. TMDB's own {lang} texts.</span></span>
		</label>
		{#if hasAI}
			<label class="flex min-h-11 items-start gap-2.5 py-1.5 {forAI ? '' : 'opacity-50'}">
				<input type="checkbox" class="mt-1 size-4" bind:checked={useAI} disabled={!forAI} />
				<span>AI, for the {forAI} {useTMDB ? 'that TMDB does not have' : 'left'}<span class="block text-sm text-muted">{forAI ? `${price}, paid with your OpenRouter credit.` : 'Nothing is left for AI.'}</span></span>
			</label>
		{/if}
		<p class="mt-3 rounded-lg bg-subtle px-3 py-2">You check every text on the next page. Nothing is written to Plex before that.</p>
	{:else if !error}<p class="text-muted">Looking at the texts…</p>{/if}
	{#if error}<p class="mt-3 text-danger" role="alert">{error}</p>{/if}
	{#snippet foot()}
		<button type="button" class="btn" onclick={onclose}>Cancel</button>
		<button type="button" class="btn btn-main" disabled={busy || !total} onclick={start}>{busy ? 'Starting…' : `Prepare ${plural(total)}`}</button>
	{/snippet}
</Dialog>
