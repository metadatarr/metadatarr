<script lang="ts">
	import Icon from '#lib/components/Icon.svelte';
	import { lateText, plain, stamp, type Editor, type Row } from '#lib/editor.svelte.ts';
	import { clock } from '#lib/review.ts';
	import type { Wave } from '#lib/wave.svelte.ts';

	// The film in time (#294, storyboard 26a, 26c): the whole of it on a bar, then
	// the sound and both subtitles around the playhead, which stays in the middle
	// while the film slides under it. A drag moves the film; only the current
	// block (or the selected lines) can be dragged.
	let { ed, film, picked, wave, refLabel, label, onscrub, onscrubend, ongo, preview = $bindable(null) }: {
		ed: Editor;
		film: number; // the playhead, ms
		picked: Set<Row> | null; // several lines at once, when selecting
		wave: Wave;
		refLabel: string;
		label: string;
		onscrub: (ms: number) => void; // the finger moves the film
		onscrubend: () => void;
		ongo: (i: number) => void; // a tap on a block
		preview?: Row[] | null; // the lines as they are dragged
	} = $props();

	const STILL = 4; // px: a finger that moves less only taps
	const MIN_MPP = 6;
	const MAX_MPP = 300;
	let full = $state(800);
	const phone = $derived(full < 700);
	const margin = $derived(phone ? 0 : 64); // px, for the names of the lanes
	const width = $derived(Math.max(100, full - margin));
	const total = $derived(Math.max(60_000, ...ed.reference.map((c) => c.end), ...ed.cues.map((c) => c.end)) + 2000);
	let mpp = $state(25); // ms a pixel
	const view0 = $derived(film - (width / 2) * mpp);
	const span = $derived(width * mpp);
	const x = (t: number) => (t - view0) / mpp;
	const lines = $derived(preview ?? ed.cues);
	const inView = (c: { start: number; end: number }) => c.end >= view0 && c.start <= view0 + span;
	const shown = $derived(lines.flatMap((c, i) => (inView(c) ? [{ c, i }] : [])));
	const refShown = $derived(phone ? [] : ed.reference.flatMap((c, i) => (inView(c) ? [{ c, i }] : [])));
	const flat = (s: string) => plain(s).replace(/\n/g, ' ');

	const zoom = (factor: number) => (mpp = Math.max(MIN_MPP, Math.min(MAX_MPP, mpp * factor)));
	const limit = (t: number) => Math.max(0, Math.min(total, t));

	// ---- Dragging: the film, or the current block (the selected ones)
	type Drag = { x: number; moved: boolean; tap: number | null; film: number; part: 'pan' | 'all' | 'start' | 'end'; i: number; by: number };
	let drag: Drag | null = null;
	let by = $state(0); // for the handle's time
	let edge = $state<'start' | 'end' | null>(null);

	const selectedRows = (i: number) => (picked?.has(ed.cues[i]) ? picked : null);
	function down(e: PointerEvent) {
		if (e.button) return;
		const el = (e.target as Element).closest<HTMLElement>('[data-i]');
		const i = el ? Number(el.dataset.i) : null;
		const part = (e.target as Element).closest<HTMLElement>('[data-part]')?.dataset.part as 'start' | 'end' | undefined;
		const mine = i !== null && (picked ? picked.has(ed.cues[i]) : i === ed.selected);
		drag = { x: e.clientX, moved: false, tap: i, film, part: mine ? (part ?? 'all') : 'pan', i: i ?? -1, by: 0 };
		(e.currentTarget as Element).setPointerCapture(e.pointerId);
	}
	function times(c: Row, i: number, d: Drag): Row {
		const rows = selectedRows(d.i);
		if (d.part === 'all' && (rows ? rows.has(c) : i === d.i)) {
			const min = rows ? Math.min(...ed.cues.filter((x) => rows.has(x)).map((x) => x.start)) : c.start;
			const m = Math.max(d.by, -min);
			return { ...c, start: c.start + m, end: c.end + m };
		}
		if (i !== d.i) return c;
		if (d.part === 'start') return { ...c, start: Math.max(0, Math.min(c.start + d.by, c.end - 100)) };
		if (d.part === 'end') return { ...c, end: Math.max(c.end + d.by, c.start + 100) };
		return c;
	}
	function move(e: PointerEvent) {
		const d = drag;
		if (!d || (!d.moved && Math.abs(e.clientX - d.x) < STILL)) return;
		d.moved = true;
		if (d.part === 'pan') onscrub(limit(d.film - (e.clientX - d.x) * mpp));
		else {
			d.by = Math.round(((e.clientX - d.x) * mpp) / 10) * 10;
			by = d.by;
			edge = d.part === 'all' ? null : d.part;
			preview = ed.cues.map((c, i) => times(c, i, d));
		}
	}
	function up() {
		const d = drag;
		drag = null;
		if (!d) return;
		if (!d.moved) {
			if (d.tap !== null) ongo(d.tap);
			return;
		}
		if (d.part === 'pan') return onscrubend();
		const next = preview;
		preview = null;
		edge = null;
		if (!next || !d.by) return;
		const rows = selectedRows(d.i);
		if (d.part === 'all' && rows) {
			const moved = ed.shiftRows(rows, d.by);
			rows.clear();
			for (const r of moved) rows.add(r);
		} else {
			ed.change(d.i, { start: next[d.i].start, end: next[d.i].end });
		}
	}
	function cancel() {
		if (drag?.part === 'pan' && drag.moved) onscrubend();
		drag = null;
		preview = null;
		edge = null;
	}
	function onwheel(e: WheelEvent) {
		if (e.ctrlKey || e.metaKey) {
			e.preventDefault();
			return zoom(e.deltaY > 0 ? 1.25 : 0.8);
		}
		if (!e.shiftKey && Math.abs(e.deltaX) <= Math.abs(e.deltaY)) return;
		e.preventDefault();
		onscrub(limit(film + (e.deltaX || e.deltaY) * mpp));
		onscrubend();
	}

	// ---- The bar of the whole film
	const pct = (t: number) => (Math.max(0, Math.min(total, t)) / total) * 100;
	let onBar = false;
	function bar(e: PointerEvent) {
		const box = (e.currentTarget as Element).getBoundingClientRect();
		onscrub(limit(((e.clientX - box.left) / box.width) * total));
	}

	// ---- Marks
	const steps = [1, 2, 5, 10, 15, 30, 60, 120, 300, 600].map((s) => s * 1000);
	const short = (ms: number) => clock(ms).replace(/^0(?=\d:)/, '').replace(/^0:/, '');
	const marks = (from: number, length: number, px: number, gap: number) => {
		const step = steps.find((s) => (s / length) * px >= gap) ?? 600_000;
		const start = Math.ceil(Math.max(0, from) / step);
		return Array.from({ length: Math.max(0, Math.floor((from + length) / step) - start + 1) }, (_, k) => (start + k) * step);
	};
	const barMarks = $derived(Array.from({ length: 5 }, (_, k) => (total / 4) * k));

	// ---- The sound wave
	const HIGH = 40;
	let canvas = $state<HTMLCanvasElement>();
	$effect(() => {
		const c = canvas;
		if (!c) return;
		void wave.version;
		const [from, w, rate] = [view0, width, mpp];
		const dpr = window.devicePixelRatio || 1;
		c.width = w * dpr;
		c.height = HIGH * dpr;
		const g = c.getContext('2d')!;
		g.scale(dpr, dpr);
		g.fillStyle = getComputedStyle(c).color;
		const bars: [number, number][] = [];
		for (let px = 0; px < w; px += 3) {
			const t = from + px * rate;
			const v = t < 0 ? undefined : wave.level(t, t + 3 * rate);
			if (v !== undefined) bars.push([px, v]);
		}
		// Against what is loud in this stretch: Plex's downmix is often very quiet,
		// and one bang must not flatten the voices around it.
		const loud = Math.max(0.005, bars.map((b) => b[1]).toSorted((a, b) => a - b)[Math.floor(bars.length * 0.95)] ?? 0);
		for (const [px, v] of bars) {
			const h = Math.max(2, Math.min(1, v / loud) * HIGH);
			g.fillRect(px, (HIGH - h) / 2, 2, h);
		}
	});
	const tone = (i: number) => (ed.late[i] || (ed.measured && ed.reference.length && !ed.refOf(i)) ? 'bg-warn-soft border-warn/50' : 'bg-ok-soft border-ok/50');
	const current = (i: number) => (picked ? picked.has(ed.cues[i]) : ed.selected === i);
