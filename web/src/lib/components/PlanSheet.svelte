<script lang="ts">
	import { goto } from '$app/navigation';
	import { api, type ApiError, type SubtitleState } from '#lib/api.ts';
	import TranslatePlan from './TranslatePlan.svelte';
	import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';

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

	loadChecksMin();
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

	// AI translation (#222): the plan lives on the server, which prices it in the background (the
	// reference reads kept), so the sheet can be closed and reopened; it only shows the progress.
	let planId = $state('');
	let planError = $state<string | null>(null);
	$effect(() => {
		if (mode === 'translate' && !planId && !planError) openPlan();
	});
	async function openPlan() {
		try {
			const p = await api<{ id: string }>('POST', '/api/subtitles/translate/plans', { items: translatable.map((x) => ({ rating_key: x.rating_key, lang: x.lang })) });
			planId = p.id;
		} catch (e) {
			planError = (e as Error).message;
		}
	}
	const count = $derived(mode === 'translate' ? translatable.length : mode === 'check' ? toCheck.length : downloadable.length);
	const unit = $derived(items.every((x) => /S\d+E\d+/.test(x.label)) ? 'episode' : 'item');
	const lang = $derived(langName(items[0]?.lang ?? ''));

	async function start() {
		error = null;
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
			<li><b>Read the picture subtitles' text</b> with AI, for the items that only have those.</li>
			<li><b>Translate</b> the reference track, then review it line by line.</li>
			<li><b>✦ AI checks</b>: its sync and the AI's confidence give the score.</li>
			<li><b>Write or Review</b>: {checksMin.value} or more to Plex, the rest to Review (or every one to Review).</li>
		</ol>
		{#if planError}
			<p class="mt-3 text-sm text-danger" role="alert">{planError}</p>
		{:else if planId}
			<TranslatePlan {planId} onclose={close} onreprice={() => { planId = ''; planError = null; }} onstarted={(id) => { dialog?.close(); if (id) goto(`/jobs/batch/${id}`); else onclose(); }} />
		{:else}
			<p class="mt-3 text-sm text-muted">Opening the plan…</p>
		{/if}
	{:else}
		<ol class="mt-4 list-decimal space-y-1 pl-5 text-sm">
			<li><b>Search</b> Plex's subtitle search, then OpenSubtitles.com if Plex has nothing; a file named for another {unit === 'episode' ? 'episode' : 'film'} is skipped.</li>
			<li><b>Download and re-time</b> the best one against the reference track.</li>
			{#if downloadMode === 'ai_checks' || (aiReady && aiFix)}<li><b>✦ {aiReady && aiFix ? 'Check and fix' : 'Check'}</b>: {aiReady && aiFix ? 'the doubtful lines fixed (split or merged lines, missing or wrong ones), then ' : ''}the AI checks score (right {unit === 'episode' ? 'episode' : 'film'}, sync and confidence).</li>{/if}
			<li><b>{downloadMode === 'ai_checks' ? 'Write' : 'Review'}</b>: {downloadMode === 'ai_checks' ? `${checksMin.value} or more to Plex, the rest to Review.` : 'every file waits in Review.'}</li>
		</ol>
		<p class="mt-3 rounded-xl border-2 border-line bg-sun/30 p-3 text-sm">
			{#if downloadMode === 'ai_checks'}Goes to Plex on its own when the <b>AI checks score is {checksMin.value} or more</b>{aiReady && aiFix ? ', counted on the fixed file' : ''}. Anything lower waits in Review.
			{:else}Every file waits in Review.{/if}
			{#if aiReady === false}<span class="block text-xs text-warn">AI is not set up for subtitles: add an OpenRouter key and a subtitle model in <a href="/settings" class="underline">Settings</a> for the AI checks.</span>{/if}
		</p>
		{#if aiReady}
			<fieldset class="mt-3 space-y-2 rounded-xl border-2 border-line p-3 text-sm">
				<legend class="px-1 font-semibold">Then</legend>
				<label class="flex items-start gap-2"><input type="radio" name="plan-then" class="mt-1" value={false} bind:group={reviewAll} />
					<span><b>Write good matches to Plex</b><span class="block text-xs text-muted">A file scoring {checksMin.value} or more on the AI checks goes to Plex on its own; the others wait in Review.</span></span></label>
				<label class="flex items-start gap-2"><input type="radio" name="plan-then" class="mt-1" value={true} bind:group={reviewAll} />
					<span><b>Send every file to Review</b><span class="block text-xs text-muted">Nothing is written until you validate it.</span></span></label>
			</fieldset>
			<label class="mt-2 flex items-start gap-2 text-sm"><input type="checkbox" class="mt-1" bind:checked={aiFix} />
				<span><b>✦ Check and fix doubtful lines with AI</b><span class="block text-xs text-muted">Only the doubtful lines and their neighbours are sent. Not for files out of sync or with over 300 doubtful lines.</span></span></label>
		{/if}
	{/if}

	{#if mode !== 'translate'}
	<dl class="mt-4 grid grid-cols-1 gap-x-6 gap-y-1 rounded-xl sm:grid-cols-[auto_1fr] border-2 border-line bg-paper p-3 text-sm">
		{#if mode === 'check'}
			<dt class="text-muted">AI</dt>
			<dd>one short check per item (about 30 lines) with your subtitle model: usually well under $0.01 each</dd>
			{#if toCheck.length < items.length}
				<dt class="text-muted">Left out</dt>
				<dd>{items.length - toCheck.length} with no {lang} subtitle or no reference</dd>
			{/if}
		{:else}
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
		{/if}
		<dt class="text-muted">Runs in the background</dt>
		<dd>you can close this page; its job page shows it; drafts wait in Review</dd>
	</dl>

	{#if error}<p class="mt-3 text-sm text-danger" role="alert">{error}</p>{/if}
	<div class="mt-4 flex items-center justify-end gap-2">
		{#if busy}<span class="mr-auto text-sm text-muted">{busy}</span>{/if}
		<button type="button" class="btn-sticker bg-card px-4 py-1.5 text-ink" onclick={close}>Cancel</button>
		<button type="button" class="btn-sticker px-4 py-1.5 font-semibold" disabled={!!busy || count === 0 || (mode === 'check' && aiReady === false)}
			onclick={start}>Start · {count} {unit}{count === 1 ? '' : 's'}</button>
	</div>
	{#if mode === 'check'}
		<p class="mt-3 text-xs text-muted">Nothing is written to Plex.</p>
	{:else if downloadMode === 'ai_checks'}
		<p class="mt-3 text-xs text-muted">Start is your confirmation for the {lang} files written without a review. Each one can be kept or deleted later from its {unit}.</p>
	{:else}
		<p class="mt-3 text-xs text-muted">Nothing is written to Plex before you review it.</p>
	{/if}
	{/if}
</dialog>
