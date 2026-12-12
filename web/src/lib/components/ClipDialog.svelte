<script lang="ts">
	import { onDestroy } from 'svelte';
	import type { Cue } from '#lib/api.ts';

	// "▶ Watch this moment" (#125, storyboard 03e): 30 seconds of the real video,
	// the reference line on top and the draft's line at the bottom, as in the iOS
	// app. The video is Plex's HLS stream through Metadatarr (the Plex token never
	// reaches the browser), played natively or with hls.js. Nudging shifts the
	// draft's lines in this stretch; nothing goes to Plex from here.
	let {
		itemKey,
		version = 0,
		at,
		reference,
		cues,
		refLabel,
		label,
		onnudge,
		onclose
	}: {
		itemKey: string;
		version?: number; // the media index, for an item Plex holds more than once
		at: number; // ms: the moment to show
		reference: Cue[];
		cues: Cue[];
		refLabel: string;
		label: string;
		onnudge?: (from: number, to: number, ms: number) => void; // none: an AI translation keeps the reference's timing
		onclose: () => void;
	} = $props();

	const length = 30_000;
	// svelte-ignore state_referenced_locally
	const from = Math.max(0, Math.floor((at - 5_000) / 1000) * 1000);
	const to = from + length;

	let dialog = $state<HTMLDialogElement>();
	let video = $state<HTMLVideoElement>();
	let error = $state<string | null>(null);
	let loading = $state(true);
	let film = $state(from); // the film's time now, ms
	let showRef = $state(true);
	let hls: { destroy: () => void } | null = null;

	$effect(() => dialog?.showModal());
	$effect(() => {
		if (!video) return;
		const v = video;
		const url = `/api/items/${itemKey}/clip/start.m3u8?at=${from / 1000}&version=${version}`;
		(async () => {
			const { default: Hls } = await import('hls.js');
			if (Hls.isSupported()) {
				const h = new Hls();
				hls = h;
				h.on(Hls.Events.ERROR, (_e, d) => {
					if (d.fatal) error = d.type === Hls.ErrorTypes.NETWORK_ERROR ? 'Plex could not stream this video (is the server reachable, and can it transcode?)' : `The video stopped: ${d.details}`;
				});
				h.loadSource(url);
				h.attachMedia(v);
			} else if (v.canPlayType('application/vnd.apple.mpegurl')) {
				v.src = url;
			} else {
				error = "This browser can't play the video stream.";
			}
		})();
	});
	onDestroy(() => hls?.destroy());

	// Plex's stream from an offset may keep the film's own timestamps or start at 0.
	function tick() {
		if (!video) return;
		loading = false;
		const raw = Math.round(video.currentTime * 1000);
		film = raw >= from - 30_000 ? raw : from + raw;
		if (film >= to && !video.paused) video.pause();
	}
	const plain = (s: string) => s.replace(/<[^>]+>/g, '');
	const lineAt = (list: Cue[]) => list.find((c) => c.start <= film && film < c.end);
	const refLine = $derived(lineAt(reference));
	const line = $derived(lineAt(cues));
	// The draft's lines in this stretch, for the nudge.
	const stretch = $derived.by(() => {
		const idx = cues.flatMap((c, i) => (c.end >= from && c.start <= to ? [i] : []));
		return idx.length ? [idx[0], idx.at(-1)!] : null;
	});
	function clock(ms: number) {
		const s = Math.floor(ms / 1000);
		const h = Math.floor(s / 3600);
		const mm = String(Math.floor(s / 60) % 60).padStart(h ? 2 : 1, '0');
		return `${h ? h + ':' : ''}${mm}:${String(s % 60).padStart(2, '0')}.${Math.floor((ms % 1000) / 100)}`;
	}
	function close() {
		hls?.destroy();
		hls = null;
		dialog?.close();
	}
</script>

<dialog bind:this={dialog} onclose={onclose} class="m-auto w-[min(56rem,96vw)] card-sticker p-4 text-ink backdrop:bg-night/70" aria-labelledby="clip-title">
	<div class="flex items-start justify-between gap-3">
		<div>
			<h2 id="clip-title" class="text-xl font-semibold">Watch {clock(from).replace(/\.\d$/, '')} – {clock(to).replace(/\.\d$/, '')}</h2>
			<p class="text-xs text-muted">streamed through Metadatarr from Plex</p>
		</div>
		<button type="button" class="btn-sticker bg-card px-2 py-0.5 text-ink" aria-label="Close" onclick={close}>✕</button>
	</div>
	<div class="relative mt-3 overflow-hidden rounded-xl border-2 border-line bg-night">
		<!-- svelte-ignore a11y_media_has_caption: the captions are the two subtitles drawn below -->
		<video bind:this={video} class="block aspect-video w-full" controls autoplay playsinline ontimeupdate={tick}></video>
		{#if showRef && refLine}
			<p class="pointer-events-none absolute inset-x-4 top-3 text-center text-lg font-semibold whitespace-pre-line text-sky [text-shadow:0_0_4px_#000,0_0_2px_#000]">{plain(refLine.text)}</p>
		{/if}
		{#if line}
			<p class="pointer-events-none absolute inset-x-4 bottom-14 text-center text-lg font-semibold whitespace-pre-line text-white [text-shadow:0_0_4px_#000,0_0_2px_#000]">{plain(line.text)}</p>
		{/if}
		{#if loading && !error}<p class="absolute inset-0 grid place-items-center text-sm text-white">Plex is preparing the clip…</p>{/if}
	</div>
	{#if error}<p class="mt-2 text-sm text-danger" role="alert">{error}</p>{/if}
	<div class="mt-3 flex flex-wrap items-center gap-2 text-sm">
		<span class="font-mono">{clock(film)}</span>
		<label class="flex items-center gap-1"><input type="checkbox" bind:checked={showRef} /> {refLabel} on top</label>
		<span class="flex-1"></span>
		{#if stretch && onnudge}
			<button type="button" class="btn-sticker bg-card px-2 py-0.5 text-ink" onclick={() => onnudge!(stretch![0], stretch![1], -500)}
				title="Moves the {label} lines of these 30 seconds half a second earlier (undo with Ctrl+Z)">{label} −0.5 s</button>
			<button type="button" class="btn-sticker bg-card px-2 py-0.5 text-ink" onclick={() => onnudge!(stretch![0], stretch![1], 500)}
				title="Moves the {label} lines of these 30 seconds half a second later (undo with Ctrl+Z)">{label} +0.5 s</button>
		{/if}
	</div>
	<p class="mt-2 text-xs text-muted">{refLabel} in blue at the top, the draft's {label} at the bottom.{onnudge ? ' Nudging moves this stretch in the draft; nothing' : ' Nothing'} goes to Plex from here.</p>
</dialog>
