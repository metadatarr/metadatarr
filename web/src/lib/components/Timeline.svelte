<script lang="ts">
	import { untrack } from 'svelte';
	import type { Cue } from '#lib/api.ts';
	import Icon from '#lib/components/Icon.svelte';
	import { lateText, plain, stamp, type Editor } from '#lib/editor.svelte.ts';
	import { clock } from '#lib/review.ts';

	// The film in time (#123, storyboard 22u): the whole of it on a bar, green where
	// the subtitle is on time, then both subtitles for the stretch in view. A block
	// is dragged to move its line, by an edge to make it shorter or longer. A click
	// moves the video there (#292).
	let { ed, film, onseek, onselect, refLabel, label }: {
		ed: Editor;
		film: number | null; // where the video is, ms
		onseek: (ms: number) => void;
		onselect: (i: number) => void;
		refLabel: string;
		label: string;
	} = $props();

	const NEAR = 35_000; // the stretch in view at first
	const MARGIN = 84; // px, for the names of the lanes
	let full = $state(800);
	const width = $derived(Math.max(100, full - MARGIN));
	const total = $derived(Math.max(60_000, ...ed.reference.map((c) => c.end), ...ed.cues.map((c) => c.end)) + 2000);
	let span = $state(NEAR);
	let view0 = $state(0);
	const shown = $derived(Math.min(span, total));
	const start = $derived(Math.max(0, Math.min(view0, total - shown)));
	const x = (t: number) => MARGIN + ((t - start) / shown) * width;
	const onBar = (t: number) => (t / total) * full;
	const inView = (c: Cue) => c.end >= start && c.start <= start + shown;

	// A line that gets selected, and what the video plays, come into view. The view
	// then moves freely.
	const seen = (t: number) => t >= start && t <= start + shown;
	$effect(() => {
		const c = ed.selected === null ? undefined : ed.cues[ed.selected];
		untrack(() => {
			if (c && !drag && !(seen(c.start) && seen(c.end))) view0 = c.start - shown / 3;
		});
	});
	let last = 0;
	$effect(() => {
		const now = film;
		if (now === null) return;
		untrack(() => {
			if (!seen(now) && (seen(last) || Math.abs(now - last) > 1000)) view0 = now - shown / 10;
			last = now;
		});
	});

	function zoom(factor: number, around = start + shown / 2) {
		const next = Math.max(5000, Math.min(total, shown * factor));
		view0 = around - (around - start) * (next / shown);
		span = next;
	}
	function onwheel(e: WheelEvent) {
		const across = e.shiftKey || Math.abs(e.deltaX) > Math.abs(e.deltaY);
		if (!e.ctrlKey && !e.metaKey && !across) return;
		e.preventDefault();
		if (across) view0 = start + ((e.deltaX || e.deltaY) / 500) * shown;
		else zoom(e.deltaY > 0 ? 1.25 : 0.8, start + ((e.offsetX - MARGIN) / width) * shown);
	}
	// On the bar: a click or a drag goes there, and the video follows at the end.
	// Between the blocks: a click moves the video, a drag moves along.
	function goTo(e: PointerEvent) {
		const box = (e.currentTarget as Element).getBoundingClientRect();
		const t = Math.max(0, Math.min(1, (e.clientX - box.left) / box.width)) * total;
		view0 = t - shown / 2;
		return t;
	}
	const STILL = 4; // px: a finger that moves less only taps
	let pan: { x: number; view0: number; moved?: boolean } | null = null;

	// ---- Dragging a line
	type Drag = { i: number; part: 'all' | 'start' | 'end'; x: number; by: number; moved?: boolean };
	let drag = $state<Drag | null>(null);
	function grab(e: PointerEvent, i: number) {
		if (e.button) return;
		e.stopPropagation();
		const box = (e.currentTarget as Element).getBoundingClientRect();
		const edge = Math.min(8, box.width / 4);
		const part = e.clientX - box.left < edge ? 'start' : box.right - e.clientX < edge ? 'end' : 'all';
		drag = { i, part, x: e.clientX, by: 0 };
		(e.currentTarget as Element).closest('svg')!.setPointerCapture(e.pointerId);
	}
	function moved(c: Cue, i: number): { start: number; end: number } {
		if (drag?.i !== i) return c;
		const by = Math.max(drag.by, -c.start);
		if (drag.part === 'all') return { start: c.start + by, end: c.end + by };
		return drag.part === 'start' ? { start: Math.min(c.start + by, c.end - 100), end: c.end } : { start: c.start, end: Math.max(c.end + drag.by, c.start + 100) };
	}
	function onpointermove(e: PointerEvent) {
		const from = drag ?? pan;
		if (!from || (!from.moved && Math.abs(e.clientX - from.x) < STILL)) return;
		from.moved = true;
		if (drag) drag.by = Math.round((((e.clientX - drag.x) / width) * shown) / 10) * 10;
		else if (pan) view0 = Math.max(0, Math.min(total - shown, pan.view0 - ((e.clientX - pan.x) / width) * shown));
	}
	function onpointerup(e: PointerEvent) {
		if (drag && !drag.moved) {
			const { i } = drag;
			drag = null;
			onselect(i);
		} else if (drag) {
			const { i, by } = drag;
			const times = moved(ed.cues[i], i);
			drag = null;
			ed.selected = i;
			if (by) ed.change(i, times);
		} else if (pan && !pan.moved) {
			const box = (e.currentTarget as Element).getBoundingClientRect();
			const at = e.clientX - box.left - MARGIN;
			if (at >= 0) onseek(start + (at / width) * shown);
		}
		pan = null;
	}
	function onkeydown(e: KeyboardEvent, i: number) {
		if (e.key === 'Enter' || e.key === ' ') onselect(i);
		else if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
			ed.selected = i;
			ed.shift(i, i, (e.key === 'ArrowLeft' ? -1 : 1) * (e.shiftKey ? 1000 : 100));
		} else return;
		e.preventDefault();
		e.stopPropagation();
	}

	// ---- Marks
	const steps = [1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 900, 1800, 3600].map((s) => s * 1000);
	const marks = (from: number, length: number, px: number) => {
		const step = steps.find((s) => (s / length) * px >= 110) ?? 7_200_000;
		return Array.from({ length: Math.floor((from + length) / step) - Math.ceil(from / step) + 1 }, (_, k) => (Math.ceil(from / step) + k) * step);
	};
	const short = (ms: number) => clock(ms).replace(/^0(?=\d:)/, '').replace(/^0:/, '');
	const matched = $derived(new Set(ed.cues.map((_, i) => ed.refOf(i))));
	const flat = (s: string) => plain(s).replace(/\n/g, ' ');
	const [TOP, HIGH, GAP] = [22, 34, 12];