</script>

<div class="flex items-center gap-2" bind:clientWidth={full}>
	<div class="relative min-w-0 flex-1">
		<div class="relative h-6 touch-none" role="slider" tabindex="0" aria-label="The whole film: {ed.say.what}" aria-valuemin="0" aria-valuemax={Math.round(total / 1000)} aria-valuenow={Math.round(film / 1000)} aria-valuetext={clock(film)}
			onpointerdown={(e) => { if (e.button) return; onBar = true; (e.currentTarget as Element).setPointerCapture(e.pointerId); bar(e); }}
			onpointermove={(e) => onBar && bar(e)} onpointerup={() => { onBar = false; onscrubend(); }} onpointercancel={() => (onBar = false)}>
			<div class="absolute inset-x-0 top-2 h-2 rounded-full {ed.reference.length ? 'bg-grass/55' : 'bg-subtle'}"></div>
			{#each ed.slips as s (s.from)}<div class="absolute top-2 h-2 bg-sun" style="left: {pct(s.start)}%; width: max(3px, {pct(s.end) - pct(s.start)}%)" title="{lateText(s.ms)}, {clock(s.start)} to {clock(s.end)}"></div>{/each}
			<div class="absolute top-0.5 size-5 -translate-x-1/2 rounded-md border-2 border-ink bg-paper" style="left: {pct(film)}%"></div>
		</div>
		<div class="relative h-4 text-[11px] text-muted max-md:hidden" aria-hidden="true">{#each barMarks as t, k (k)}<span class="absolute {k === 0 ? '' : k === 4 ? '-translate-x-full' : '-translate-x-1/2'}" style="left: {pct(t)}%">{short(t)}</span>{/each}</div>
	</div>
</div>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<div class="relative touch-pan-y select-none" role="group" aria-label="Timeline: sound, {refLabel} and {label} lines around the playhead" onpointerdown={down} onpointermove={move} onpointerup={up} onpointercancel={cancel} {onwheel}>
	<div class="absolute top-0 bottom-0 left-0 z-20 grid bg-menu text-[11px] text-muted" style="width: {margin}px; grid-template-rows: 18px {HIGH}px {phone ? '' : '40px '}44px" aria-hidden="true">
		{#if margin}<span></span><span class="self-center">Sound</span><span class="self-center">{ed.reference.length ? refLabel : ''}</span><span class="self-center">{label}</span>{/if}
	</div>
	<div class="relative overflow-hidden" style="margin-left: {margin}px; height: {18 + HIGH + (phone ? 0 : 40) + 44 + 4}px">
		{#each marks(view0, span, width, 100) as t (t)}
			<div class="absolute top-0 bottom-0 border-l border-line" style="left: {x(t)}px"><span class="pl-1 text-[11px] leading-[18px] text-muted">{short(t)}</span></div>
		{/each}
		<canvas bind:this={canvas} class="absolute top-[18px] left-0 text-muted" style="width: {width}px; height: {HIGH}px"></canvas>
		{#each refShown as r (r.i)}
			<div class="absolute top-[64px] h-[34px] overflow-hidden rounded-md border border-run/50 bg-run-soft px-2 text-xs leading-8 whitespace-nowrap" style="left: {x(r.c.start)}px; width: {Math.max(2, (r.c.end - r.c.start) / mpp)}px" title="{stamp(r.c.start)} {plain(r.c.text)}">{flat(r.c.text)}</div>
		{/each}
		{#each shown as l (l.i)}
			{@const mine = current(l.i)}
			{@const w = Math.max(2, (l.c.end - l.c.start) / mpp)}
			{@const top = 18 + HIGH + (phone ? 2 : 42)}
			<div data-i={l.i} class="absolute h-[42px] cursor-pointer rounded-md border text-xs leading-10 whitespace-nowrap {tone(l.i)} {mine ? 'z-10 border-2 !border-accent cursor-grab' : ''}" style="top: {top}px; left: {x(l.c.start)}px; width: {w}px"
				role="button" tabindex="-1" aria-label="{label} line at {stamp(l.c.start)}: {flat(l.c.text)}" aria-pressed={mine} title="{stamp(l.c.start)} {plain(l.c.text)}">
				<p class="overflow-hidden {mine && !picked ? 'px-4' : 'px-2'}">{flat(l.c.text)}</p>
				{#if mine && !picked}
					<!-- 44 px to the finger, 14 to the eye -->
					<span data-part="start" aria-hidden="true" class="absolute -top-0.5 -bottom-0.5 -left-[30px] flex w-11 cursor-ew-resize justify-end pr-[2px] touch-none"><span class="grid w-3.5 place-items-center rounded-md bg-accent text-on-accent">‖</span></span>
					<span data-part="end" aria-hidden="true" class="absolute -top-0.5 -right-[30px] -bottom-0.5 flex w-11 cursor-ew-resize pl-[2px] touch-none"><span class="grid w-3.5 place-items-center rounded-md bg-accent text-on-accent">‖</span></span>
				{/if}
			</div>
		{/each}
		<div class="pointer-events-none absolute top-0 bottom-0 z-10 w-0.5 -translate-x-1/2 bg-ink" style="left: {width / 2}px"><span class="absolute top-0 -left-[7px] size-4 bg-ink [clip-path:polygon(0_0,100%_0,100%_50%,50%_100%,0_50%)]"></span></div>
		{#if edge && ed.selected !== null && preview}
			{@const c = preview[ed.selected]}
			<span class="pointer-events-none absolute z-30 -translate-x-1/2 rounded-md bg-ink px-2 py-0.5 font-mono text-sm font-semibold text-paper" style="top: {18 + HIGH + 4}px; left: {Math.max(50, Math.min(width - 50, x(edge === 'start' ? c.start : c.end)))}px" role="status">{stamp(edge === 'start' ? c.start : c.end)}<span class="sr-only"> ({by > 0 ? '+' : ''}{by} ms)</span></span>
		{/if}
	</div>
	<div class="absolute top-0 right-0 z-20 flex gap-1 max-md:hidden">
		<button type="button" class="btn size-9 bg-menu !px-0" aria-label="Zoom out" onpointerdown={(e) => e.stopPropagation()} onclick={() => zoom(1.6)}><Icon name="minus" size={16} /></button>
		<button type="button" class="btn size-9 bg-menu !px-0" aria-label="Zoom in" onpointerdown={(e) => e.stopPropagation()} onclick={() => zoom(0.625)}><Icon name="plus" size={16} /></button>
	</div>
</div>
