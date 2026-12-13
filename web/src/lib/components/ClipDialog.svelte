<script module lang="ts">
	export type Moment = { at: number; label: string; note?: string };
</script>

<script lang="ts">
	import type { Cue } from '#lib/api.ts';
	import PgsCaption from '#lib/components/PgsCaption.svelte';

	// "▶ Watch this moment" (#125, storyboard 03e): 30 seconds of the real video,
	// the reference line on top and the draft's line at the bottom, as in the iOS
	// app. The video is Plex's HLS stream through Metadatarr (the Plex token never
	// reaches the browser), played natively or with hls.js. Nudging shifts the
	// draft's lines in this stretch; nothing goes to Plex from here.
	// "▶ Check on video…" (#168, storyboard 11a–11c) gives it a list of moments
	// (start, doubtful lines, middle, end) to walk through, each marked
	// "Looks right", then a summary that can mark the track validated.
	// A PGS reference (#170, storyboard 12a–12c) shows its caption picture on
	// top, cut out of the file, instead of "[image subtitle]".
	let {
		itemKey,
		version = 0,
		at = 0,
		moments,
		title,
		reference,
		cues,
		refLabel,
		pgs,
		label,
		onnudge,
		validateLabel,
		onvalidate,
		onclose
	}: {
		itemKey: string;
		version?: number; // the media index, for an item Plex holds more than once
		at?: number; // ms: the moment to show (without moments)
		moments?: Moment[]; // the moments to check, in film order (#168)
		title?: string;
		reference: Cue[];
		cues: Cue[];
		refLabel: string;
		pgs?: number; // the reference's stream when it is a PGS track: its pictures on top
		label: string;
		onnudge?: (from: number, to: number, ms: number) => void; // none: an AI translation keeps the reference's timing
		validateLabel?: string; // the summary's checkbox, when the track can be marked checked
		onvalidate?: () => void;
		onclose: () => void;
	} = $props();

	const length = 30_000;
	// svelte-ignore state_referenced_locally
	const list: Moment[] = moments?.length ? moments : [{ at, label: '' }];
	const checking = list.length > 1 || list[0].label !== '';
	let idx = $state(0);
	let looked = $state<boolean[]>(list.map(() => false));
	let done = $state(false);
	let validate = $state(true);
	let attempt = $state(0); // "Try again" restarts the stream
	const from = $derived(Math.max(0, Math.floor((list[idx].at - 5_000) / 1000) * 1000));
	const to = $derived(from + length);

	let dialog = $state<HTMLDialogElement>();
	let video = $state<HTMLVideoElement>();
	let error = $state<string | null>(null);
	let loading = $state(true);
	let film = $state(0); // the film's time now, ms
	let showRef = $state(true);
	let picState = $state<'loading' | 'shown' | 'none'>('loading');
	let unindexed = $state('');

	$effect(() => dialog?.showModal());
	$effect(() => {
		if (!video || done) return;
		const v = video;
		const start = from;
		void attempt;
		error = null;
		loading = true;
		film = start;
		let cancelled = false;
		let hls: { destroy: () => void } | null = null;
		const url = `/api/items/${itemKey}/clip/start.m3u8?at=${start / 1000}&version=${version}`;
		(async () => {
			const { default: Hls } = await import('hls.js');
			if (cancelled) return;
			if (Hls.isSupported()) {
				const h = new Hls();
				hls = h;
				h.on(Hls.Events.ERROR, (_e, d) => {
					if (d.fatal) error = d.type === Hls.ErrorTypes.NETWORK_ERROR ? 'Plex could not stream this moment (is the server reachable, and can it transcode?)' : `The video stopped: ${d.details}`;
				});
				h.loadSource(url);
				h.attachMedia(v);
			} else if (v.canPlayType('application/vnd.apple.mpegurl')) {
				v.src = url;
			} else {
				error = "This browser can't play the video stream.";
			}
		})();
		return () => {
			cancelled = true;
			hls?.destroy();
			v.removeAttribute('src');
		};
	});

	// Plex's stream from an offset may keep the film's own timestamps or start at 0.
	function tick() {
		if (!video) return;
		loading = false;
		const raw = Math.round(video.currentTime * 1000);
		film = raw >= from - 30_000 ? raw : from + raw;
		if (film >= to && !video.paused) video.pause();
	}
	const plain = (s: string) => s.replace(/<[^>]+>/g, '');
	const lineAt = (l: Cue[]) => l.find((c) => c.start <= film && film < c.end);
	const refLine = $derived(lineAt(reference));
	const line = $derived(lineAt(cues));
	// The draft's lines in this stretch, for the nudge.
	const stretch = $derived.by(() => {
		const i = cues.flatMap((c, n) => (c.end >= from && c.start <= to ? [n] : []));
		return i.length ? [i[0], i.at(-1)!] : null;
	});
	function clock(ms: number) {
		const s = Math.floor(ms / 1000);
		const h = Math.floor(s / 3600);
		const mm = String(Math.floor(s / 60) % 60).padStart(h ? 2 : 1, '0');
		return `${h ? h + ':' : ''}${mm}:${String(s % 60).padStart(2, '0')}.${Math.floor((ms % 1000) / 100)}`;
	}
	const short = (ms: number) => clock(ms).replace(/\.\d$/, '');
	function go(i: number) {
		done = false;
		idx = Math.max(0, Math.min(list.length - 1, i));
	}
	function next() {
		if (idx < list.length - 1) go(idx + 1);
		else done = true;
	}
	function looksRight() {
		looked[idx] = true;
		const left = looked.findIndex((x, i) => !x && i > idx);
		if (left >= 0) go(left);
		else if (looked.every(Boolean)) done = true;
		else next();
	}
	// Plex's transcode session ends with the dialog (#148).
	function stop() {
		fetch(`/api/items/${itemKey}/clip`, { method: 'DELETE', keepalive: true }).catch(() => {});
	}
	function close() {
		done = true; // the effect's cleanup ends the stream
		stop();
		dialog?.close();
	}
	function finish() {
		if (validate && onvalidate) onvalidate();
		close();
	}
	const okCount = $derived(looked.filter(Boolean).length);