</script>

{#snippet block(c: { start: number; end: number }, y: number, text: string, cls: string)}
	{@const w = Math.max(2, x(c.end) - x(c.start))}
	<rect x={x(c.start)} {y} width={w} height={HIGH} rx={w > 8 ? 4 : 1} class={cls} />
	{#if w > 30}<foreignObject x={x(c.start) + 6} {y} width={w - 10} height={HIGH} class="pointer-events-none"><p class="truncate text-xs text-ink" style="line-height: {HIGH}px">{text}</p></foreignObject>{/if}
{/snippet}

<div class="select-none" bind:clientWidth={full}>
	<div class="absolute top-3 right-4 flex gap-2">
		<button type="button" class="btn" aria-label="Zoom out" onclick={() => zoom(2)}><Icon name="minus" size={16} /></button>
		<button type="button" class="btn" aria-label="Zoom in" onclick={() => zoom(0.5)}><Icon name="plus" size={16} /></button>
		<button type="button" class="btn" aria-pressed={shown === total} onclick={() => (span = shown === total ? NEAR : total)}>{shown === total ? 'Close up' : 'Whole film'}</button>
	</div>
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<svg width={full} height="38" class="block cursor-pointer touch-none" role="img" aria-label="The whole film: {ed.say.what} {ed.say.more}" onpointerdown={(e) => { (e.currentTarget as Element).setPointerCapture(e.pointerId); goTo(e); }} onpointermove={(e) => e.buttons && goTo(e)} onpointerup={(e) => onseek(goTo(e))}>
		<rect y="6" width={full} height="10" rx="5" class={ed.reference.length ? 'fill-grass/55' : 'fill-subtle'} />
		{#each ed.slips as s (s.from)}<rect x={onBar(s.start)} y="6" width={Math.max(3, onBar(s.end) - onBar(s.start))} height="10" class="fill-sun"><title>{lateText(s.ms)}, {clock(s.start)} to {clock(s.end)}</title></rect>{/each}
		<rect x={Math.max(1, onBar(start))} y="2" width={Math.max(14, onBar(shown) - 2)} height="18" rx="4" class="fill-none stroke-ink" stroke-width="2" />
		{#each marks(0, total, full) as t (t)}<text x={onBar(t) + (t ? 0 : 1)} y="34" text-anchor={t ? 'middle' : 'start'} class="fill-muted text-[11px]">{short(t)}</text>{/each}
	</svg>
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<svg width={full} height={TOP + 2 * HIGH + GAP + 6} class="block touch-pan-y" role="group" aria-label="{refLabel} above, {label} below" {onwheel} {onpointermove} {onpointerup}
		onpointercancel={() => ((drag = null), (pan = null))} onpointerdown={(e) => { pan = { x: e.clientX, view0: start }; (e.currentTarget as Element).setPointerCapture(e.pointerId); }}>
		{#each marks(start, shown, width) as t (t)}
			<line x1={x(t)} x2={x(t)} y1="18" y2="100%" class="stroke-line" /><text x={x(t) + 3} y="13" class="fill-muted text-[11px]">{short(t)}</text>
		{/each}
		<svg x={MARGIN} width={width} height="100%" viewBox="{MARGIN} 0 {width} {TOP + 2 * HIGH + GAP + 6}">
			{#each ed.reference as c, i (i)}
				{#if inView(c)}<g>{@render block(c, TOP, flat(c.text), `stroke-run/50 ${matched.has(c) || !ed.measured ? 'fill-run-soft' : 'fill-none [stroke-dasharray:4_3]'}`)}<title>{stamp(c.start)} {plain(c.text)}</title></g>{/if}
			{/each}
			{#each ed.cues as c, i (i)}
				{#if inView(c)}
					{@const off = ed.late[i] || (ed.measured && ed.reference.length && !ed.refOf(i))}
					<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
					<g role="button" tabindex={ed.selected === i ? 0 : -1} aria-pressed={ed.selected === i} aria-label="{label} line at {stamp(c.start)}: {flat(c.text)}" class="cursor-grab outline-offset-2"
						onpointerdown={(e) => grab(e, i)} onkeydown={(e) => onkeydown(e, i)}>
						{@render block(moved(c, i), TOP + HIGH + GAP, flat(c.text), `${off ? 'fill-warn-soft' : 'fill-ok-soft'} ${ed.selected === i ? 'stroke-accent stroke-[2.5px]' : off ? 'stroke-warn/50' : 'stroke-ok/50'}`)}
						<title>{stamp(c.start)} {plain(c.text)}{ed.late[i] ? `, ${lateText(ed.late[i])}` : ''}</title></g>
				{/if}
			{/each}
			{#if film !== null && film >= start && film <= start + shown}<line x1={x(film)} x2={x(film)} y1="14" y2="100%" class="pointer-events-none stroke-ink" stroke-width="2" />{/if}
		</svg>
		<text y={TOP + HIGH / 2 + 4} class="fill-muted text-[12px]">{refLabel}</text>
		<text y={TOP + HIGH * 1.5 + GAP + 4} class="fill-muted text-[12px]">{label}</text>
	</svg>
</div>
