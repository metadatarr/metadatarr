<script lang="ts">
	import { api, ApiError, usd, type AILogo, type ItemDetail } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import { langName } from '#lib/flags.ts';
	import { langText, sizeOf, sourceName, type Choice } from '#lib/item.ts';

	// A logo made by AI: sharper, in the library's language, or designed from
	// the poster. It is only kept here; the next screen compares it.
	type LogoMode = AILogo['mode'];
	let { item, mode, choices, start, cost, onmade, onclose }: {
		item: ItemDetail;
		mode: LogoMode;
		choices: Choice[]; // the logos it can start from
		start?: string; // the id of the one to propose
		cost?: number;
		onmade: (logo: AILogo, from: Record<string, string>) => void;
		onclose: () => void;
	} = $props();

	const lang = $derived(item.target_language ? langName(item.target_language) : 'your language');
	const names = $derived({ upscale: 'Make a logo sharper', translate: `Put a logo in ${lang}`, poster: 'Design a new logo' });
	// svelte-ignore state_referenced_locally
	let picked = $state(choices.find((c) => c.id === start)?.id ?? choices[0]?.id ?? '');
	// svelte-ignore state_referenced_locally
	let text = $state(item.tmdb?.target?.title || item.title);
	let busy = $state(false);
	let error = $state('');
	let refused = $state(''); // what the model returned, when it was not kept
	const from = $derived<Record<string, string> | undefined>(
		mode === 'poster' ? (item.has_poster ? { source: 'plex' } : { source: 'tmdb', file_path: item.tmdb?.images.poster[0]?.file_path ?? '' }) : choices.find((c) => c.id === picked)?.from
	);

	async function make() {
		if (!from) return;
		busy = true;
		error = refused = '';
		const body = { mode, ...from, ...(mode === 'upscale' ? {} : { text: text.trim() }) };
		try {
			onmade(await api<AILogo>('POST', `/api/items/${item.rating_key}/ai/logo`, body), body);
		} catch (e) {
			error = (e as Error).message;
			const p = e instanceof ApiError ? e.body.preview : undefined;
			if (typeof p === 'string' && p.startsWith('data:image/png;base64,')) refused = p;
		} finally {
			busy = false;
		}
	}
</script>

<Dialog title={names[mode]} width="md:w-[40rem]" {onclose}>
	{#if mode !== 'poster'}
		<p class="mb-2">{mode === 'upscale' ? 'Which one is too small?' : 'Whose style do you want to keep?'}</p>
		<ul class="grid grid-cols-2 gap-2 sm:grid-cols-3">
			{#each choices as c (c.id)}
				<li><label class="block cursor-pointer rounded-lg border p-1.5 has-focus-visible:outline-2 has-focus-visible:outline-accent {picked === c.id ? 'border-accent bg-select' : 'border-line'}">
					<input type="radio" name="from" class="sr-only" value={c.id} bind:group={picked} disabled={busy} />
					<span class="block h-20 rounded bg-night p-2"><img src={c.thumb} alt="" loading="lazy" class="size-full object-contain" /></span>
					<span class="mt-1 block text-xs text-muted">{c.id === 'now' ? 'In Plex now' : `${langText(c.lang)} · ${sourceName[c.source]}`}<br />{sizeOf(c)}</span>
				</label></li>
			{/each}
		</ul>
	{:else}<p>It draws the title in the style of the poster.</p>{/if}
	{#if mode !== 'upscale'}
		<label class="mt-4 block" for="logo-text">The words on the logo</label>
		<input id="logo-text" class="field mt-1 w-full" maxlength="80" bind:value={text} disabled={busy} />
	{/if}
	{#if error}<p class="mt-3 text-danger" role="alert">{error}</p>{/if}
	{#if refused}<figure class="mt-2"><img src={refused} alt="What the AI returned" class="max-h-40 max-w-full rounded border border-line" /><figcaption class="text-xs text-muted">What the AI returned. It was not kept.</figcaption></figure>{/if}
	{#if busy}<p class="mt-3 text-muted" role="status">Drawing it. This can take a minute.</p>{/if}
	{#snippet foot()}
		<button type="button" class="btn" onclick={onclose}>Cancel</button>
		<button type="button" class="btn btn-main" disabled={busy || !from || (mode !== 'upscale' && !text.trim())} onclick={make}>{busy ? 'Drawing…' : `Make it, ${cost ? `about ${usd(cost)}` : 'a few cents'}`}</button>
	{/snippet}
</Dialog>