</script>

<dialog bind:this={dialog} onclose={() => { stop(); onclose(); }} class="m-auto w-[min(60rem,96vw)] card-sticker p-4 text-ink backdrop:bg-night/70" aria-labelledby="clip-title">
	<div class="flex items-start justify-between gap-3">
		<div>
			{#if checking}
				<h2 id="clip-title" class="text-xl font-semibold">{title ?? `Check on video · ${label}`}</h2>
				{#if !done}<p class="text-xs text-muted">moment {idx + 1} of {list.length} · {short(from)} – {short(to)} · streamed through Metadatarr from Plex</p>{/if}
			{:else}
				<h2 id="clip-title" class="text-xl font-semibold">Watch {short(from)} – {short(to)}</h2>
				<p class="text-xs text-muted">streamed through Metadatarr from Plex</p>
			{/if}
		</div>
		<button type="button" class="btn-sticker bg-card px-2 py-0.5 text-ink" aria-label="Close" onclick={close}>✕</button>
	</div>
	{#if checking}
		<ul class="mt-3 flex flex-wrap gap-1.5 text-xs" aria-label="Moments to check">
			{#each list as m, i (i)}
				<li><button type="button" aria-current={!done && i === idx ? 'step' : undefined} onclick={() => go(i)}
					class="rounded-full border-2 border-line px-2.5 py-0.5 {!done && i === idx ? 'bg-sun font-semibold' : looked[i] ? 'bg-grass' : 'bg-card'}">
					{looked[i] ? '✓ ' : !done && i === idx ? '▶ ' : ''}{m.label} · {short(m.at)}</button></li>
			{/each}
		</ul>
	{/if}
	{#if done}
		<div class="mt-4 flex flex-col gap-3" role="status">
			<p class="text-lg"><b>{okCount} of {list.length} moment{list.length === 1 ? '' : 's'} look{okCount === 1 ? 's' : ''} right.</b></p>
			{#if onvalidate && validateLabel}
				<label class="flex items-center gap-2"><input type="checkbox" bind:checked={validate} /> {validateLabel}</label>
				<p class="text-xs text-muted">Local to Metadatarr: nothing in Plex changes.{onnudge ? ' On a draft you nudged, Save to Plex… stays the way to send it.' : ''}</p>
			{:else if onnudge}
				<p class="text-xs text-muted">Nothing went to Plex. On a draft you nudged, Save to Plex… stays the way to send it.</p>
			{/if}
			<div class="flex justify-end gap-2">
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => go(0)}>Watch again</button>
				<button type="button" class="btn-sticker px-3 py-1 font-semibold" onclick={finish}>Done</button>
			</div>
		</div>
	{:else}
		<div class="relative mt-3 overflow-hidden rounded-xl border-2 border-line bg-night">
			<!-- svelte-ignore a11y_media_has_caption: the captions are the two subtitles drawn below -->
			<video bind:this={video} class="block aspect-video w-full" controls autoplay playsinline ontimeupdate={tick}></video>
			{#if showRef && refLine && pgs}
				<div class="pointer-events-none absolute inset-x-4 top-3 text-center">
					{#key refLine.start}
						<PgsCaption overlay {itemKey} stream={pgs} at={Math.round((refLine.start + refLine.end) / 2)} fallback={plain(refLine.text)}
							onstate={(s, why) => { picState = s; if (why) unindexed = why; }} />
					{/key}
					{#if picState === 'loading'}
						<span class="rounded-md bg-black/60 px-2.5 py-1 text-sm text-sky">Cutting the {refLabel} captions out of the file…</span>
					{:else if picState === 'none'}
						<p class="text-lg font-semibold whitespace-pre-line text-sky [text-shadow:0_0_4px_#000,0_0_2px_#000]">{plain(refLine.text)}</p>
					{/if}
				</div>
			{:else if showRef && refLine}
				<p class="pointer-events-none absolute inset-x-4 top-3 text-center text-lg font-semibold whitespace-pre-line text-sky [text-shadow:0_0_4px_#000,0_0_2px_#000]">{plain(refLine.text)}</p>
			{/if}
			{#if line}
				<p class="pointer-events-none absolute inset-x-4 bottom-14 text-center text-lg font-semibold whitespace-pre-line text-white [text-shadow:0_0_4px_#000,0_0_2px_#000]">{plain(line.text)}</p>
			{/if}
			{#if loading && !error}<p class="absolute inset-0 grid place-items-center text-sm text-white">Plex is preparing the clip…</p>{/if}
		</div>
		{#if unindexed}
			<p class="mt-2 text-sm text-warn" role="note">⚠ {unindexed[0].toUpperCase() + unindexed.slice(1)}. The timing still works.</p>
		{/if}
		{#if error}
			<p class="mt-2 flex flex-wrap items-center gap-2 text-sm text-danger" role="alert">{error}
				<button type="button" class="btn-sticker bg-card px-2 py-0.5 text-xs text-ink" onclick={() => attempt++}>Try again</button>
				{#if checking}<button type="button" class="btn-sticker bg-card px-2 py-0.5 text-xs text-ink" onclick={next}>Skip · next moment →</button>{/if}
			</p>
		{/if}
		<div class="mt-3 flex flex-wrap items-center gap-2 text-sm">
			<span class="font-mono">{clock(film)}</span>
			<label class="flex items-center gap-1"><input type="checkbox" bind:checked={showRef} /> {refLabel}{pgs ? ' (PGS picture)' : ''} on top</label>
			<span class="flex-1"></span>
			{#if stretch && onnudge}
				<button type="button" class="btn-sticker bg-card px-2 py-0.5 text-ink" onclick={() => onnudge!(stretch![0], stretch![1], -500)}
					title="Moves the {label} lines of these 30 seconds half a second earlier (undo with Ctrl+Z)">{label} −0.5 s</button>
				<button type="button" class="btn-sticker bg-card px-2 py-0.5 text-ink" onclick={() => onnudge!(stretch![0], stretch![1], 500)}
					title="Moves the {label} lines of these 30 seconds half a second later (undo with Ctrl+Z)">{label} +0.5 s</button>
			{/if}
		</div>
		{#if checking}
			<div class="mt-3 flex flex-wrap items-center gap-2">
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={idx === 0} onclick={() => go(idx - 1)}>← Previous moment</button>
				<span class="min-w-40 flex-1 text-xs text-muted">{list[idx].note ?? ''}{list[idx].note ? ' · ' : ''}{pgs ? `On top: the ${refLabel} caption as the film draws it, cut out of the file (free, no AI). ` : ''}{onnudge ? 'Nudging moves this stretch in the draft; nothing' : 'Nothing'} goes to Plex from here.</span>
				<button type="button" class="btn-sticker bg-grass px-3 py-1 font-semibold text-ink" onclick={looksRight}>✓ Looks right · next</button>
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={next}>{idx < list.length - 1 ? 'Next moment →' : 'Finish'}</button>
			</div>
		{:else}
			<p class="mt-2 text-xs text-muted">{pgs ? `${refLabel} caption picture from the file` : `${refLabel} in blue`} at the top, the draft's {label} at the bottom.{onnudge ? ' Nudging moves this stretch in the draft; nothing' : ' Nothing'} goes to Plex from here.</p>
		{/if}
	{/if}
</dialog>
