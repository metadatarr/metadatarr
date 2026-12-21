<script lang="ts">
	import { clock } from '#lib/review.ts';

	// How late a subtitle is over the film: straight lines between the moments
	// measured, above 0 late, under it early.
	let { points, label }: { points: { at: number; late: number }[]; label: string } = $props();

	let width = $state(600);
	const H = 190, L = 44, R = 16, T = 26, B = 26;
	const last = $derived(points[points.length - 1]);
	const end = $derived(Math.max(1, last.at));
	const max = $derived(Math.max(0, ...points.map((p) => p.late)));
	const min = $derived(Math.min(0, ...points.map((p) => p.late)));
	const step = $derived([100, 200, 500, 1000, 2000, 5000, 10_000, 20_000, 60_000, 120_000, 300_000].find((s) => (max - min) / s <= 4) ?? 600_000);
	const [low, high] = $derived([Math.floor(min / step) * step, Math.max(step, Math.ceil(max / step) * step)]);
	const x = $derived((at: number) => L + (Math.max(0, at) / end) * (width - L - R));
	const y = $derived((late: number) => T + ((high - late) / (high - low)) * (H - T - B));
	const rows = $derived(Array.from({ length: Math.round((high - low) / step) + 1 }, (_, i) => low + i * step));
	const cols = $derived(Array.from({ length: width < 420 ? 3 : 5 }, (_, i, n = width < 420 ? 2 : 4) => (end * i) / n));
	const seconds = (ms: number) => `${(ms / 1000).toLocaleString(undefined, { maximumFractionDigits: step < 1000 ? 1 : 0 })} s`;
	const worst = $derived(points.reduce((a, b) => (Math.abs(b.late) > Math.abs(a.late) ? b : a)));
	const said = $derived(`${(Math.abs(worst.late) / 1000).toFixed(1)} s ${worst.late < 0 ? 'early' : 'late'}`);
</script>

<div bind:clientWidth={width}>
	<svg {width} height={H} role="img" aria-label="{label}: up to {said}" class="block text-xs">
		{#each rows as r (r)}<line x1={L} x2={width - R} y1={y(r)} y2={y(r)} class={r ? 'stroke-line' : 'stroke-muted'} /><text x={L - 8} y={y(r) + 4} text-anchor="end" class="fill-muted">{seconds(r)}</text>{/each}
		{#each cols as c, i (i)}<text x={x(c)} y={H - 6} text-anchor={i ? (i === cols.length - 1 ? 'end' : 'middle') : 'start'} class="fill-muted">{clock(c).replace(/^0/, '').slice(0, 4)}</text>{/each}
		<polyline points={points.map((p) => `${x(p.at)},${y(p.late)}`).join(' ')} fill="none" class="stroke-warn" stroke-width="2.5" stroke-linejoin="round" />
		<text x={Math.min(width - R, Math.max(L + 60, x(worst.at)))} y={y(worst.late) + (worst.late < 0 ? 16 : -9)} text-anchor={x(worst.at) > width / 2 ? 'end' : 'start'} class="fill-ink font-semibold">{said}</text>
	</svg>
</div>
