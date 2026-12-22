<script lang="ts">
	import Dialog from '#lib/components/Dialog.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { fill, linkStates, subStates } from '#lib/library.ts';

	let { lang, min, links = false, onclose }: { lang: string; min: number; links?: boolean; onclose: () => void } = $props();
	const states = $derived(links ? linkStates : subStates);
</script>

<Dialog title="What the states mean" width="md:w-[40rem]" {onclose}>
	<table class="w-full text-left max-md:block">
		<thead class="text-xs text-muted max-md:sr-only"><tr class="*:pb-2 *:font-medium"><th scope="col">State</th><th scope="col">What it means</th><th scope="col">What to do</th></tr></thead>
		<tbody class="max-md:block">
			{#each states as s (s.value)}
				<tr class="border-t border-line max-md:block max-md:py-2 md:*:py-2.5 md:*:pr-3">
					<td class="whitespace-nowrap max-md:block"><StatusChip tone={s.tone} label={fill(s.label, min, lang)} /></td>
					<td class="max-md:mt-1 max-md:block">{fill(s.means, min, lang)}</td>
					<td class="max-md:block max-md:text-muted">{s.todo}</td>
				</tr>
			{/each}
		</tbody>
	</table>
</Dialog>
