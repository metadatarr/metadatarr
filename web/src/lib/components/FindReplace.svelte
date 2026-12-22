<script lang="ts">
	import Dialog from '#lib/components/Dialog.svelte';
	import type { Editor } from '#lib/editor.svelte.ts';
	import { clock } from '#lib/review.ts';

	// Replace a word in the subtitle's own lines (#294, storyboard 26f): each match
	// is shown before and after, with a tick, then replaced in one step.
	let { ed, name, find: first = '', onclose }: { ed: Editor; name: string; find?: string; onclose: () => void } = $props();

	// svelte-ignore state_referenced_locally
	let find = $state(first);
	let replacement = $state('');
	let whole = $state(true);
	let off = $state<Record<number, boolean>>({});

	// Small letters match any case; a capital matches only itself. Tags are left alone.
	const pattern = $derived.by(() => {
		if (!find) return null;
		const quoted = find.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
		const word = '[\\p{L}\\p{N}_]';
		return new RegExp(whole ? `(?<!${word})${quoted}(?!${word})` : quoted, `gu${find === find.toLowerCase() ? 'i' : ''}`);
	});
	// A word that began with a capital keeps one.
	const cased = (found: string) => (found[0] !== found[0].toLowerCase() && replacement ? replacement[0].toUpperCase() + replacement.slice(1) : replacement);
	const parts = (text: string) => text.split(/(<[^>]*>)/); // odd ones are tags
	const replaced = (text: string) => parts(text).map((p, k) => (k % 2 ? p : p.replace(pattern!, cased))).join('');
	// What each match looks like: plain, old, new, in pieces.
	function shown(text: string) {
		const out: { s: string; kind: 'same' | 'old' | 'new' }[] = [];
		parts(text).forEach((p, k) => {
			if (k % 2) return;
			let at = 0;
			for (const m of p.matchAll(pattern!)) {
				out.push({ s: p.slice(at, m.index), kind: 'same' }, { s: m[0], kind: 'old' }, { s: cased(m[0]), kind: 'new' });
				at = m.index + m[0].length;
			}
			out.push({ s: p.slice(at), kind: 'same' });
		});
		return out;
	}
	const matches = $derived(pattern ? ed.cues.flatMap((c, i) => (parts(c.text).some((p, k) => !(k % 2) && p.search(pattern) >= 0) ? [i] : [])) : []);
	const chosen = $derived(matches.filter((i) => !off[i]));
	function go() {
		ed.rewrite(new Map(chosen.map((i) => [i, replaced(ed.cues[i].text)])));
		onclose();
	}
</script>

<Dialog title="Find and replace" width="md:w-[44rem]" {onclose}>
	<div class="grid gap-3 md:grid-cols-2">
		<label class="flex flex-col gap-1 text-sm text-muted">Find in the {name} lines<input class="field text-ink" bind:value={find} oninput={() => (off = {})} autocapitalize="off" autocomplete="off" /></label>
		<label class="flex flex-col gap-1 text-sm text-muted">Replace with<input class="field text-ink" bind:value={replacement} autocapitalize="off" autocomplete="off" /></label>
	</div>
	<label class="my-2 flex min-h-11 items-center gap-3"><input type="checkbox" class="size-4" bind:checked={whole} />Whole words only</label>
	<ul class="border-t border-line">
		{#each matches as i (i)}
			<li class="border-b border-line">
				<label class="flex min-h-12 items-center gap-3 py-2">
					<input type="checkbox" class="size-4" checked={!off[i]} onchange={(e) => (off[i] = !e.currentTarget.checked)} aria-label="Replace at {clock(ed.cues[i].start)}" />
					<span class="font-mono text-sm text-muted">{clock(ed.cues[i].start)}</span>
					<span class="min-w-0 whitespace-pre-line">{#each shown(ed.cues[i].text) as p, k (k)}{#if p.kind === 'old'}<del class="rounded bg-danger-soft px-1 text-danger">{p.s}</del>{:else if p.kind === 'new'}<ins class="ml-1 rounded bg-ok-soft px-1 text-ok no-underline">{p.s}</ins>{:else}{p.s}{/if}{/each}</span>
				</label>
			</li>
		{:else}<li class="py-3 text-muted">{find ? 'No line says that.' : 'Type the word to find.'}</li>{/each}
	</ul>
	{#snippet foot()}
		<span class="mr-auto self-center text-sm text-muted max-md:hidden">Undo brings them all back.</span>
		<button type="button" class="btn" onclick={onclose}>Cancel</button>
		<button type="button" class="btn btn-main" disabled={!chosen.length} onclick={go}>Replace {chosen.length}{chosen.length === matches.length ? '' : ` of ${matches.length}`}</button>
	{/snippet}
</Dialog>
