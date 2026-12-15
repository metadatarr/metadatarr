<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, usd, type AIPreset, type ApiError, type ImageTextEstimate, type SubtitleAIEstimate, type SubtitleState } from '#lib/api.ts';
	import { modelsLine, presetLine, presetTint } from '#lib/presets.ts';
	import { langName } from '#lib/flags.ts';

	// The plan (#96, storyboard 01b; 03b, #115): how to get subtitles for the rows picked in
	// the list. Find subtitles (#136: one name) writes the files scoring 85 or more to
	// Plex with no review (#94): Start is that confirmation, and says so.
	export type PlanItem = { rating_key: string; lang: string; state: SubtitleState; label: string };
	export type PlanMode = 'ai_checks' | 'manual' | 'translate' | 'check';

	let { title, subtitle, items, mode: initial = 'ai_checks', onclose }: {
		title: string;
		subtitle: string;
		items: PlanItem[];
		mode?: PlanMode;
		onclose: () => void;
	} = $props();

	const fixable: SubtitleState[] = ['missing', 'missing_audio', 'desync', 'error'];
	const downloadable = $derived(items.filter((x) => fixable.includes(x.state)));
	const translatable = $derived(items.filter((x) => x.state !== 'missing_no_ref'));
	// ✦ AI check (#157): the items with a library-language subtitle and a reference to read it against.
	const checkable: SubtitleState[] = ['synced', 'desync', 'unchecked', 'error', 'ready', 'in_progress'];
	const toCheck = $derived(items.filter((x) => checkable.includes(x.state)));

	let dialog = $state<HTMLDialogElement>();
	$effect(() => dialog?.showModal());

	let aiReady = $state<boolean | null>(null);
	api<{ configured: boolean; models?: Record<string, string> }>('GET', '/api/ai/status')
		.then((s) => (aiReady = s.configured && !!s.models?.subtitle))
		.catch(() => (aiReady = false));
	// One plan per button of the list's bar: Find subtitles (ai_checks, or manual: every file to Review) or Translate.
	// svelte-ignore state_referenced_locally
	const mode = initial;
	// Find subtitles (#115): Plex's subtitle search first, OpenSubtitles.com when Plex has nothing.
	const source = 'plex';
	let reviewAll = $state(false);
	let aiFix = $state(true); // ✦ Check and fix doubtful lines with AI (#155), on by default
	const downloadMode = $derived(aiReady === false || reviewAll ? 'manual' : 'ai_checks');
	let busy = $state('');
	let error = $state<string | null>(null);

	// AI translation: each item is estimated first (free, it only reads the reference from Plex).
	// pgs: items whose reference is a PGS track (timing only): their text can be read with AI first (#104, storyboard 02c).
	// Each item is priced with its show's or film's preset (#180, storyboard 14d); a group's
	// preset can be changed for this job only (override, by the show's or film's key).
	type Priced = { r: PlanItem; cost: number; batch: boolean; preset: NonNullable<SubtitleAIEstimate['preset']> };
	let estimate = $state<{ items: Priced[]; skipped: string[]; pgs: PlanItem[]; pgsCost: number } | null>(null);
	let readPgs = $state(true);
	let presets = $state<AIPreset[]>([]);
	let override = $state<Record<string, number>>({});
	$effect(() => {
		if (mode === 'translate' && !estimate && !busy) estimateAll();
	});
	$effect(() => {
		if (mode === 'translate') api<{ presets: AIPreset[] }>('GET', '/api/ai/presets').then((x) => (presets = x.presets)).catch(() => {});
	});
	async function price(r: PlanItem, preset = 0): Promise<Priced> {
		const x = await api<SubtitleAIEstimate>('GET', `/api/items/${r.rating_key}/subtitles/translate?lang=${r.lang}${preset ? `&preset=${preset}` : ''}`);
		const batch = x.mode !== 'now'; // the preset's Batch API (#102, #180)
		return { r, batch, cost: batch ? x.estimate.batch_cost : x.estimate.cost, preset: x.preset! };
	}
	async function estimateAll() {
		const e = { items: [] as Priced[], skipped: [] as string[], pgs: [] as PlanItem[], pgsCost: 0 };
		for (const [i, r] of translatable.entries()) {
			busy = `Estimating ${i + 1} / ${translatable.length}…`;
			try {
				e.items.push(await price(r));
			} catch (err) {
				const pgs = (err as ApiError).body?.pgs as { estimate: ImageTextEstimate } | undefined;
				if (pgs) {
					e.pgs.push(r);
					e.pgsCost += Math.max(0, pgs.estimate.cost);
				} else e.skipped.push(`${r.label}: ${(err as Error).message}`);
			}
		}
		busy = '';
		estimate = e;
	}

	// A group per show or film, with its preset and cost.
	type Group = { key: string; title: string; type: string; presetID: number; name: string; steps: Priced['preset']['steps']; n: number; cost: number; chosen: boolean; was: string };
	const groups = $derived.by<Group[]>(() => {
		const m = new Map<string, Group>();
		for (const x of estimate?.items ?? []) {
			const k = x.preset.owner?.rating_key ?? x.r.rating_key;
			const g = m.get(k) ?? { key: k, title: x.preset.owner?.title ?? x.r.label, type: x.preset.owner?.type ?? '', presetID: x.preset.id, name: x.preset.name,
				steps: x.preset.steps, n: 0, cost: 0, chosen: x.preset.chosen, was: '' };
			g.n++;
			g.cost += Math.max(0, x.cost);
			m.set(k, g);
		}
		return [...m.values()];
	});
	let was = $state<Record<string, string>>({}); // a group's own preset before this job's change
	let repricing = $state<Record<string, string>>({}); // a group's progress while it is priced again
	let groupError = $state<Record<string, string>>({});
	// A show can have hundreds of episodes: they are priced again a few at a time, with
	// the progress on the group, and the plan's cost follows (#191).
	async function repick(g: Group, id: number) {
		if (!estimate) return;
		was[g.key] ??= g.name;
		const original = presets.find((p) => p.name === was[g.key])?.id;
		if (id === original) delete override[g.key];
		else override[g.key] = id;
		delete groupError[g.key];
		const keyOf = (x: Priced) => x.preset.owner?.rating_key ?? x.r.rating_key;
		const items = [...estimate.items];
		const mine = items.flatMap((x, i) => (keyOf(x) === g.key ? [i] : []));
		let next = 0;
		let done = 0;
		let failed = 0;
		busy = 'Estimating…';
		repricing[g.key] = `Estimating 0 / ${mine.length}…`;
		const worker = async () => {
			while (next < mine.length) {
				const i = mine[next++];
				try {
					items[i] = await price(items[i].r, override[g.key] ?? 0);
				} catch {
					failed++;
				}
				repricing[g.key] = `Estimating ${++done} / ${mine.length}…`;
			}
		};
		await Promise.all(Array.from({ length: Math.min(4, mine.length) }, worker));
		estimate = { ...estimate, items };
		if (failed) groupError[g.key] = `${failed} of ${mine.length} could not be priced again: their price is still the old preset's.`;
		delete repricing[g.key];
		busy = '';
	}
	const totalCost = $derived((estimate?.items ?? []).reduce((c, x) => c + Math.max(0, x.cost), 0));
	const allBatch = $derived((estimate?.items ?? []).every((x) => x.batch));
	const noneBatch = $derived((estimate?.items ?? []).every((x) => !x.batch));
	const toTranslate = $derived(estimate ? [...estimate.items.map((x) => x.r), ...(readPgs ? estimate.pgs : [])] : []);
	const presetOf = (r: PlanItem) => {
		const x = estimate?.items.find((y) => y.r === r);
		return x ? override[x.preset.owner?.rating_key ?? r.rating_key] ?? 0 : 0;
	};
	const count = $derived(mode === 'translate' ? (estimate ? toTranslate.length : translatable.length) : mode === 'check' ? toCheck.length : downloadable.length);
	const unit = $derived(items.every((x) => /S\d+E\d+/.test(x.label)) ? 'episode' : 'item');
	const lang = $derived(langName(items[0]?.lang ?? ''));

	async function start() {
		error = null;
		if (mode === 'translate') {
			// One plan is one job (#157): its translations share a batch id.
			const batch = crypto.randomUUID();
			const failed: string[] = [];
			for (const [i, r] of toTranslate.entries()) {
				busy = `Starting ${i + 1} / ${toTranslate.length}…`;
				try {
					// A PGS item: its text is read first, then the translation starts (#104).
					await api('POST', `/api/items/${r.rating_key}/subtitles/translate`, { lang: r.lang, reference: 0, read_images: estimate!.pgs.includes(r), auto_write: !reviewAll, batch, preset: presetOf(r) });
				} catch (e) {
					failed.push(`${r.label}: ${(e as Error).message}`);
				}
			}
			busy = '';
			if (failed.length) error = `Not started: ${failed.join('; ')}`;
			else goto(`/jobs/batch/${batch}`);
			return;
		}
		if (mode === 'check') {
			busy = 'Starting…';
			try {
				await api('POST', '/api/subtitles/check', { keys: toCheck.map((x) => x.rating_key) });
				goto('/jobs/check');
			} catch (e) {
				if ((e as ApiError).status === 409 && (e as Error).message.includes('already running')) goto('/jobs/check');
				else error = (e as Error).message;
			} finally {
				busy = '';
			}
			return;
		}
		busy = 'Starting…';
		try {
			await api('POST', '/api/subtitles/batch', { keys: downloadable.map((x) => x.rating_key), source, mode: downloadMode, ai_fix: !!aiReady && aiFix });
			goto('/subtitles/batch');
		} catch (e) {
			if ((e as ApiError).status === 409 && (e as Error).message.includes('already running')) goto('/subtitles/batch');
			else error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	function close() {
		dialog?.close();
		onclose();
	}
</script>

<dialog bind:this={dialog} onclose={onclose} class="m-auto w-[min(44rem,94vw)] card-sticker p-6 text-ink backdrop:bg-night/60" aria-labelledby="plan-title">
	<div class="flex items-start justify-between gap-4">
		<div>
			<h2 id="plan-title" class="text-2xl font-semibold">{title}</h2>
			<p class="text-sm text-muted">{subtitle}</p>
		</div>
		<button type="button" class="btn-sticker bg-card px-2 py-0.5 text-ink" aria-label="Close" onclick={close}>×</button>
	</div>

	{#if mode === 'check'}
		<ol class="mt-4 list-decimal space-y-1 pl-5 text-sm">
			<li><b>Measure the sync</b> of the subtitle Plex plays against the reference (free, reads only).</li>
			<li><b>✦ AI reads the lines</b>: about 30 lines, each next to its reference line.</li>
			<li><b>Final score saved</b>: its sync and the AI's confidence (the same score as downloads and translations), shown on the list and the item.</li>
			<li><b>No write to Plex.</b></li>
		</ol>
		{#if aiReady === false}<p class="mt-3 text-sm text-warn">AI is not set up for subtitles: add an OpenRouter key and a subtitle model in <a href="/settings" class="underline">Settings</a>.</p>{/if}
	{:else if mode === 'translate'}
		<ol class="mt-4 list-decimal space-y-1 pl-5 text-sm">
			<li><b>Plan</b>: each show's preset, the cost below.</li>
			{#if estimate?.pgs.length && readPgs}<li><b>Read the picture subtitles' text</b> with AI.</li>{/if}
			<li><b>Translate</b> the reference track, then review it line by line.</li>
			<li><b>✦ AI checks</b>: its sync and the AI's confidence give the score.</li>
			<li><b>{reviewAll ? 'Review' : 'Write'}</b>: {reviewAll ? 'every translation waits in Review.' : '85 or more to Plex, the rest to Review.'}</li>
		</ol>
		<p class="mt-3 rounded-xl border-2 border-line bg-sun/30 p-3 text-sm">
			{#if !reviewAll}Goes to Plex on its own when the translation <b>passes the AI checks</b> (an AI checks score of 85 or more: its sync and the AI's confidence that it says what the reference says).
				The others wait in Review, flagged lines first.
			{:else}Every translation waits in Review, flagged lines first.{/if}
		</p>
		<label class="mt-2 flex items-center gap-2 text-sm"><input type="checkbox" bind:checked={reviewAll} /> Send every one to Review instead</label>
		{#if groups.length}
			<p class="mt-4 text-sm text-muted">Each item uses its show's preset. Change one here for this job only; to keep it, set it on the show.</p>
			<ul class="mt-2 space-y-2">
				{#each groups as g (g.key)}
					<li class="grid grid-cols-1 items-center gap-x-3 gap-y-1 rounded-xl border-[3px] border-line bg-card px-3 py-2 sm:grid-cols-[minmax(0,1fr)_13rem_4.5rem]">
						<div class="flex min-w-0 flex-wrap items-center gap-2">
							<span class="badge-sticker rounded-full px-2 py-0.5 text-xs font-semibold {presetTint(presets, g.presetID)}">{g.name}</span>
							<b class="truncate">{g.title}{g.type === 'movie' ? ' (film)' : ''}</b>
							<span class="text-xs text-muted">{g.n} {g.type === 'show' ? (g.n === 1 ? 'episode' : 'episodes') : g.n === 1 ? 'item' : 'items'}</span>
						</div>
						<label for="plan-preset-{g.key}" class="sr-only">Preset of {g.title}</label>
						<select id="plan-preset-{g.key}" class="input-sticker px-2 py-1 text-sm" value={g.presetID} disabled={!!busy || !presets.length}
							onchange={(e) => repick(g, +e.currentTarget.value)}>
							{#if !presets.some((p) => p.id === g.presetID)}<option value={g.presetID}>{g.name}</option>{/if}
							{#each presets as p (p.id)}<option value={p.id}>{p.name}{override[g.key] === p.id ? ' · this job only' : ''}</option>{/each}
						</select>
						<b class="text-right" aria-live="polite">{#if repricing[g.key]}<span class="text-xs font-normal text-muted">{repricing[g.key]}</span>{:else}~{usd(g.cost)}{/if}</b>
						<span class="text-xs text-muted sm:col-span-3">{#if override[g.key] && was[g.key]}Was {was[g.key]}, changed for this job{' · '}{/if}{modelsLine(g.steps)} · {presetLine(g)}</span>
						{#if groupError[g.key]}<span class="text-xs text-danger sm:col-span-3" role="alert">{groupError[g.key]}</span>{/if}
					</li>
				{/each}
			</ul>
		{/if}
	{:else}
		<ol class="mt-4 list-decimal space-y-1 pl-5 text-sm">
			<li><b>Search</b> Plex's subtitle search, then OpenSubtitles.com if Plex has nothing; a file named for another {unit === 'episode' ? 'episode' : 'film'} is skipped.</li>
			<li><b>Download and re-time</b> the best one against the reference track.</li>
			{#if downloadMode === 'ai_checks' || (aiReady && aiFix)}<li><b>✦ {aiReady && aiFix ? 'Check and fix' : 'Check'}</b>: {aiReady && aiFix ? 'the doubtful lines fixed (split or merged lines, missing or wrong ones), then ' : ''}the AI checks score (right {unit === 'episode' ? 'episode' : 'film'}, sync and confidence).</li>{/if}
			<li><b>{downloadMode === 'ai_checks' ? 'Write' : 'Review'}</b>: {downloadMode === 'ai_checks' ? '85 or more to Plex, the rest to Review.' : 'every file waits in Review.'}</li>
		</ol>
		<p class="mt-3 rounded-xl border-2 border-line bg-sun/30 p-3 text-sm">
			{#if downloadMode === 'ai_checks'}Goes to Plex on its own when the <b>AI checks score is 85 or more</b>{aiReady && aiFix ? ', counted on the fixed file' : ''}. Anything lower waits in Review.
			{:else}Every file waits in Review.{/if}
			{#if aiReady === false}<span class="block text-xs text-warn">AI is not set up for subtitles: add an OpenRouter key and a subtitle model in <a href="/settings" class="underline">Settings</a> for the AI checks.</span>{/if}
		</p>
		{#if aiReady}
			<fieldset class="mt-3 space-y-2 rounded-xl border-2 border-line p-3 text-sm">
				<legend class="px-1 font-semibold">Then</legend>
				<label class="flex items-start gap-2"><input type="radio" name="plan-then" class="mt-1" value={false} bind:group={reviewAll} />
					<span><b>Write good matches to Plex</b><span class="block text-xs text-muted">A file scoring 85 or more on the AI checks goes to Plex on its own; the others wait in Review.</span></span></label>
				<label class="flex items-start gap-2"><input type="radio" name="plan-then" class="mt-1" value={true} bind:group={reviewAll} />
					<span><b>Send every file to Review</b><span class="block text-xs text-muted">Nothing is written until you validate it.</span></span></label>
			</fieldset>
			<label class="mt-2 flex items-start gap-2 text-sm"><input type="checkbox" class="mt-1" bind:checked={aiFix} />
				<span><b>✦ Check and fix doubtful lines with AI</b><span class="block text-xs text-muted">Only the doubtful lines and their neighbours are sent. Not for files out of sync or with over 300 doubtful lines.</span></span></label>
		{/if}
	{/if}

	<dl class="mt-4 grid grid-cols-1 gap-x-6 gap-y-1 rounded-xl sm:grid-cols-[auto_1fr] border-2 border-line bg-paper p-3 text-sm">
		{#if mode === 'check'}
			<dt class="text-muted">AI</dt>
			<dd>one short check per item (about 30 lines) with your subtitle model: usually well under $0.01 each</dd>
			{#if toCheck.length < items.length}
				<dt class="text-muted">Left out</dt>
				<dd>{items.length - toCheck.length} with no {lang} subtitle or no reference</dd>
			{/if}
		{:else if mode !== 'translate'}
			<dt class="text-muted">Downloads</dt>
			<dd>up to {downloadable.length * 3} (3 tries each); Plex's search first, then your OpenSubtitles.com quota
				<span class="block text-xs text-muted">Plex downloads each result onto the item; one not kept is deleted again (needs "Allow media deletion" in Plex).</span></dd>
			{#if downloadMode === 'ai_checks'}
				<dt class="text-muted">AI checks</dt>
				<dd>one short check per file (about 30 lines) with your subtitle model</dd>
			{/if}
			{#if aiReady && aiFix}
				<dt class="text-muted">AI fix</dt>
				<dd>only on files with doubtful lines, with your subtitle model: usually well under $0.02 a file (priced on its doubtful lines)</dd>
			{/if}
			{#if downloadable.length < items.length}
				<dt class="text-muted">Left out</dt>
				<dd>{items.length - downloadable.length} with no reference or already in sync</dd>
			{/if}
		{:else}
			{#if estimate?.pgs.length}
				<dt class="text-muted">Picture subtitles</dt>
				<dd class="rounded-xl border-2 border-line bg-card p-3">
					<b>{estimate.pgs.length === 1 ? '1 item has' : `${estimate.pgs.length} items have`} only picture subtitles (PGS)</b>
					<span class="block text-xs">Their text is read with AI first, then translated. Items already read are not read again.</span>
					<label class="mt-1 flex items-center gap-2 text-sm"><input type="checkbox" bind:checked={readPgs} /> Read the text of {estimate.pgs.length === 1 ? 'this one' : `these ${estimate.pgs.length}`} · about {usd(estimate.pgsCost)}</label>
					{#if !readPgs}<span class="block text-xs text-muted">Unchecked: they are left out of this plan.</span>{/if}
				</dd>
			{/if}
			<dt class="text-muted">Cost</dt>
			<dd>{#if Object.keys(repricing).length}{Object.values(repricing)[0]}{:else if estimate}about <b>{usd(totalCost + (readPgs ? estimate.pgsCost : 0))}</b> on OpenRouter {allBatch ? '(batch mode: usually minutes, up to 24 h)' : noneBatch ? '(run at once)' : '(some in batch mode: usually minutes, up to 24 h)'}{#if readPgs && estimate.pgs.length}<span class="block text-xs text-muted">reading {usd(estimate.pgsCost)}, then their translation (priced once read)</span>{/if}{:else}{busy || 'Estimating…'}{/if}</dd>
			{#if estimate?.skipped.length}
				<dt class="text-muted">Left out</dt>
				<dd><ul class="list-disc pl-4 text-xs text-muted">{#each estimate.skipped as m (m)}<li>{m}</li>{/each}</ul></dd>
			{/if}
		{/if}
		<dt class="text-muted">Runs in the background</dt>
		<dd>you can close this page; its job page shows it; drafts wait in Review</dd>
	</dl>

	{#if error}<p class="mt-3 text-sm text-danger" role="alert">{error}</p>{/if}
	<div class="mt-4 flex items-center justify-end gap-2">
		{#if busy && mode !== 'translate'}<span class="mr-auto text-sm text-muted">{busy}</span>{/if}
		<button type="button" class="btn-sticker bg-card px-4 py-1.5 text-ink" onclick={close}>Cancel</button>
		<button type="button" class="btn-sticker px-4 py-1.5 font-semibold" disabled={!!busy || count === 0 || (mode === 'translate' && !estimate) || (mode === 'check' && aiReady === false)}
			onclick={start}>Start · {count} {unit}{count === 1 ? '' : 's'}</button>
	</div>
	{#if mode === 'check'}
		<p class="mt-3 text-xs text-muted">Nothing is written to Plex.</p>
	{:else if mode !== 'translate' && downloadMode === 'ai_checks'}
		<p class="mt-3 text-xs text-muted">Start is your confirmation for the {lang} files written without a review. Each one can be kept or deleted later from its {unit}.</p>
	{:else if mode === 'translate' && !reviewAll}
		<p class="mt-3 text-xs text-muted">Start is your confirmation for the {lang} translations written without a review. Each one can be kept or deleted later from its {unit}.</p>
	{:else}
		<p class="mt-3 text-xs text-muted">Nothing is written to Plex before you review it.</p>
	{/if}
</dialog>
