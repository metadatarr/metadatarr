<script lang="ts">
	import type { Cue, SubtitleFit } from '#lib/api.ts';

	// One synced view of a draft (#123, storyboard 03d), replacing the drift graph and
	// the timeline: a whole-film ribbon (in sync, late or early stretches) over the
	// lanes (reference, the subtitle, the original file) on one time axis, with one
	// toolbar. Drag across the ribbon or the lanes to zoom in on that stretch,
	// double-click to zoom out. Blocks show their text once wide enough; hover one
	// for its whole line. Proposed blocks can be dragged (body: move, edges: re-time)
	// or nudged with the arrow keys when focused (Shift: 1 s).
	let {
		reference,
		cues,
		raw,
		fit,
		matches,
		refMatched,
		cueMatched,
		cueIssues,
		selected,
		refLabel = 'Reference',
		label = 'Subtitle',
		onselect,
		onretime,
		onshift,
		onwindow,
		onwatch
	}: {
		reference: Cue[];
		cues: Cue[];
		raw: Cue[];
		fit: SubtitleFit;
		matches: number[] | null; // reference index per cue (-1: none); null while the analysis is stale
		refMatched: boolean[];
		cueMatched: boolean[];
		cueIssues: number[];
		selected: number | null;
		refLabel?: string;
		label?: string;
		onselect: (i: number) => void;
		onretime: (i: number, start: number, end: number) => void;
		onshift: (from: number, to: number, ms: number) => void;
		onwindow?: (w: { start: number; end: number; whole: boolean }) => void;
		onwatch?: (at: number) => void; // ▶ Watch this moment (#125)
	} = $props();

	// --- Stretches out of sync (as the drift graph found them, #92) ---
	const tolerance = 300; // ms
	const minRun = 3; // lines in a row off on the same side
	type Point = { i: number; t: number; off: number };
	const points = $derived(
		matches
			? cues.flatMap((c, i): Point[] => {
					const r = reference[matches[i] ?? -1];
					return r ? [{ i, t: c.start, off: c.start - r.start }] : [];
				})
			: []
	);
	type Slip = { from: number; to: number; start: number; end: number; ms: number };
	const slips = $derived.by(() => {
		const out: Slip[] = [];
		let run: Point[] = [];
		const close = () => {
			if (run.length >= minRun) {
				const offs = run.map((p) => p.off).toSorted((a, b) => a - b);
				const ms = Math.round(offs[Math.floor(offs.length / 2)] / 10) * 10;
				out.push({ from: run[0].i, to: run.at(-1)!.i, start: run[0].t, end: cues[run.at(-1)!.i].end, ms });
			}
			run = [];
		};
		for (const p of points) {
			const off = Math.abs(p.off) > tolerance;
			if (off && run.length && Math.sign(run[0].off) === Math.sign(p.off)) run.push(p);
			else {
				close();
				if (off) run = [p];
			}
		}
		close();
		return out;
	});
	const late = $derived(slips.filter((s) => s.ms > 0).length);
	const early = $derived(slips.length - late);
	function fixAll() {
		for (const s of slips) onshift(s.from, s.to, -s.ms);
	}

	// --- One view for the ribbon and the lanes ---
	let width = $state(800);
	const total = $derived(Math.max(60_000, ...reference.map((c) => c.end), ...cues.map((c) => c.end), ...raw.map((c) => c.end)) + 5_000);
	let view0 = $state(0);
	let span = $state(0); // 0 = whole film
	const shown = $derived(span > 0 ? Math.min(span, total) : total);
	const start = $derived(Math.max(0, Math.min(view0, total - shown)));
	const x = (t: number) => ((t - start) / shown) * width;
	const fx = (t: number) => (t / total) * width; // on the ribbon: the whole film
	const inView = (c: Cue) => c.end >= start && c.start <= start + shown;
	$effect(() => onwindow?.({ start, end: start + shown, whole: span === 0 }));

	// Keep the selected line in view when it changes (a click in the line list).
	$effect(() => {
		if (selected === null || !cues[selected]) return;
		const c = cues[selected];
		if (c.start < start || c.end > start + shown) view0 = Math.max(0, c.start - shown / 3);
	});

	function setView(a: number, b: number) {
		const len = Math.max(5_000, b - a);
		if (len >= total) return void ((span = 0), (view0 = 0));
		span = len;
		view0 = Math.max(0, (a + b) / 2 - len / 2);
	}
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

	// Drag across to zoom in (on the ribbon: film time; on the lanes: the window's).
	let band = $state<{ on: 'ribbon' | 'lanes'; x0: number; x1: number } | null>(null);
	const svgX = (e: PointerEvent) => e.clientX - (e.currentTarget as Element).getBoundingClientRect().left;
	function bandDown(e: PointerEvent, on: 'ribbon' | 'lanes') {
		if (e.button !== 0) return;
		band = { on, x0: svgX(e), x1: svgX(e) };
		(e.currentTarget as Element).setPointerCapture(e.pointerId);
	}
	function bandMove(e: PointerEvent) {
		if (band) band.x1 = Math.max(0, Math.min(width, svgX(e)));
		else if (drag) drag.dt = Math.round((((e.clientX - drag.x0) / width) * shown) / 10) * 10;
	}
	function bandUp() {
		if (drag) return cueUp();
		if (!band) return;
		const [a, b] = [Math.min(band.x0, band.x1), Math.max(band.x0, band.x1)];
		const toT = (px: number) => (band!.on === 'ribbon' ? (px / width) * total : start + (px / width) * shown);
		if (b - a > 6) setView(toT(a), toT(b));
		else if (band.on === 'ribbon') view0 = Math.max(0, toT(a) - shown / 2); // a click: go there
		band = null;
	}

	// Dragging a proposed block.
	let drag = $state<{ i: number; mode: 'move' | 'start' | 'end'; x0: number; c: Cue; dt: number } | null>(null);
	function cueDown(e: PointerEvent, i: number) {
		e.stopPropagation();
		const r = (e.currentTarget as SVGRectElement).getBoundingClientRect();
		const edge = Math.min(8, r.width / 3);
		const mode = e.clientX - r.left < edge ? 'start' : r.right - e.clientX < edge ? 'end' : 'move';
		drag = { i, mode, x0: e.clientX, c: cues[i], dt: 0 };
		((e.currentTarget as Element).closest('svg') as Element).setPointerCapture(e.pointerId);
	}
	function timing(i: number, c: Cue): [number, number] {
		if (!drag || drag.i !== i) return [c.start, c.end];
		const { mode, dt } = drag;
		const s = mode === 'end' ? c.start : Math.max(0, c.start + dt);
		const en = mode === 'start' ? c.end : Math.max(s + 100, c.end + dt);
		return [Math.min(s, en - 100), en];
	}
	function cueUp() {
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
	const precise = (ms: number) => `${clock(ms)}.${Math.floor((ms % 1000) / 100)}`;
	const sec = (ms: number) => `${ms >= 0 ? '+' : '−'}${Math.abs(ms / 1000).toFixed(1)} s`;
	const plain = (s: string) => s.replace(/<[^>]+>/g, '').replace(/\n/g, ' ');
	const ticksFor = (from: number, len: number, minPx: number) => {
		const steps = [1, 2, 5, 10, 15, 30, 60, 120, 300, 600, 900, 1800].map((s) => s * 1000);
		const step = steps.find((s) => (s / len) * width >= minPx) ?? 3_600_000;
		const out: number[] = [];
		for (let t = Math.ceil(from / step) * step; t <= from + len; t += step) out.push(t);
		return out;
	};
	const ticks = $derived(ticksFor(start, shown, 80));
	const filmTicks = $derived(ticksFor(0, total, 90));

	// Lanes: each block shows its text once it is wide enough.
	const lanes = $derived([
		{ y: 22, h: 36, name: refLabel },
		{ y: 66, h: 36, name: label },
		{ y: 110, h: 22, name: 'Original' }
	]);
	const textMin = 36; // px
	const tip = (c: Cue, what: string) => `${what} · ${precise(c.start)} → ${precise(c.end)}\n${plain(c.text)}`;
</script>

<div class="card-sticker p-3">
	<div class="flex flex-wrap items-center gap-2 text-sm">
		<span class="font-semibold">Sync</span>
		<span class="text-muted">{span === 0 ? 'whole film' : `${clock(start)} – ${clock(start + shown)}`}</span>
		<span class="text-xs text-muted">drag across the film or the lines to zoom in · double-click to zoom out</span>
		<span class="ml-auto flex gap-1">
			<button type="button" class="btn-sticker bg-card px-2 py-0.5" onclick={() => pan(-0.5)} aria-label="Move left">◀</button>
			<button type="button" class="btn-sticker bg-card px-2 py-0.5" onclick={() => zoom(0.5)} aria-label="Zoom in">＋</button>
			<button type="button" class="btn-sticker bg-card px-2 py-0.5" onclick={() => zoom(2)} aria-label="Zoom out">－</button>
			<button type="button" class="btn-sticker bg-card px-2 py-0.5" onclick={() => pan(0.5)} aria-label="Move right">▶</button>
			<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5" onclick={() => ((span = 0), (view0 = 0))}>Whole film</button>
		</span>
	</div>

	<!-- The whole film: in sync, late or early -->
	<div class="mt-2 flex flex-wrap items-center gap-2 text-sm">
		{#if !matches}
			<span class="text-muted">Whole film · measuring…</span>
		{:else if !points.length}
			<span class="text-muted">Whole film · no line lines up with the reference</span>
		{:else if slips.length}
			<span>Whole film · <b class="text-danger">{[late && `${late} ${late === 1 ? 'stretch is' : 'stretches are'} late`, early && `${early} ${early === 1 ? 'stretch is' : 'stretches are'} early`].filter(Boolean).join(', ')}</b>, the rest is in sync</span>
			<button type="button" class="btn-sticker px-2 py-0.5 text-xs font-semibold" onclick={fixAll}
				title="Shifts each of these stretches onto the reference; the rest stays as it is. Undo with Ctrl+Z.">Fix the {slips.length} {late && early ? '' : late ? 'late ' : 'early '}stretch{slips.length === 1 ? '' : 'es'}</button>
		{:else}
			<span class="text-ok">Whole film · every line within ±{tolerance / 1000} s of the reference</span>
		{/if}
	</div>

	<div class="mt-1 select-none" bind:clientWidth={width}>
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<svg {width} height="40" class="block cursor-crosshair touch-none" role="group" aria-label="The whole film: green in sync, red out of sync; drag across to zoom in"
			onpointerdown={(e) => bandDown(e, 'ribbon')} onpointermove={bandMove} onpointerup={bandUp} onpointercancel={() => (band = null)}
			ondblclick={() => zoom(2)}>
			<rect x="0" y="14" {width} height="12" rx="3" class="fill-muted/15" />
			{#each points as p, k (p.i)}
				{@const to = Math.min(points[k + 1]?.t ?? cues[p.i].end, p.t + 30_000)}
				<rect x={fx(p.t)} y="14" width={Math.max(1, fx(to) - fx(p.t))} height="12" class={Math.abs(p.off) > tolerance ? 'fill-cherry/60' : 'fill-grass'} />
			{/each}
			{#each slips as s (s.from)}
				<rect x={fx(s.start)} y="12" width={Math.max(3, fx(s.end) - fx(s.start))} height="16" rx="2" class="fill-cherry">
					<title>{clock(s.start)} – {clock(s.end)}: lines {s.from + 1}–{s.to + 1}, {sec(s.ms)} {s.ms > 0 ? 'late' : 'early'}</title>
				</rect>
				{#if fx(s.end) - fx(s.start) > 50 || slips.length <= 4}
					<text x={fx(s.start)} y="9" class="pointer-events-none fill-danger text-[10px] font-semibold">{sec(s.ms)} {s.ms > 0 ? 'late' : 'early'}</text>
				{/if}
			{/each}
			<rect x={fx(start)} y="10" width={Math.max(4, fx(shown))} height="20" class="pointer-events-none fill-sky/25 stroke-line" stroke-width="1.5" />
			{#each filmTicks as t (t)}
				<text x={fx(t) + 2} y="38" class="pointer-events-none fill-muted text-[9px]">{clock(t)}</text>
			{/each}
			{#if band?.on === 'ribbon'}
				<rect x={Math.min(band.x0, band.x1)} y="8" width={Math.abs(band.x1 - band.x0)} height="24" class="pointer-events-none fill-sun/40 stroke-ink" />
			{/if}
		</svg>

		<!-- The lanes, on the window's time -->
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<svg {width} height="138" class="mt-2 block touch-pan-y overflow-hidden {band ? 'cursor-crosshair' : ''}" onwheel={wheel}
			onpointerdown={(e) => bandDown(e, 'lanes')} onpointermove={bandMove} onpointerup={bandUp}
			onpointercancel={() => ((band = null), (drag = null))} ondblclick={(e) => zoom(2, start + (e.offsetX / width) * shown)}
			role="group" aria-label="Lines: {refLabel} on top, {label} below, the original file at the bottom">
			{#each ticks as t (t)}
				<line x1={x(t)} x2={x(t)} y1="12" y2="136" class="stroke-line/15" />
				<text x={x(t) + 3} y="9" class="fill-muted text-[10px]">{clock(t)}</text>
			{/each}
			{#each lanes as l (l.name)}
				<text x="2" y={l.y - 2} class="pointer-events-none fill-muted text-[10px]">{l.name}</text>
			{/each}

			{#each reference as c, i (i)}
				{#if inView(c)}
					{@const w = Math.max(1.5, x(c.end) - x(c.start))}
					<rect x={x(c.start)} y={lanes[0].y} width={w} height={lanes[0].h} rx="3"
						class={refMatched[i] ? 'fill-sky stroke-line' : 'fill-card stroke-cherry'} stroke-width={w > 6 ? 1.5 : 0}
						stroke-dasharray={refMatched[i] ? '' : '4 2'}>
						<title>{tip(c, refMatched[i] ? refLabel : `${refLabel}, missing in ${label}`)}</title>
					</rect>
					{#if w > textMin}
						<foreignObject x={x(c.start) + 2} y={lanes[0].y + 1} width={w - 4} height={lanes[0].h - 2} class="pointer-events-none">
							<div class="h-full overflow-hidden text-[11px] leading-tight text-on-fill">{plain(c.text)}</div>
						</foreignObject>
					{/if}
				{/if}
			{/each}

			{#each raw as c, i (i)}
				{#if inView(c)}
					{@const w = Math.max(1, x(c.end) - x(c.start))}
					<rect x={x(c.start)} y={lanes[2].y} width={w} height={lanes[2].h} rx="2" class="fill-muted/25">
						<title>{tip(c, 'Original file')}</title>
					</rect>
					{#if w > textMin * 2}
						<foreignObject x={x(c.start) + 2} y={lanes[2].y + 1} width={w - 4} height={lanes[2].h - 2} class="pointer-events-none">
							<div class="h-full truncate text-[10px] leading-tight text-muted">{plain(c.text)}</div>
						</foreignObject>
					{/if}
				{/if}
			{/each}

			{#each cues as c, i (i)}
				{#if inView(c)}
					{@const [s, en] = timing(i, c)}
					{@const w = Math.max(1.5, x(en) - x(s))}
					{@const matched = cueMatched[i]}
					<rect x={x(s)} y={lanes[1].y} width={w} height={lanes[1].h} rx="3" tabindex="0"
						role="button" aria-pressed={selected === i} aria-label={tip(c, `${label} line ${i + 1}`)}
						class="{matched ? 'fill-grass' : 'fill-sun'} {selected === i ? 'stroke-ink' : 'stroke-line'} cursor-grab outline-none focus-visible:stroke-link"
						stroke-width={selected === i ? 3 : w > 6 ? 1.5 : 0} stroke-dasharray={matched ? '' : '4 2'}
						onpointerdown={(e) => cueDown(e, i)} onkeydown={(e) => key(e, i)}>
						<title>{tip(c, `${label} line ${i + 1}${matched ? '' : ', no reference line'}${cueIssues[i] ? `, ${cueIssues[i]} issue(s)` : ''}`)}</title>
					</rect>
					{#if w > textMin}
						<foreignObject x={x(s) + 2} y={lanes[1].y + 1} width={w - 4} height={lanes[1].h - 2} class="pointer-events-none">
							<div class="h-full overflow-hidden text-[11px] leading-tight text-on-fill">{cueIssues[i] ? '! ' : ''}{plain(c.text)}</div>
						</foreignObject>
					{:else if cueIssues[i] && w > 10}
						<text x={x(s) + 3} y={lanes[1].y + lanes[1].h - 8} class="pointer-events-none fill-on-fill text-[11px] font-bold">!</text>
					{/if}
				{/if}
			{/each}

			{#each fit.segments as seg, i (i)}
				{#if seg.at >= start && seg.at <= start + shown}
					<line x1={x(seg.at)} x2={x(seg.at)} y1={lanes[1].y - 6} y2={lanes[1].y + lanes[1].h + 4} class="pointer-events-none stroke-cherry" stroke-width="2" />
					<text x={x(seg.at) + 3} y={lanes[1].y + lanes[1].h + 6} class="pointer-events-none fill-ink text-[10px] font-semibold">
						{i === 0 ? '' : 'cut · '}{seg.offset >= 0 ? '+' : ''}{(seg.offset / 1000).toFixed(1)} s
					</text>
				{/if}
			{/each}
			{#if band?.on === 'lanes'}
				<rect x={Math.min(band.x0, band.x1)} y="12" width={Math.abs(band.x1 - band.x0)} height="124" class="pointer-events-none fill-sun/30 stroke-ink" />
			{/if}
		</svg>
	</div>

	{#if selected !== null && cues[selected]}
		<p class="mt-2 flex flex-wrap items-center gap-2 text-sm"><span><b>Selected: line {selected + 1}</b> · {plain(cues[selected].text)} · {precise(cues[selected].start)} → {precise(cues[selected].end)}</span>
			{#if onwatch}<button type="button" class="btn-sticker px-2 py-0.5 text-xs font-semibold" onclick={() => onwatch(cues[selected!].start)}>▶ Watch this moment</button>{/if}</p>
	{:else if onwatch}
		<!-- #168: also in the whole-film view, where it plays the window's first line -->
		<p class="mt-2 text-sm"><button type="button" class="btn-sticker px-2 py-0.5 text-xs font-semibold"
			onclick={() => onwatch(span !== 0 ? start + 5_000 : (cues.find((c) => c.start >= start)?.start ?? start + 5_000))}>▶ Watch this moment</button></p>
	{/if}
	<p class="mt-2 text-xs text-muted">
		Hover any block for its whole line · drag a {label} block to move it, its edges to re-time it (or focus it and use ← →, Shift: 1 s) ·
		click it to show its line below · Ctrl + wheel zooms, Shift + wheel moves. Blue: {refLabel}; green: matched; yellow, dashed: no
		{refLabel} line; red, dashed: an {refLabel} line with nothing in {label}.
	</p>
</div>
