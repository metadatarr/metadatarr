<script lang="ts">
	import type { Cue } from '#lib/api.ts';

	// Drift graph (#92): one dot per proposed line, at its start time, showing how far
	// it sits from its reference partner (proposed − reference). A stretch that slips
	// (a cut, an ad break) shows as a step away from the green band. Wheel or pinch
	// zooms, drag or Shift + wheel moves; a click selects the line.
	let {
		reference,
		cues,
		matches,
		onselect,
		onshift
	}: {
		reference: Cue[];
		cues: Cue[];
		matches: number[]; // reference index per cue, -1 when unmatched
		onselect: (i: number) => void;
		onshift: (from: number, to: number, ms: number) => void;
	} = $props();

	const tolerance = 300; // ms: inside the green band
	const range = 3000; // ms shown above and below 0; further dots sit on the edge
	const minRun = 3; // lines in a row off by more than the tolerance make a slip

	type Point = { i: number; t: number; off: number };
	const points = $derived(
		cues.flatMap((c, i): Point[] => {
			const r = reference[matches[i] ?? -1];
			return r ? [{ i, t: c.start, off: c.start - r.start }] : [];
		})
	);

	// Slips: runs of consecutive matched lines off on the same side, with their median.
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
	const worst = $derived(slips.toSorted((a, b) => Math.abs(b.ms) * (b.to - b.from + 1) - Math.abs(a.ms) * (a.to - a.from + 1))[0]);

	let width = $state(800);
	const height = 150;
	const total = $derived(Math.max(60_000, ...reference.map((c) => c.end), ...cues.map((c) => c.end)) + 5_000);
	let view0 = $state(0);
	let span = $state(0); // 0 = whole film
	const shown = $derived(span > 0 ? Math.min(span, total) : total);
	const start = $derived(Math.max(0, Math.min(view0, total - shown)));
	const x = (t: number) => ((t - start) / shown) * width;
	const y = (off: number) => height / 2 - (Math.max(-range, Math.min(range, off)) / range) * (height / 2 - 8);
	const visible = $derived(points.filter((p) => p.t >= start && p.t <= start + shown));
	const close = $derived(shown <= 90_000); // lines are readable on the graph

	function zoom(factor: number, around = start + shown / 2) {
		const next = Math.max(30_000, Math.min(total, shown * factor));
		view0 = Math.max(0, around - (around - start) * (next / shown));
		span = next >= total ? 0 : next;
	}
	function pan(frac: number) {
		view0 = Math.max(0, Math.min(total - shown, start + shown * frac));
	}
	function goTo(s: Slip) {
		const pad = Math.max(10_000, (s.end - s.start) * 0.15);
		span = Math.min(total, s.end - s.start + 2 * pad);
		view0 = Math.max(0, s.start - pad);
		if (span >= total) span = 0;
	}
	function wheel(e: WheelEvent) {
		e.preventDefault();
		const horizontal = e.shiftKey || Math.abs(e.deltaX) > Math.abs(e.deltaY);
		if (horizontal) pan((e.deltaX || e.deltaY) / 500);
		else zoom(e.deltaY > 0 ? 1.25 : 0.8, start + (e.offsetX / width) * shown);
	}

	// Dragging moves the window; a press without movement on a dot selects its line.
	let drag = $state<{ x0: number; v0: number; moved: boolean } | null>(null);
	function down(e: PointerEvent) {
		drag = { x0: e.clientX, v0: start, moved: false };
		(e.currentTarget as Element).setPointerCapture(e.pointerId);
	}
	function move(e: PointerEvent) {
		if (!drag) return;
		const dx = e.clientX - drag.x0;
		if (Math.abs(dx) > 3) drag.moved = true;
		if (drag.moved) view0 = Math.max(0, Math.min(total - shown, drag.v0 - (dx / width) * shown));
	}
	function up(e: PointerEvent) {
		const wasDrag = drag?.moved;
		drag = null;
		if (wasDrag) return;
		const svg = e.currentTarget as SVGSVGElement;
		const px = e.clientX - svg.getBoundingClientRect().left;
		const py = e.clientY - svg.getBoundingClientRect().top;
		let best: Point | null = null;
		let d = 12;
		for (const p of visible) {
			const dist = Math.hypot(x(p.t) - px, y(p.off) - py);
			if (dist < d) [best, d] = [p, dist];
		}
		if (best) onselect(best.i);
	}
	function key(e: KeyboardEvent, i: number) {
		if (e.key === 'Enter' || e.key === ' ') {
			e.preventDefault();
			onselect(i);
		}
	}

	function clock(ms: number) {
		const s = Math.floor(ms / 1000);
		const h = Math.floor(s / 3600);
		const mm = String(Math.floor(s / 60) % 60).padStart(h ? 2 : 1, '0');
		return `${h ? h + ':' : ''}${mm}:${String(s % 60).padStart(2, '0')}`;
	}
	const sec = (ms: number) => `${ms >= 0 ? '+' : '−'}${Math.abs(ms / 1000).toFixed(1)} s`;
	const plain = (s: string) => s.replace(/<[^>]+>/g, '').replace(/\n/g, ' ');
	const ticks = $derived.by(() => {
		const steps = [5, 10, 15, 30, 60, 120, 300, 600, 900, 1800].map((s) => s * 1000);
		const step = steps.find((s) => (s / shown) * width >= 90) ?? 3_600_000;
		const out: number[] = [];
		for (let t = Math.ceil(start / step) * step; t <= start + shown; t += step) out.push(t);
		return out;
	});
	const tip = (p: Point) =>
		`#${p.i + 1} · ${clock(p.t)} · ${sec(p.off)}\nReference: ${plain(reference[matches[p.i]].text)}\nProposed: ${plain(cues[p.i].text)}`;
