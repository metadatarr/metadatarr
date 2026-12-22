<script lang="ts">
	import { onDestroy, type Snippet } from 'svelte';
	import type { Cue } from '#lib/api.ts';
	import PgsCaption from '#lib/components/PgsCaption.svelte';
	import { plain } from '#lib/editor.svelte.ts';

	// The real video with the subtitle drawn on it, and the other subtitle on top
	// (#125). The video is Plex's stream through Metadatarr: the Plex token never
	// reaches the browser. It loads on the first play() or seek(), then goes
	// anywhere in the film (#292). The editor has the controls (#294).
	let { itemKey, version = 0, reference, cues, pictures, showRef = true, film, rate = 1, loop, playing = $bindable(false), ontime, onaudio, class: cls = '', children }: {
		itemKey: string;
		version?: number; // the media index, for an item Plex holds more than once
		reference: Cue[];
		cues: Cue[];
		pictures?: number; // the other subtitle's stream when it is made of pictures (#170)
		showRef?: boolean;
		film: number; // the playhead, ms: the words drawn
		rate?: number;
		loop?: { from: number; to: number } | null; // what plays again and again
		playing?: boolean;
		ontime: (ms: number) => void; // where the video is
		onaudio?: (at: number, data: Uint8Array) => void; // a stretch of sound as it loads (seconds)
		class?: string;
		children?: Snippet; // over the picture until something plays
	} = $props();

	const FAR = 1500; // ms: further from where it should be, the video was moved
	const STILL = 250; // ms: a finger that rests shows its picture
	let video = $state<HTMLVideoElement>();
	let box = $state<HTMLElement>();
	let load = $state.raw<{ from: number } | null>(null); // each new one asks Plex for a new stream
	let loading = $state(false);
	let error = $state('');
	let picture = $state<'loading' | 'shown' | 'none'>('loading');
	let noPicture = $state('');
	let target: number | null = null; // where it goes, until it is there
	let stretch: { from: number; to: number } | null = null; // what plays before it stops
	let wanted = false; // play once it can
	let scrubbing = false; // the finger still moves
	let rest: ReturnType<typeof setTimeout> | undefined;
	let lost = 0; // when the stream was last asked for again

	/** Plays from where it is, or from a moment of the film, to an end when given. */
	export function play(at?: number, end?: number) {
		stretch = end === undefined || at === undefined ? null : { from: at, to: end };
		wanted = true;
		if (at !== undefined) go(at);
		else if (!load || error) go(film);
		start(); // now, even with nothing loaded: Safari only lets a click start the sound
	}
	export function pause() {
		wanted = false;
		stretch = null;
		video?.pause();
	}
	/** Shows a moment of the film. What plays goes on from there. */
	export function seek(at: number) {
		stretch = null;
		go(at);
	}
	/** Follows a finger: the picture comes when it stops (Plex takes a moment). */
	export function scrub(at: number) {
		stretch = null;
		scrubbing = true;
		clearTimeout(rest);
		rest = setTimeout(() => go(at), STILL);
	}
	export const fullScreen = () => box?.requestFullscreen();

	function go(at: number) {
		clearTimeout(rest);
		scrubbing = false;
		target = Math.max(0, at);
		if (!load || error) load = { from: target };
		else if (video?.readyState) video.currentTime = target / 1000;
	}
	const start = () => video?.play().catch(() => {}); // refused: the play button is there

	$effect(() => {
		if (video) video.playbackRate = video.defaultPlaybackRate = rate;
	});
	$effect(() => {
		if (!video || !load) return;
		const v = video;
		const from = load.from / 1000;
		const url = `/api/items/${itemKey}/clip/start.m3u8?at=${Math.floor(from)}&version=${version}`;
		error = '';
		loading = true;
		let gone = false;
		let hls: { destroy: () => void } | null = null;
		(async () => {
			const { default: Hls } = await import('hls.js');
			if (gone) return;
			if (Hls.isSupported()) {
				const h = new Hls({ startPosition: from });
				h.config.fragLoadPolicy.default.errorRetry = { maxNumRetry: 2, retryDelayMs: 1000, maxRetryDelayMs: 2000 }; // then a new stream
				hls = h;
				h.on(Hls.Events.BUFFER_APPENDING, (_e, d) => {
					if (d.type === 'audio') onaudio?.(d.frag.start, d.data.slice());
				});
				h.on(Hls.Events.ERROR, (_e, d) => {
					if (!d.fatal || gone) return;
					// Plex ends a stream nobody read for a while: ask for it again, once.
					if (d.type === Hls.ErrorTypes.NETWORK_ERROR && !loading && Date.now() - lost > 30_000) {
						lost = Date.now();
						wanted = !v.paused;
						target = v.currentTime * 1000;
						load = { from: target };
					} else error = d.type === Hls.ErrorTypes.NETWORK_ERROR ? 'Plex could not play this moment.' : 'Your browser could not play this video.';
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
		clearTimeout(rest);
		if (load) fetch(`/api/items/${itemKey}/clip`, { method: 'DELETE', keepalive: true }).catch(() => {});
	});

	function tick() {
		if (!video?.readyState || video.seeking || scrubbing) return;
		const t = Math.round(video.currentTime * 1000);
		if (target !== null) {
			const there = Math.min(target, (video.duration || Infinity) * 1000);
			if (Math.abs(t - there) > FAR) {
				video.currentTime = there / 1000;
				return;
			}
			if (video.readyState < 2) return;
			target = null;
			loading = false;
			if (wanted) start();
			wanted = false;
		}
		if (loop && !video.paused && t >= loop.to && t < loop.to + FAR) return go(loop.from);
		ontime(t);
		if (stretch && t >= stretch.to && !video.paused) {
			video.pause();
			stretch = null;
		}
	}
	// The words change with the picture: timeupdate only comes 4 times a second.
	let frames = 0;
	function running() {
		tick();
		if (video && !video.paused) frames = requestAnimationFrame(running);
	}
	const at = (list: Cue[]) => list.find((c) => c.start <= film && film < c.end);
	const line = $derived(at(cues));
	const refLine = $derived(showRef ? at(reference) : undefined);
	const words = 'pointer-events-none absolute inset-x-4 text-center font-semibold whitespace-pre-line [text-shadow:0_0_4px_#000,0_0_2px_#000]';
</script>

<div bind:this={box} class="relative grid min-h-0 place-items-center overflow-hidden bg-black text-white {cls}">
	<!-- svelte-ignore a11y_media_has_caption: both subtitles are drawn below -->
	<video bind:this={video} class="block aspect-video h-full max-h-full w-full object-contain" playsinline ontimeupdate={tick} onseeked={tick} oncanplay={tick}
		onplay={() => (playing = true)} onpause={() => (playing = false)} onemptied={() => (playing = false)}
		onplaying={() => { cancelAnimationFrame(frames); running(); }}></video>
	{#if refLine && pictures}
		<div class="pointer-events-none absolute inset-x-4 top-3 text-center">
			{#key refLine.start}<PgsCaption overlay {itemKey} stream={pictures} at={Math.round((refLine.start + refLine.end) / 2)} fallback={plain(refLine.text)} onstate={(s, why) => { picture = s; if (why) noPicture = why; }} />{/key}
			{#if picture !== 'shown'}<span class="rounded bg-black/60 px-2 py-0.5 text-sm">{picture === 'loading' ? 'Cutting the picture out of the file…' : noPicture || plain(refLine.text)}</span>{/if}
		</div>
	{:else if refLine}<p class="{words} top-3 text-sm text-[#9ecbff] md:text-base">{plain(refLine.text)}</p>{/if}
	{#if line}<p class="{words} bottom-5 text-base md:text-lg">{plain(line.text)}</p>{/if}
	{#if error}
		<div class="absolute inset-0 grid place-content-center justify-items-center gap-3 bg-black/70 p-4 text-center" role="alert"><p>{error}</p>
			<button type="button" class="btn" onclick={() => play(film)}>Try again</button></div>
	{:else if loading}<p class="absolute" role="status">Plex is getting this moment ready…</p>
	{:else if !load}<div class="absolute">{@render children?.()}</div>{/if}
</div>
