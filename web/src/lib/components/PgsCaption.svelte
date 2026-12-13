<script module lang="ts">
	// A PGS reference's caption picture (#170, storyboard 12a–12c), cut out of
	// the file by Metadatarr on demand (free, no AI). One fetch per caption,
	// shared by the Reference column and the clip player.
	export type CaptionPicture = { url: string; width: number } | { error: string; unindexed: boolean };
	const cache = new Map<string, Promise<CaptionPicture>>();

	export function captionPicture(itemKey: string, stream: number, at: number): Promise<CaptionPicture> {
		const src = `/api/items/${itemKey}/subtitles/pgs/${stream}/caption?at=${Math.round(at)}`;
		let p = cache.get(src);
		if (!p) {
			p = (async () => {
				const r = await fetch(src, { credentials: 'same-origin' }).catch(() => null);
				if (!r?.ok) {
					const msg = r ? ((await r.json().catch(() => null)) as { error?: string } | null)?.error : null;
					if (r?.status !== 422) cache.delete(src); // a missing caption or a hiccup can be asked again
					return { error: msg || 'could not read the caption picture', unindexed: r?.status === 422 };
				}
				const url = URL.createObjectURL(await r.blob());
				const width = await new Promise<number>((ok) => {
					const img = new Image();
					img.onload = () => ok(img.naturalWidth);
					img.onerror = () => ok(0);
					img.src = url;
				});
				return { url, width };
			})();
			cache.set(src, p);
		}
		return p;
	}
</script>

<script lang="ts">
	let {
		itemKey,
		stream,
		at,
		fallback,
		overlay = false,
		onstate
	}: {
		itemKey: string;
		stream: number;
		at: number; // ms, inside the caption
		fallback: string; // shown when there is no picture
		overlay?: boolean; // over the video: sized as on a 1920-wide frame
		onstate?: (s: 'loading' | 'shown' | 'none', unindexed?: string) => void;
	} = $props();

	let pic = $state<CaptionPicture | null>(null);
	// In a list, a row's picture is cut out only once the row is on screen.
	let box = $state<HTMLElement>();
	let seen = $state(false);
	$effect(() => {
		if (overlay || seen || !box) return;
		const io = new IntersectionObserver((e) => {
			if (e.some((x) => x.isIntersecting)) seen = true;
		}, { rootMargin: '200px' });
		io.observe(box);
		return () => io.disconnect();
	});
	$effect(() => {
		if (!overlay && !seen) return;
		let gone = false;
		pic = null;
		onstate?.('loading');
		captionPicture(itemKey, stream, at).then((p) => {
			if (gone) return;
			pic = p;
			onstate?.('url' in p ? 'shown' : 'none', 'unindexed' in p && p.unindexed ? p.error : undefined);
		});
		return () => (gone = true);
	});
</script>

{#if pic && 'url' in pic}
	{#if overlay}
		<img src={pic.url} alt={fallback} class="mx-auto block h-auto" style="width: {Math.min(90, (pic.width / 1920) * 100)}%" />
	{:else}
		<span class="inline-flex max-w-full rounded-md bg-night px-1.5 py-1" title="Caption picture from the file">
			<img src={pic.url} alt={fallback} class="h-auto max-h-14 max-w-full" loading="lazy" />
		</span>
	{/if}
{:else if !overlay}
	<span bind:this={box} class="text-muted">{pic ? fallback : '…'}</span>
{/if}