</script>

<div class="card-sticker p-3">
	<div class="flex flex-wrap items-center gap-2 text-sm">
		<span class="font-semibold">Drift</span>
		<span class="text-muted">{span === 0 ? 'whole film' : `${clock(start)} – ${clock(start + shown)}`}</span>
		{#if slips.length}
			<span class="text-danger">{slips.length} {slips.length === 1 ? 'stretch slips' : 'stretches slip'}</span>
		{:else if points.length}
			<span class="text-ok">every line within ±{tolerance / 1000} s</span>
		{/if}
		<span class="ml-auto flex flex-wrap gap-1">
			<button type="button" class="btn-sticker px-2 py-0.5" onclick={() => pan(-0.5)} aria-label="Move left">◀</button>
			<button type="button" class="btn-sticker px-2 py-0.5" onclick={() => zoom(0.5)} aria-label="Zoom in">＋</button>
			<button type="button" class="btn-sticker px-2 py-0.5" onclick={() => zoom(2)} aria-label="Zoom out">－</button>
			<button type="button" class="btn-sticker px-2 py-0.5" onclick={() => pan(0.5)} aria-label="Move right">▶</button>
			{#if worst}<button type="button" class="btn-sticker px-2 py-0.5" onclick={() => goTo(worst)}>Go to the slip</button>{/if}
			<button type="button" class="btn-sticker bg-card text-ink px-2 py-0.5" onclick={() => ((span = 0), (view0 = 0))}>Whole film</button>
		</span>
	</div>

	<div class="mt-2 select-none" bind:clientWidth={width}>
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<svg {width} {height} class="block touch-none {drag?.moved ? 'cursor-grabbing' : 'cursor-grab'}" onwheel={wheel}
			onpointerdown={down} onpointermove={move} onpointerup={up} onpointercancel={() => (drag = null)}
			role="group" aria-label="Drift graph: offset of each proposed line from its reference line, over the film">
			<rect x="0" y={y(tolerance)} {width} height={y(-tolerance) - y(tolerance)} class="fill-grass/25" />
			<line x1="0" x2={width} y1={y(0)} y2={y(0)} class="stroke-line/40" stroke-dasharray="4 4" />
			{#each ticks as t (t)}
				<line x1={x(t)} x2={x(t)} y1="0" y2={height} class="stroke-line/10" />
				<text x={x(t) + 3} y={height - 3} class="fill-muted text-[10px]">{clock(t)}</text>
			{/each}
			<text x="3" y="11" class="fill-muted text-[10px]">+{range / 1000} s, later</text>
			<text x="3" y={y(0) - 3} class="fill-muted text-[10px]">0</text>
			<text x="3" y={height - 14} class="fill-muted text-[10px]">−{range / 1000} s, earlier</text>
			{#each slips as s (s.from)}
				{#if s.end >= start && s.start <= start + shown}
					<rect x={x(s.start)} y="0" width={Math.max(2, x(s.end) - x(s.start))} {height} class="fill-cherry/10" />
				{/if}
			{/each}
			{#each visible as p (p.i)}
				{@const bad = Math.abs(p.off) > tolerance}
				<circle cx={x(p.t)} cy={y(p.off)} r={close ? 5 : 3} tabindex={close ? 0 : -1} role="button" aria-label={tip(p)}
					class="{bad ? 'fill-danger' : 'fill-link'} outline-none focus-visible:stroke-ink" stroke-width="2" onkeydown={(e) => key(e, p.i)}>
					<title>{tip(p)}</title>
				</circle>
				{#if close}
					<text x={x(p.t) + 7} y={y(p.off) + (p.off > 0 ? 14 : -8)} class="pointer-events-none fill-ink text-[11px]">{plain(cues[p.i].text).slice(0, 40)}</text>
				{/if}
			{/each}
		</svg>

		<!-- svelte-ignore a11y_click_events_have_key_events -->
		<svg {width} height="18" class="mt-1 block cursor-pointer" role="presentation"
			onclick={(e) => (view0 = Math.max(0, (e.offsetX / width) * total - shown / 2))}>
			<rect x="0" y="4" {width} height="10" class="fill-muted/15" />
			{#each slips as s (s.from)}
				<rect x={(s.start / total) * width} y="4" width={Math.max(2, ((s.end - s.start) / total) * width)} height="10" class="fill-cherry" />
			{/each}
			<rect x={(start / total) * width} y="1" width={Math.max(4, (shown / total) * width)} height="16" class="fill-sky/30 stroke-line" stroke-width="1.5" />
		</svg>
	</div>

	{#if slips.length}
		<ul class="mt-2 flex flex-col gap-1 text-sm">
			{#each slips as s (s.from)}
				<li class="flex flex-wrap items-center gap-2">
					<button type="button" class="underline text-link" onclick={() => goTo(s)}>{clock(s.start)} – {clock(s.end)}</button>
					<span>lines {s.from + 1}–{s.to + 1}, {sec(s.ms)} {s.ms > 0 ? 'late' : 'early'}</span>
					<button type="button" class="btn-sticker px-2 py-0.5" onclick={() => onshift(s.from, s.to, -s.ms)}
						title="Moves only these lines; the rest stays as it is. Undo with Ctrl+Z.">Shift these lines by {sec(-s.ms)}</button>
				</li>
			{/each}
		</ul>
	{/if}
	<p class="mt-2 text-xs text-muted">
		Each dot is a line: how far it starts from its reference line. Wheel or pinch zooms, drag or Shift + wheel moves, click a dot to edit its line.
	</p>
</div>
