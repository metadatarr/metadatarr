<script lang="ts" module>
	import { tmdbImage, type ItemDetail } from '#lib/api.ts';
	import { plexImage } from '#lib/item.ts';

	export type Ground = 'plex' | 'square' | 'black' | 'white' | 'clear';
	/** What a logo can be looked at on, for this item. */
	export function groundsOf(it: ItemDetail): { value: Ground; label: string; image?: string }[] {
		const back = it.has_background ? plexImage(it, 'background', 1600) : tmdbImage(it.tmdb?.images.backdrop[0]?.file_path ?? '', 'w1280');
		const square = it.has_square_art ? plexImage(it, 'square', 1200) : it.fanart?.squares[0]?.url;
		return [
			...(back ? [{ value: 'plex' as const, label: 'As in Plex', image: back }] : []),
			...(square ? [{ value: 'square' as const, label: 'On the square art', image: square }] : []),
			{ value: 'black', label: 'On black' }, { value: 'white', label: 'On white' }, { value: 'clear', label: 'See-through' }
		];
	}
</script>

<script lang="ts">
	// A logo on a ground: the item's own art as Plex draws it, or a plain color.
	let { src, alt, on, image, class: cls = '' }: { src: string; alt: string; on: Ground; image?: string; class?: string } = $props();
	const plain: Partial<Record<Ground, string>> = { black: 'background:#000', white: 'background:#fff', clear: 'background:repeating-conic-gradient(#9a9a9a 0 25%,#dcdcdc 0 50%) 0 0/20px 20px' };
</script>

<span class="relative block overflow-hidden bg-night {on === 'square' ? 'aspect-square' : 'aspect-video'} {cls}" style={plain[on]}>
	{#if image}
		<img src={image} alt="" class="absolute inset-0 size-full object-cover" />
		<span class="absolute inset-0 bg-linear-to-t from-black/50 to-transparent"></span>
		<img {src} {alt} class="absolute bottom-[8%] left-[6%] h-[34%] w-[62%] object-contain object-left-bottom drop-shadow-lg" />
	{:else}<img {src} {alt} class="absolute inset-[12%] size-[76%] object-contain" />{/if}
</span>
