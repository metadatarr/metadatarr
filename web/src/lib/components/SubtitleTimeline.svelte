<script lang="ts">
	import type { Cue, SubtitleFit } from '#lib/api.ts';

	// Lanes on a shared time axis: the reference on top, the proposed cues
	// below, and a faint "Downloaded" lane with the file's own timing. Proposed
	// cues can be dragged (body: move, edges: re-time) or nudged with the arrow
	// keys when focused (Shift: 1 s). onwindow gets the visible window.
	let {
		reference,
		cues,
		raw,
		fit,
		refMatched,
		cueMatched,
		cueIssues,
		selected,
		onselect,
		onretime,
		onwindow
	}: {
		reference: Cue[];
		cues: Cue[];
		raw: Cue[];
		fit: SubtitleFit;
		refMatched: boolean[];
		cueMatched: boolean[];
		cueIssues: number[]; // issue count per cue, besides "unmatched"
		selected: number | null;
		onselect: (i: number) => void;
		onretime: (i: number, start: number, end: number) => void;
		onwindow?: (w: { start: number; end: number; whole: boolean }) => void;
	} = $props();

	let width = $state(800);
	const total = $derived(Math.max(60_000, ...reference.map((c) => c.end), ...cues.map((c) => c.end), ...raw.map((c) => c.end)) + 5_000);
	let view0 = $state(0);
	let span = $state(0); // 0 = whole film
	const shown = $derived(span > 0 ? Math.min(span, total) : total);
	const start = $derived(Math.max(0, Math.min(view0, total - shown)));
	const x = (t: number) => ((t - start) / shown) * width;
	const inView = (c: Cue) => c.end >= start && c.start <= start + shown;
	$effect(() => onwindow?.({ start, end: start + shown, whole: span === 0 }));

	// Keep the selected cue in view when it changes (a click in the line list).
	$effect(() => {
		if (selected === null || !cues[selected]) return;
		const c = cues[selected];
		if (c.start < start || c.end > start + shown) view0 = Math.max(0, c.start - shown / 3);
	});

	function zoom(factor: number, around = start + shown / 2) {
		const next = Math.max(5_000, Math.min(total, shown * factor));
		view0 = Math.max(0, around - (around - start) * (next / shown));
		span = next >= total ? 0 : next;
	}
	function pan(frac: number) {
		view0 = Math.max(0, Math.min(total - shown, start + shown * frac));
	}
	function wheel(e: WheelEvent) {
		if (!(e.ctrlKey || e.metaKey) && Math.abs(e.deltaX) <= Math.abs(e.deltaY) && !e.shiftKey) return;
		e.preventDefault();
		if (e.ctrlKey || e.metaKey) zoom(e.deltaY > 0 ? 1.25 : 0.8, start + (e.offsetX / width) * shown);
		else pan((e.deltaX || e.deltaY) / 500);
	}

	// Dragging a proposed cue.
	let drag = $state<{ i: number; mode: 'move' | 'start' | 'end'; x0: number; c: Cue; dt: number } | null>(null);
	function down(e: PointerEvent, i: number) {
		const r = (e.currentTarget as SVGRectElement).getBoundingClientRect();
		const edge = Math.min(8, r.width / 3);
		const mode = e.clientX - r.left < edge ? 'start' : r.right - e.clientX < edge ? 'end' : 'move';
		drag = { i, mode, x0: e.clientX, c: cues[i], dt: 0 };
		(e.currentTarget as Element).setPointerCapture(e.pointerId);
	}
	function move(e: PointerEvent) {
		if (drag) drag.dt = Math.round((((e.clientX - drag.x0) / width) * shown) / 10) * 10;
	}
	function timing(i: number, c: Cue): [number, number] {
		if (!drag || drag.i !== i) return [c.start, c.end];
		const { mode, dt } = drag;
		const s = mode === 'end' ? c.start : Math.max(0, c.start + dt);
		const en = mode === 'start' ? c.end : Math.max(s + 100, c.end + dt);
		return [Math.min(s, en - 100), en];
	}
	// A click (no movement) selects the cue, which also scrolls the line list.
	function up() {
		if (drag && drag.dt !== 0) onretime(drag.i, ...timing(drag.i, drag.c));
		else if (drag) onselect(drag.i);
		drag = null;
	}
	function key(e: KeyboardEvent, i: number) {
		if (e.key === 'Enter' || e.key === ' ') {
			e.preventDefault();
			onselect(i);
		} else if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
			e.preventDefault();
			const d = (e.key === 'ArrowLeft' ? -1 : 1) * (e.shiftKey ? 1000 : 100);
			const c = cues[i];
			if (c.start + d >= 0) onretime(i, c.start + d, c.end + d);
		}
	}

	function clock(ms: number) {
		const s = Math.floor(ms / 1000);
		const h = Math.floor(s / 3600);
		const mm = String(Math.floor(s / 60) % 60).padStart(h ? 2 : 1, '0');
		return `${h ? h + ':' : ''}${mm}:${String(s % 60).padStart(2, '0')}`;
	}
	const ticks = $derived.by(() => {
		const steps = [1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 900, 1800].map((s) => s * 1000);
		const step = steps.find((s) => (s / shown) * width >= 80) ?? 3_600_000;
		const out: number[] = [];
		for (let t = Math.ceil(start / step) * step; t <= start + shown; t += step) out.push(t);
		return out;
	});

	const laneRef = 26,
		laneNew = 74,
		laneH = 30,
		laneRaw = 134,
		rawH = 10;
	const label = (c: Cue, kind: string) => `${kind} ${clock(c.start)}–${clock(c.end)}: ${c.text.replace(/<[^>]+>/g, '').replace(/\n/g, ' ')}`;

	// Mini-map: the whole film, with the visible window; click to jump.
	function jump(e: MouseEvent) {
		const t = (e.offsetX / width) * total;
		view0 = Math.max(0, t - shown / 2);
	}
