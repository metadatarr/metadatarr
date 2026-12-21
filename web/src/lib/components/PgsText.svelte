<script lang="ts">
	import { onDestroy } from 'svelte';
	import { api, usd, type PGSText, type SubtitleStream } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import { langName } from '#lib/flags.ts';
	import { modelShort } from '#lib/presets.ts';

	// "Read with AI…" (#104): the text of picture subtitles, the price first.
	let { base, lang, stream, href, onclose }: {
		base: string; // /api/items/{key}/subtitles
		lang: string;
		stream: SubtitleStream;
		href: string; // the page of its text
		onclose: () => void;
	} = $props();

	let pgs = $state<PGSText | null>(null);
	let error = $state('');
	let busy = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;
	onDestroy(() => clearTimeout(timer));

	async function load() {
		clearTimeout(timer);
		try {
			pgs = await api<PGSText>('GET', `${base}/pgs/${stream.id}`);
			if (pgs.state === 'reading') timer = setTimeout(load, 1500);
		} catch (e) {
			error = (e as Error).message;
		}
	}
	$effect(() => {
		if (stream.id) load();
	});

	async function read() {
		busy = true;
		error = '';
		try {
			await api('POST', `${base}/pgs/${stream.id}`, pgs?.state === 'failed' ? { again: true } : {});
			await load();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
	const p = $derived(pgs?.progress);
	const pct = $derived(p && p.total ? Math.round((p.done * 100) / p.total) : 0);
</script>

<Dialog title="Read the {langName(stream.language)} picture subtitles" {onclose}>
	{#if pgs?.state === 'ready'}
		<p>The text is ready. It can now be translated to {langName(lang)} and compared with other subtitles.</p>
	{:else}
		<p>These subtitles are pictures inside the video. AI reads their text, so it can be translated to {langName(lang)} and compared with other subtitles.</p>
		{#if pgs?.state === 'reading' && p}
			<p class="mt-4 font-semibold" role="status">{p.stage === 'pictures' ? 'Taking the pictures out of the file…' : `Reading, ${p.done} of ${p.total}`}</p>
			<div class="mt-2 h-1.5 overflow-hidden rounded-full bg-subtle"><div class="h-full bg-run transition-[width]" style="width: {p.stage === 'pictures' ? 5 : pct}%"></div></div>
			<p class="mt-2 text-sm text-muted">You can leave this page.</p>
		{:else if pgs?.estimate}
			<p class="mt-2 text-muted">{pgs.estimate.captions.toLocaleString()} pictures are sent to {modelShort(pgs.estimate.model)}, for about {usd(pgs.estimate.cost)}. They are read once and kept. Nothing goes to Plex.</p>
			{#if pgs.state === 'failed' && p?.error}<p class="mt-3 text-danger">It stopped: {p.error}</p>{/if}
		{:else if pgs?.ai_error}<p class="mt-3 text-warn">{pgs.ai_error}. <a href="/settings/ai" class="underline underline-offset-2">Open Settings</a></p>
		{:else if !error}<p class="mt-3 text-muted" role="status">Counting the pictures…</p>{/if}
	{/if}
	{#if error}<p class="mt-3 text-danger" role="alert">{error}</p>{/if}
	{#snippet foot()}
		<button type="button" class="btn" onclick={onclose}>{pgs?.state === 'reading' || pgs?.state === 'ready' ? 'Close' : 'Cancel'}</button>
		{#if pgs?.state === 'ready'}<a {href} class="btn btn-main">See the text</a>
		{:else if pgs?.estimate && pgs.state !== 'reading'}<button type="button" class="btn btn-main" disabled={busy} onclick={read}>{pgs.state === 'failed' ? 'Try again' : 'Read them'}, about {usd(pgs.estimate.cost)}</button>{/if}
	{/snippet}
</Dialog>
