<script lang="ts">
	import { onDestroy } from 'svelte';
	import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';
	import { api, usd, type AIPreset, type TranslatePlan } from '#lib/api.ts';
	import { modelsLine, presetLine, presetTint } from '#lib/presets.ts';
	import { langName } from '#lib/flags.ts';

	// The AI translation plan, read from the server (#222, storyboard page 18): it is priced in
	// the background, so this only shows the progress and can be closed. Used by the plan sheet
	// and by the plan's job page.
	loadChecksMin();

	let { planId, onclose, onstarted, onerror, onreprice }: {
		planId: string;
		onclose?: () => void; // the sheet's "Close": the plan stays
		onreprice?: () => void; // "Price again": the plan was discarded, the sheet makes a new one
		onstarted: (id: string) => void; // the server made the jobs
		onerror?: (m: string) => void;
	} = $props();

	let plan = $state<TranslatePlan | null>(null);
	let presets = $state<AIPreset[]>([]);
	let error = $state<string | null>(null);
	let busy = $state(false);
	let reviewAll = $state(false);
	let readPgs = $state(true);
	let timer: ReturnType<typeof setTimeout> | undefined;

	async function load() {
		clearTimeout(timer);
		try {
			plan = await api<TranslatePlan>('GET', `/api/subtitles/translate/plans/${planId}`);
			error = null;
			if (plan.state === 'started') return onstarted(plan.id);
			if (plan.state !== 'priced') timer = setTimeout(load, 2000);
		} catch (e) {
			error = (e as Error).message;
			onerror?.(error);
		}
	}
	$effect(() => {
		if (planId) load();
	});
	api<{ presets: AIPreset[] }>('GET', '/api/ai/presets').then((x) => (presets = x.presets)).catch(() => {});
	onDestroy(() => clearTimeout(timer));

	// The start asked while pricing (US4), taking its options from the plan once reopened.
	let seeded = false;
	$effect(() => {
		if (plan?.start && !seeded) {
			seeded = true;
			reviewAll = plan.start.review_all;
			readPgs = plan.start.read_pgs;
		}
	});

	const pricing = $derived(plan?.state === 'pricing');
	const waiting = $derived(!!plan?.start && pricing); // Start pressed, waiting for the prices
	const over = $derived(plan?.state === 'priced' && plan.start?.over ? plan.start : undefined);
	const itemsPriced = $derived((plan?.groups ?? []).reduce((c, g) => c + g.n, 0));
	const count = $derived(itemsPriced + (readPgs ? (plan?.pgs ?? 0) : 0));
	const unit = $derived((plan?.groups ?? []).every((g) => g.type === 'show') && itemsPriced > 0 ? 'episode' : 'item');
	const lang = $derived(langName(plan?.lang ?? ''));
	const limit = $derived(Math.max(0.01, Math.ceil(((plan?.projected ?? 0) + (readPgs ? (plan?.pgs_cost ?? 0) : 0)) * 1.25 * 100) / 100));
	const cost = $derived((plan?.total ?? 0) + (readPgs ? (plan?.pgs_cost ?? 0) : 0));
	const pct = $derived(plan && plan.items ? Math.round((plan.priced / plan.items) * 100) : 0);
	const ago = (at: string) => {
		const m = Math.round((Date.now() - new Date(at).getTime()) / 60000);
		return m < 1 ? 'just now' : m < 60 ? `${m} min ago` : m < 1440 ? `${Math.round(m / 60)} h ago` : new Date(at).toLocaleDateString();
	};

	async function repick(key: string, id: number) {
		busy = true;
		error = null;
		try {
			plan = await api<TranslatePlan>('PATCH', `/api/subtitles/translate/plans/${planId}`, { preset: { [key]: id } });
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
	async function start() {
		busy = true;
		error = null;
		try {
			plan = await api<TranslatePlan>('POST', `/api/subtitles/translate/plans/${planId}/start`, { review_all: reviewAll, read_pgs: readPgs, limit: pricing ? limit : 0 });
			if (plan.state === 'priced' || plan.state === 'starting') load();
			else timer = setTimeout(load, 2000);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
	async function cancelStart() {
		try {
			plan = await api<TranslatePlan>('PATCH', `/api/subtitles/translate/plans/${planId}`, { cancel_start: true });
		} catch (e) {
			error = (e as Error).message;
		}
	}
	// The plan line (#243): shown when the plan was made a while ago, so reopening it says so.
	const reopened = $derived(!!plan && (pricing || Date.now() - new Date(plan.created_at).getTime() >= 60000));
	const madeAt = (at: string) => {
		const d = new Date(at);
		const t = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
		return d.toDateString() === new Date().toDateString() ? `today at ${t}` : `${d.toLocaleDateString()} at ${t}`;
	};
	async function discard(then?: () => void) {
		busy = true;
		try {
			await api('DELETE', `/api/subtitles/translate/plans/${planId}`);
			(then ?? onclose ?? (() => onstarted('')))();
		} catch (e) {
			error = (e as Error).message;
			busy = false;
		}
	}
</script>

{#if error && !plan}
	<p class="mt-4 text-sm text-danger" role="alert">{error}</p>
{:else if !plan}
	<p class="mt-4 text-sm text-muted">Opening the plan…</p>
{:else}
	{#if reopened}
		<div class="mt-3 flex flex-wrap items-center gap-2 rounded-xl border-2 border-line bg-sun/40 p-3 text-sm" data-testid="plan-line">
			<span class="min-w-0 flex-1">🕒 <b>Plan made {pricing ? ago(plan.created_at) : madeAt(plan.created_at)}</b>{#if !pricing}, {ago(plan.created_at)}{/if}
				{#if pricing} · pricing {plan.priced} / {plan.items}…{:else if plan.skipped.length} · {plan.skipped.length} left out{/if}</span>
			{#if onreprice && !pricing && plan.skipped.length && plan.state === 'priced'}
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={busy} onclick={() => discard(onreprice)}>Price again</button>
			{/if}
		</div>
	{/if}
	<p class="mt-3 rounded-xl border-2 border-line bg-sun/30 p-3 text-sm">
		{#if !reviewAll}Goes to Plex on its own when the translation <b>passes the AI checks</b> (an AI checks score of {checksMin.value} or more: its sync and the AI's confidence that it says what the reference says).
			The others wait in Review, flagged lines first.
		{:else}Every translation waits in Review, flagged lines first.{/if}
	</p>
	<label class="mt-2 flex items-center gap-2 text-sm"><input type="checkbox" bind:checked={reviewAll} disabled={waiting} /> Send every one to Review instead</label>

	{#if plan.groups.length}
		<p class="mt-4 text-sm text-muted">Each item uses its show's preset. Change one here for this job only; to keep it, set it on the show.</p>
		<ul class="mt-2 space-y-2">
			{#each plan.groups as g (g.key)}
				<li class="grid grid-cols-1 items-center gap-x-3 gap-y-1 rounded-xl border-[3px] border-line bg-card px-3 py-2 sm:grid-cols-[minmax(0,1fr)_13rem_4.5rem]">
					<div class="flex min-w-0 flex-wrap items-center gap-2">
						<span class="badge-sticker rounded-full px-2 py-0.5 text-xs font-semibold {presetTint(presets, g.preset_id)}">{g.name}</span>
						<b class="truncate">{g.title}{g.type === 'movie' ? ' (film)' : ''}</b>
						<span class="text-xs text-muted">{g.n} {g.type === 'show' ? (g.n === 1 ? 'episode' : 'episodes') : g.n === 1 ? 'item' : 'items'}{pricing ? ' so far' : ''}</span>
					</div>
					<label for="plan-preset-{g.key}" class="sr-only">Preset of {g.title}</label>
					<select id="plan-preset-{g.key}" class="input-sticker px-2 py-1 text-sm" value={g.preset_id} disabled={busy || waiting || !presets.length}
						onchange={(e) => repick(g.key, +e.currentTarget.value)}>
						{#if !presets.some((p) => p.id === g.preset_id)}<option value={g.preset_id}>{g.name}</option>{/if}
						{#each presets as p (p.id)}<option value={p.id}>{p.name}{g.chosen && g.preset_id === p.id ? ' · this job only' : ''}</option>{/each}
					</select>
					<b class="text-right" aria-live="polite">~{usd(g.cost)}</b>
					<span class="text-xs text-muted sm:col-span-3">{#if g.chosen}Changed for this job{' · '}{/if}{modelsLine(g.steps)} · {presetLine(g)}</span>
				</li>
			{/each}
		</ul>
	{/if}

	<dl class="mt-4 grid grid-cols-1 gap-x-6 gap-y-1 rounded-xl border-2 border-line bg-paper p-3 text-sm sm:grid-cols-[auto_1fr]">
		{#if plan.pgs}
			<dt class="text-muted">Picture subtitles</dt>
			<dd class="rounded-xl border-2 border-line bg-card p-3">
				<b>{plan.pgs === 1 ? '1 item has' : `${plan.pgs} items have`} only picture subtitles (PGS)</b>
				<span class="block text-xs">Their text is read with AI first, then translated. Items already read are not read again.</span>
				<label class="mt-1 flex items-center gap-2 text-sm"><input type="checkbox" bind:checked={readPgs} disabled={waiting} /> Read the text of {plan.pgs === 1 ? 'this one' : `these ${plan.pgs}`} · about {usd(plan.pgs_cost)}</label>
				{#if !readPgs}<span class="block text-xs text-muted">Unchecked: they are left out of this plan.</span>{/if}
			</dd>
		{/if}
		<dt class="text-muted">Cost</dt>
		<dd>
			{#if pricing}
				<span aria-live="polite">Pricing <b>{plan.priced} / {plan.items}</b> · about <b>{usd(cost)}</b> so far{#if plan.priced < plan.items && plan.total > 0} (projected ~{usd(plan.projected + (readPgs ? plan.pgs_cost : 0))}){/if}</span>
				<span class="mt-1 block h-2 w-full overflow-hidden rounded-full border-2 border-line bg-card" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow={pct} aria-label="Pricing progress">
					<span class="block h-full bg-sky" style="width: {pct}%"></span>
				</span>
				<span class="mt-1 block text-xs text-muted">You can close this: pricing goes on, the plan waits in <a href="/jobs" class="underline">Jobs</a>.</span>
			{:else}
				about <b>{usd(cost)}</b> on OpenRouter {plan.all_batch ? '(batch mode: usually minutes, up to 24 h)' : plan.none_batch ? '(run at once)' : '(some in batch mode: usually minutes, up to 24 h)'}
				{#if plan.priced_at}<span class="block text-xs text-muted">Priced {ago(plan.priced_at)}</span>{/if}
				{#if readPgs && plan.pgs}<span class="block text-xs text-muted">reading {usd(plan.pgs_cost)}, then their translation (priced once read)</span>{/if}
			{/if}
		</dd>
		{#if plan.skipped.length}
			<dt class="text-muted">Left out</dt>
			<dd><ul class="list-disc pl-4 text-xs text-muted">{#each plan.skipped as m (m)}<li>{m}</li>{/each}</ul></dd>
		{/if}
		{#if plan.failed.length}
			<dt class="text-muted">Not started</dt>
			<dd><ul class="list-disc pl-4 text-xs text-danger">{#each plan.failed as m (m)}<li>{m}</li>{/each}</ul></dd>
		{/if}
	</dl>

	{#if waiting && plan.start}
		<p class="mt-3 rounded-xl border-2 border-line bg-sky/30 p-3 text-sm" role="status">Starts when priced, if the total stays under <b>{usd(plan.start.limit)}</b>.
			<button type="button" class="ml-2 underline" onclick={cancelStart}>Cancel</button></p>
	{:else if over}
		<p class="mt-3 rounded-xl border-2 border-line bg-sun/40 p-3 text-sm" role="status">Priced <b>{usd(over.over ?? 0)}</b>, over your <b>{usd(over.limit)}</b> limit. The plan waits for you.</p>
	{:else if plan.state === 'starting'}
		<p class="mt-3 text-sm text-muted" role="status">Starting the translations…</p>
	{/if}
	{#if error}<p class="mt-3 text-sm text-danger" role="alert">{error}</p>{/if}

	<div class="mt-4 flex flex-wrap items-center justify-end gap-2">
		<button type="button" class="btn-sticker mr-auto bg-danger px-3 py-1.5 text-paper" disabled={busy || plan.state === 'starting'} onclick={() => discard()}>Discard plan</button>
		{#if onclose}<button type="button" class="btn-sticker bg-card px-4 py-1.5 text-ink" onclick={onclose}>Close</button>{/if}
		<button type="button" class="btn-sticker px-4 py-1.5 font-semibold" disabled={busy || waiting || plan.state === 'starting' || (!pricing && count === 0)} onclick={start}>
			{#if pricing}Start when priced · up to {usd(limit)}{:else}Start · {count} {unit}{count === 1 ? '' : 's'}{/if}</button>
	</div>
	{#if pricing}
		<p class="mt-3 text-xs text-muted">Discard stops the pricing and deletes the plan. Close keeps it running in the background.</p>
	{:else if onreprice && plan.skipped.length}
		<p class="mt-3 text-xs text-muted">Price again = discard this plan and read the files again. Discard = delete it, nothing is started.</p>
	{/if}
	{#if !reviewAll}
		<p class="mt-3 text-xs text-muted">Start is your confirmation for the {lang} translations written without a review. Each one can be kept or deleted later from its {unit}.</p>
	{:else}
		<p class="mt-3 text-xs text-muted">Nothing is written to Plex before you review it.</p>
	{/if}
{/if}
