<script lang="ts">
	import { onDestroy, type Snippet } from 'svelte';
	import type { Cue } from '#lib/api.ts';
	import PgsCaption from '#lib/components/PgsCaption.svelte';
	import { plain } from '#lib/editor.svelte.ts';

	// 30 seconds of the real video with the subtitle drawn on it, and the other
	// subtitle on top (#125). The video is Plex's stream through Metadatarr: the
	// Plex token never reaches the browser. It loads when play() is called.
	let { itemKey, version = 0, reference, cues, pictures, showRef = true, film = $bindable(0), class: cls = '', children }: {
		itemKey: string;
		version?: number; // the media index, for an item Plex holds more than once
		reference: Cue[];
		cues: Cue[];
		pictures?: number; // the other subtitle's stream when it is made of pictures (#170)
		showRef?: boolean;
		film?: number; // the film's time now, ms
		class?: string;
		children?: Snippet; // over the picture until something plays
	} = $props();

	const LENGTH = 30_000;
	let video = $state<HTMLVideoElement>();
	let box = $state<HTMLElement>();
	let clip = $state.raw<{ from: number } | null>(null); // each play() outside of it makes a new one
	let loading = $state(false);
	let error = $state('');
	let picture = $state<'loading' | 'shown' | 'none'>('loading');
	let noPicture = $state('');
	let until = Infinity;
	let origin: number | null = null; // where the stream's own clock starts in the film

	/** Plays from a moment of the film, to an end when given. lead: how much comes before it when it is loaded. */
	export function play(at: number, end = Infinity, lead = 1000) {
		until = end;
		if (clip && !error && origin !== null && at >= clip.from && Math.min(end, at + 2000) <= clip.from + LENGTH) {
			video!.currentTime = (at - origin) / 1000;
			video!.play().catch(() => {});
		} else clip = { from: Math.max(0, Math.floor((at - lead) / 1000) * 1000) };
	}
	export const fullScreen = () => box?.requestFullscreen();

	$effect(() => {
		if (!video || !clip) return;
		const v = video;
		const url = `/api/items/${itemKey}/clip/start.m3u8?at=${clip.from / 1000}&version=${version}`;
		error = '';
		loading = true;
		origin = null;
		film = clip.from;
		let gone = false;
		let hls: { destroy: () => void } | null = null;
		(async () => {
			const { default: Hls } = await import('hls.js');
			if (gone) return;
			if (Hls.isSupported()) {
				const h = new Hls();
				hls = h;
				h.on(Hls.Events.ERROR, (_e, d) => {
					if (d.fatal) error = d.type === Hls.ErrorTypes.NETWORK_ERROR ? 'Plex could not play this moment.' : 'Your browser could not play this video.';
				});
				h.loadSource(url);
				h.attachMedia(v);
			} else if (v.canPlayType('application/vnd.apple.mpegurl')) v.src = url;
			else error = 'This browser cannot play the video.';
		})();
		return () => {
			gone = true;
			hls?.destroy();
			v.removeAttribute('src');
		};
	});
	// Plex ends its side of the stream with the player (#148).
	onDestroy(() => {
		if (clip) fetch(`/api/items/${itemKey}/clip`, { method: 'DELETE', keepalive: true }).catch(() => {});
	});

	function tick() {
		if (!video || !clip || (video.currentTime === 0 && video.paused)) return;
		loading = false;
		const t = Math.round(video.currentTime * 1000);
		// The stream keeps the film's own clock, or starts at 0.
		origin ??= Math.abs(t - clip.from) <= t ? 0 : clip.from;
		film = origin + t;
		if (film >= Math.min(until, clip.from + LENGTH) && !video.paused) {
			video.pause();
			until = Infinity;
		}
	}
	const at = (list: Cue[]) => list.find((c) => c.start <= film && film < c.end);
	const line = $derived(at(cues));
	const refLine = $derived(showRef ? at(reference) : undefined);
	const words = 'pointer-events-none absolute inset-x-4 text-center font-semibold whitespace-pre-line [text-shadow:0_0_4px_#000,0_0_2px_#000]';
</script>

<div bind:this={box} class="relative grid place-items-center overflow-hidden bg-black text-white {cls}">
	<!-- svelte-ignore a11y_media_has_caption: both subtitles are drawn below -->
	<video bind:this={video} class="block aspect-video max-h-full w-full" controls={!!clip && !loading} autoplay playsinline ontimeupdate={tick}></video>
	{#if refLine && pictures}
		<div class="pointer-events-none absolute inset-x-4 top-3 text-center">
			{#key refLine.start}<PgsCaption overlay {itemKey} stream={pictures} at={Math.round((refLine.start + refLine.end) / 2)} fallback={plain(refLine.text)} onstate={(s, why) => { picture = s; if (why) noPicture = why; }} />{/key}
			{#if picture !== 'shown'}<span class="rounded bg-black/60 px-2 py-0.5 text-sm">{picture === 'loading' ? 'Cutting the picture out of the file…' : noPicture || plain(refLine.text)}</span>{/if}
		</div>
	{:else if refLine}<p class="{words} top-3 text-[#9ecbff]">{plain(refLine.text)}</p>{/if}
	{#if line}<p class="{words} text-lg {clip && !loading ? 'bottom-14' : 'bottom-5'}">{plain(line.text)}</p>{/if}
	{#if error}
		<div class="absolute inset-0 grid place-content-center justify-items-center gap-3 bg-black/70 p-4 text-center" role="alert"><p>{error}</p>
			<button type="button" class="btn" onclick={() => (clip = { from: clip!.from })}>Try again</button></div>
	{:else if loading}<p class="absolute" role="status">Plex is getting this moment ready…</p>
	{:else if !clip}<div class="absolute">{@render children?.()}</div>{/if}
</div>
