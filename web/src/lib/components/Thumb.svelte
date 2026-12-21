<script lang="ts">
	// A small picture on a plain box, which stays when there is none.
	let { src, alt = '', class: cls }: { src: string; alt?: string; class: string } = $props();
</script>

<span class="block shrink-0 overflow-hidden bg-subtle {cls}">{#key src}<img {src} {alt} loading="lazy" class="size-full object-cover" onerror={(e) => ((e.currentTarget as HTMLElement).style.visibility = 'hidden')} />{/key}</span>
