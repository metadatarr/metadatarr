<script module lang="ts">
	export type Moment = { at: number; label: string; note?: string };
</script>

<script lang="ts">
	import { untrack } from 'svelte';
	import type { Cue } from '#lib/api.ts';
	import ClipPlayer from '#lib/components/ClipPlayer.svelte';
	import Dialog from '#lib/components/Dialog.svelte';
	import { stamp } from '#lib/editor.svelte.ts';
	import { clock } from '#lib/review.ts';

	// One moment of the video (#125), or a few to check in turn (#168): the start,
	// some doubtful lines, the middle and the end. Nothing goes to Plex from here.
	let { itemKey, version = 0, at = 0, moments, reference, cues, refLabel, pictures, label, onnudge, rightLabel, onright, onclose }: {
		itemKey: string;
		version?: number;
		at?: number; // ms: the moment to show, without moments
		moments?: Moment[]; // in film order
		reference: Cue[];
		cues: Cue[];
		refLabel: string;
		pictures?: number;
		label: string;
		onnudge?: (from: number, to: number, ms: number) => void; // none: an AI translation keeps the times it was made from
		rightLabel?: string; // what can be marked when every moment looked right
		onright?: () => void;
		onclose: () => void;
	} = $props();

	// svelte-ignore state_referenced_locally
	const list: Moment[] = moments?.length ? moments : [{ at, label: '' }];
	const several = list.length > 1;
	let now = $state(0);
	let right = $state<boolean[]>(list.map(() => false));
	let done = $state(false);
	let mark = $state(true);
	let film = $state(0);
	let showRef = $state(true);
	let player = $state<ReturnType<typeof ClipPlayer>>();
	const good = $derived(right.filter(Boolean).length);

	$effect(() => {
		const [here, moment] = [player, list[now]];
		untrack(() => here?.play(Math.max(0, moment.at - 5000), moment.at + 25_000));
	});
	function go(i: number) {
		done = i >= list.length;
		if (!done) now = i;
	}
	function looksRight() {
		right[now] = true;
		const left = right.findIndex((x, i) => !x && i > now);
		go(left >= 0 ? left : list.length);
	}
	// The lines of this stretch, to move them.
	const stretch = $derived.by(() => {
		const from = list[now].at - 5000;
		const some = cues.flatMap((c, i) => (c.end >= from && c.start <= from + 30_000 ? [i] : []));
		return some.length ? { from: some[0], to: some.at(-1)! } : null;
	});
	const nudge = (ms: number) => onnudge!(stretch!.from, stretch!.to, ms);
	function finish() {
		if (mark && good === list.length) onright?.();
		onclose();
	}
</script>

<Dialog title={several ? `Check the ${label} subtitle on the video` : `The video at ${clock(list[0].at)}`} width="md:w-[56rem]" {onclose}>
	{#if several}
		<div class="mb-3 flex gap-2 overflow-x-auto" role="group" aria-label="Moments to check">
			{#each list as m, i (i)}
				<button type="button" aria-current={!done && i === now ? 'step' : undefined} onclick={() => go(i)} class="btn shrink-0 {!done && i === now ? 'border-muted bg-select' : 'font-normal'}">
					{#if right[i]}<span class="size-2 rounded-full bg-grass" title="Looks right"></span>{/if}{m.label} <span class="font-mono text-sm font-normal text-muted">{clock(m.at)}</span></button>
			{/each}
		</div>
	{/if}
	{#if done}
		<div role="status">
			<p class="text-lg font-semibold">{good} of {list.length} moments look right.</p>
			{#if onright && good === list.length}<label class="mt-3 flex min-h-10 items-center gap-3"><input type="checkbox" class="size-4" bind:checked={mark} />{rightLabel}</label>
			{:else if good < list.length}<p class="mt-1 text-muted">Correct the others in the editor, or get another subtitle.</p>{/if}
		</div>
	{:else}
		<ClipPlayer bind:this={player} bind:film {itemKey} {version} {reference} {cues} {pictures} {showRef} class="rounded-lg" />
		<div class="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2">
			<span class="font-mono text-sm text-muted">{stamp(film)}</span>
			<label class="flex min-h-10 items-center gap-2"><input type="checkbox" class="size-4" bind:checked={showRef} />Show {refLabel} on top</label>
			{#if onnudge && stretch}
				<div class="ml-auto flex flex-wrap items-center gap-2" role="group" aria-label="Move the {label} lines of these 30 seconds"><span class="text-sm text-muted">Move these lines</span>
					<button type="button" class="btn" onclick={() => nudge(-500)}>0.5 s earlier</button><button type="button" class="btn" onclick={() => nudge(500)}>0.5 s later</button></div>
			{/if}
		</div>
		{#if list[now].note}<p class="mt-2 text-sm text-muted">{list[now].note}</p>{/if}
	{/if}
	{#snippet foot()}
		{#if done}
			<button type="button" class="btn" onclick={() => go(0)}>Watch again</button>
			<button type="button" class="btn btn-main" onclick={finish}>Done</button>
		{:else if several}
			<button type="button" class="btn" disabled={!now} onclick={() => go(now - 1)}>Back</button>
			<button type="button" class="btn" onclick={() => go(now + 1)}>Skip</button>
			<button type="button" class="btn btn-main" onclick={looksRight}>Looks right</button>
		{:else}<button type="button" class="btn" onclick={onclose}>Close</button>{/if}
	{/snippet}
</Dialog>
