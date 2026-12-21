<script lang="ts">
	import { usd } from '#lib/api.ts';
	import { modelsLine } from '#lib/presets.ts';
	import { ago } from '#lib/time.ts';
	import type { Plan } from '#lib/translatePlan.svelte.ts';

	// What an AI translation plan holds (#222): its price as it is counted, the
	// preset of each title, the picture subtitles to read and what is left out.
	let { plan, onagain }: {
		plan: Plan;
		onagain?: () => void; // price it again
	} = $props();

	const d = $derived(plan.data);
	const old = $derived(!!d?.priced_at && Date.now() - new Date(d.priced_at).getTime() > 60_000);
</script>

{#if d}
	{#if plan.waiting && d.start}
		<p class="rounded-lg bg-run-soft px-3 py-2 text-run" role="status">Starts by itself once priced, if it stays under {usd(d.start.limit)}.
			<button type="button" class="ml-1 underline underline-offset-2" disabled={plan.busy} onclick={plan.cancelStart}>Do not start</button></p>
	{:else if plan.over}
		<p class="rounded-lg bg-warn-soft px-3 py-2 text-warn" role="status">It costs {usd(plan.over.over ?? 0)}, over your limit of {usd(plan.over.limit)}. It waits for you.</p>
	{/if}
	{#if plan.pricing}
		<div class="mt-3" role="status">
			<p class="flex justify-between gap-3 text-sm text-muted"><span>Counting the price, {d.priced} of {d.items}</span><span>{usd(plan.cost)} so far</span></p>
			<div class="mt-1.5 h-1.5 overflow-hidden rounded-full bg-subtle"><div class="h-full bg-run transition-[width]" style="width: {d.items ? (d.priced / d.items) * 100 : 0}%"></div></div>
			<p class="mt-1.5 text-sm text-muted">You can close this: the plan waits under Jobs.</p>
		</div>
	{:else if old}
		<p class="mt-3 flex flex-wrap items-center gap-2 text-sm text-muted">Priced {ago(d.priced_at!)}.
			{#if onagain && !plan.starting}<button type="button" class="text-link underline underline-offset-2" disabled={plan.busy} onclick={onagain}>Price it again</button>{/if}</p>
	{/if}
	{#if d.groups.length}
		<ul class="mt-3 divide-y divide-line rounded-lg border border-line">
			{#each d.groups as g (g.key)}
				<li class="flex flex-wrap items-center gap-x-3 gap-y-1.5 px-3 py-2.5">
					<div class="min-w-0 flex-1 basis-44"><b class="font-semibold">{g.title}</b>
						<p class="text-sm text-muted">{g.type === 'show' ? `${g.n} episode${g.n === 1 ? '' : 's'}, ` : ''}{modelsLine(g.steps)}</p></div>
					<select class="field max-md:flex-1" aria-label="Preset of {g.title}, for this time" value={g.preset_id} disabled={plan.busy || plan.waiting || !plan.presets.length} onchange={(e) => plan.pick(g.key, +e.currentTarget.value)}>
						{#if !plan.presets.some((p) => p.id === g.preset_id)}<option value={g.preset_id}>{g.name}</option>{/if}
						{#each plan.presets as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
					</select>
					<span class="w-16 text-right font-mono text-sm">{usd(g.cost)}</span>
				</li>
			{/each}
		</ul>
		<p class="mt-1.5 text-sm text-muted">A preset changed here is for this time only. {d.none_batch ? 'It runs at once.' : 'At the lower batch price, it takes minutes, at most a day.'}</p>
	{/if}
	{#if d.pgs}
		<label class="mt-3 flex items-start gap-2.5"><input type="checkbox" class="mt-0.5 size-4" bind:checked={plan.readPictures} disabled={plan.waiting} />
			<span>Read the picture subtitles of {d.pgs === 1 ? 'one item' : `${d.pgs} items`} first, about {usd(d.pgs_cost)}
				<span class="block text-sm text-muted">Their only subtitle is made of pictures: AI reads the text, then translates it. The translation is priced once it is read. Unticked, they are left out.</span></span></label>
	{/if}
	{#each [{ name: 'left out', list: d.skipped, tone: 'text-muted' }, { name: 'not started', list: d.failed, tone: 'text-danger' }] as x (x.name)}
		{#if x.list.length}
			<details class="mt-3" open={x.list.length < 4}><summary class="cursor-pointer {x.tone}">{x.list.length} {x.name}</summary>
				<ul class="mt-1 list-disc pl-5 text-sm text-muted">{#each x.list as m (m)}<li>{m}</li>{/each}</ul></details>
		{/if}
	{/each}
{/if}
{#if plan.error}<p class="mt-3 text-danger" role="alert">{plan.error}</p>{/if}
