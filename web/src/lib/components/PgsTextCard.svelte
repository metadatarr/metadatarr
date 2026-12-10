<script lang="ts">
	import { onDestroy } from 'svelte';
	import { api, usd, type PGSText, type SubtitleStream } from '#lib/api.ts';
	import { langName } from '#lib/flags.ts';

	// Storyboard 02a (#104): a PGS reference gives timing only; this offers to
	// read its text with AI, with the cost first, then follows the reading.
	let {
		base,
		lang,
		stream,
		onready
	}: {
		base: string; // /api/items/{key}/subtitles
		lang: string; // the target language
		stream: SubtitleStream;
		onready: () => void; // the text is read: reload the item's tracks
	} = $props();

	let pgs = $state<PGSText | null>(null);
	let error = $state<string | null>(null);
	let busy = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;
	onDestroy(() => clearTimeout(timer));

	async function load() {
		clearTimeout(timer);
		try {
			pgs = await api<PGSText>('GET', `${base}/pgs/${stream.id}`);
			if (pgs.state === 'reading') timer = setTimeout(load, 1500);
			if (pgs.state === 'ready') onready();
		} catch (e) {
			error = (e as Error).message;
		}
	}
	$effect(() => {
		if (stream.id) load();
	});

	async function read() {
		busy = true;
		error = null;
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

<section class="mt-3 card-sticker p-4" aria-label="Read the text of the PGS subtitle">
	<div class="grid gap-4 md:grid-cols-[minmax(0,1fr)_16rem] md:items-center">
		<div>
			<h2 class="text-lg font-semibold">✦ Read its text with AI</h2>
			<p class="mt-1 text-sm">
				Metadatarr cuts each caption picture out of the file and a vision model reads it. The {langName(stream.language)} text then
				becomes a normal reference: you can <b>translate it into {langName(lang)}</b> and run the <b>AI match check</b> on downloads.
			</p>
			<p class="mt-1 text-xs text-muted">Only the caption pictures are sent to OpenRouter. Read once, kept with the file: a second translation costs nothing more to read.</p>
		</div>
		<div class="text-sm md:border-l-2 md:border-dashed md:border-line/30 md:pl-4">
			{#if pgs?.state === 'reading' && p}
				<p class="font-medium">{p.stage === 'pictures' ? 'Cutting the pictures out of the file…' : `Reading ${p.done} / ${p.total} captions…`}</p>
				<div class="mt-2 h-2 overflow-hidden rounded-full border-2 border-line bg-card" role="progressbar" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100}>
					<div class="h-full bg-sun" style="width:{p.stage === 'pictures' ? 5 : pct}%"></div>
				</div>
				<p class="mt-1 text-xs text-muted">You can leave this page: it keeps going.</p>
			{:else if pgs?.estimate}
				<dl class="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
					<dt class="text-muted">Captions</dt><dd class="text-right font-semibold">{pgs.estimate.captions.toLocaleString()}</dd>
					<dt class="text-muted">Model</dt><dd class="truncate text-right" title={pgs.estimate.model}>{pgs.estimate.model.split('/').pop()}</dd>
					<dt class="text-muted">Cost</dt><dd class="text-right font-semibold">about {usd(pgs.estimate.cost)}</dd>
				</dl>
				{#if pgs.state === 'failed' && p?.error}<p class="mt-2 text-xs text-danger">{p.error}</p>{/if}
				<button type="button" class="mt-3 w-full btn-sticker px-3 py-2" disabled={busy} onclick={read}>
					{pgs.state === 'failed' ? 'Try again' : 'Read the text'} · {usd(pgs.estimate.cost)}
				</button>
			{:else if pgs?.ai_error}
				<p class="text-sm text-danger">{pgs.ai_error}</p>
				<a href="/settings" class="text-xs underline">Settings → AI</a>
			{:else if !error}
				<p class="text-muted">Counting the captions…</p>
			{/if}
			{#if error}<p class="mt-2 text-xs text-danger">{error}</p>{/if}
		</div>
	</div>
</section>