</script>

<div class="card-sticker p-3">
	<div class="flex flex-wrap items-center gap-2 text-sm">
		<span class="font-semibold">Timeline</span>
		<span class="text-muted">{clock(start)} – {clock(start + shown)}</span>
		<span class="ml-auto flex gap-1">
			<button type="button" class="btn-sticker px-2 py-0.5" onclick={() => pan(-0.5)} aria-label="Pan left">◀</button>
			<button type="button" class="btn-sticker px-2 py-0.5" onclick={() => zoom(0.5)} aria-label="Zoom in">＋</button>
			<button type="button" class="btn-sticker px-2 py-0.5" onclick={() => zoom(2)} aria-label="Zoom out">－</button>
			<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5" onclick={() => ((span = 0), (view0 = 0))}>Whole film</button>
			<button type="button" class="btn-sticker px-2 py-0.5" onclick={() => pan(0.5)} aria-label="Pan right">▶</button>
		</span>
	</div>

	<div class="mt-2 select-none" bind:clientWidth={width}>
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<svg {width} height="148" class="block touch-pan-y overflow-visible" onwheel={wheel} onpointermove={move} onpointerup={up} onpointercancel={() => (drag = null)}
			role="group" aria-label="Subtitle timeline: reference on top, proposed below, as downloaded at the bottom">
			{#each ticks as t (t)}
				<line x1={x(t)} x2={x(t)} y1="14" y2="146" class="stroke-line/15" />
				<text x={x(t) + 3} y="10" class="fill-muted text-[10px]">{clock(t)}</text>
			{/each}
			<text x="2" y={laneRef - 3} class="fill-muted text-[10px]">Reference</text>
			<text x="2" y={laneNew - 3} class="fill-muted text-[10px]">Proposed</text>
			<text x="2" y={laneRaw - 3} class="fill-muted text-[10px]">Downloaded</text>

			{#each reference as c, i (i)}
				{#if inView(c)}
					<rect x={x(c.start)} y={laneRef} width={Math.max(1.5, x(c.end) - x(c.start))} height={laneH} rx="3"
						class={refMatched[i] ? 'fill-sky stroke-line' : 'fill-card stroke-cherry'} stroke-width={x(c.end) - x(c.start) > 6 ? 1.5 : 0}
						stroke-dasharray={refMatched[i] ? '' : '4 2'}>
						<title>{label(c, refMatched[i] ? 'Reference' : 'Reference, missing in proposed')}</title>
					</rect>
				{/if}
			{/each}

			{#each raw as c, i (i)}
				{#if inView(c)}
					<rect x={x(c.start)} y={laneRaw} width={Math.max(1, x(c.end) - x(c.start))} height={rawH} rx="2" class="fill-muted/30">
						<title>{label(c, 'As downloaded')}</title>
					</rect>
				{/if}
			{/each}

			{#each cues as c, i (i)}
				{#if inView(c)}
					{@const [s, en] = timing(i, c)}
					{@const matched = cueMatched[i]}
					<rect x={x(s)} y={laneNew} width={Math.max(1.5, x(en) - x(s))} height={laneH} rx="3" tabindex="0"
						role="button" aria-pressed={selected === i}
						class="{matched ? 'fill-grass' : 'fill-sun'} {selected === i ? 'stroke-ink' : 'stroke-line'} cursor-grab outline-none focus-visible:stroke-link"
						stroke-width={selected === i ? 3 : x(en) - x(s) > 6 ? 1.5 : 0} stroke-dasharray={matched ? '' : '4 2'}
						onpointerdown={(e) => down(e, i)} onkeydown={(e) => key(e, i)}>
						<title>{label(c, `#${i + 1}${matched ? '' : ', no reference line'}${cueIssues[i] ? `, ${cueIssues[i]} issue(s)` : ''}`)}</title>
					</rect>
					{#if cueIssues[i] && x(en) - x(s) > 10}
						<text x={x(s) + 3} y={laneNew + laneH - 8} class="pointer-events-none fill-on-fill text-[11px] font-bold">!</text>
					{/if}
				{/if}
			{/each}

			{#each fit.segments as seg, i (i)}
				{#if seg.at >= start && seg.at <= start + shown}
					<line x1={x(seg.at)} x2={x(seg.at)} y1={laneNew - 12} y2={laneNew + laneH + 6} class="stroke-cherry" stroke-width="2" />
					<text x={x(seg.at) + 3} y={laneNew + laneH + 16} class="fill-ink text-[10px] font-semibold">
						{i === 0 ? '' : 'cut · '}{seg.offset >= 0 ? '+' : ''}{(seg.offset / 1000).toFixed(1)} s
					</text>
				{/if}
			{/each}
		</svg>

		<!-- svelte-ignore a11y_click_events_have_key_events -->
		<svg {width} height="18" class="mt-1 block cursor-pointer" onclick={jump} role="presentation">
			{#each cues as c, i (i)}
				<rect x={(c.start / total) * width} y="4" width={Math.max(1, ((c.end - c.start) / total) * width)} height="10" class="fill-muted/50" />
			{/each}
			<rect x={(start / total) * width} y="1" width={Math.max(4, (shown / total) * width)} height="16" class="fill-sun/30 stroke-line" stroke-width="1.5" />
		</svg>
	</div>

	<ul class="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted">
		<li><span class="mr-1 inline-block h-3 w-5 rounded-sm border border-line bg-sky align-middle"></span>Reference line</li>
		<li><span class="mr-1 inline-block h-3 w-5 rounded-sm border border-dashed border-cherry bg-card align-middle"></span>Missing in proposed (dashed)</li>
		<li><span class="mr-1 inline-block h-3 w-5 rounded-sm border border-line bg-grass align-middle"></span>Matched</li>
		<li><span class="mr-1 inline-block h-3 w-5 rounded-sm border border-dashed border-line bg-sun align-middle"></span>Extra line, no reference (dashed)</li>
		<li><span class="mr-1 inline-block h-2 w-5 rounded-sm bg-muted/30 align-middle"></span>Downloaded: the file's own timing</li>
		<li><b class="text-ink">!</b> has issues</li>
		<li>Drag a cue to move it, its edges to re-time; focus it and use ← → (Shift: 1 s). Ctrl + wheel zooms. Click a cue to show its line below.</li>
	</ul>
</div>
