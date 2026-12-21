<script module lang="ts">
	export type Way = 'find' | 'translate' | 'audio' | 'files';
</script>

<script lang="ts">
	import { onDestroy, untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { api, editorHref, usd, type AIStatus, type ApiError, type SubtitleAIEstimate, type SubtitleState } from '#lib/api.ts';
	import { AudioPlan } from '#lib/audioPlan.svelte.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import ImportSubtitleFiles from '#lib/components/ImportSubtitleFiles.svelte';
	import SearchByHand from '#lib/components/SearchByHand.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import TranslatePlan from '#lib/components/TranslatePlan.svelte';
	import WhenReady, { lastChoice } from '#lib/components/WhenReady.svelte';
	import { langName } from '#lib/flags.ts';
	import { makeDraft, subtitleFiles, type Wanted } from '#lib/subtitles.ts';
	import { Plan } from '#lib/translatePlan.svelte.ts';

	// "Get subtitles" (storyboard 22r, 22t): the four ways to get one, when to use
	// each and its price, then whether to check it first. Its main button starts it.
	let { items, way: first, show, onclose }: {
		items: Wanted[];
		way?: Way; // chosen at the start
		show?: { key: string; title: string }; // the show the items are all from
		onclose: () => void;
	} = $props();

	// svelte-ignore state_referenced_locally
	const list = items; // the dialog keeps what it was opened for
	const one = list.length === 1 ? list[0] : null;
	const lang = langName(list[0].lang);
	const episodes = list.filter((x) => / S\d+E\d+$/.test(x.label)).length;
	const noun = episodes === list.length ? 'episode' : episodes ? 'video' : 'film';
	const files = (n: number) => `${n} subtitle${n === 1 ? '' : 's'}`;

	// ---- What can be done with them
	const toFind: SubtitleState[] = ['missing', 'missing_audio', 'desync', 'error'];
	const noRef: SubtitleState[] = ['missing_no_ref', 'no_reference'];
	// One item asked for by name can always get another; several only where one is missing or wrong.
	const findable = one ? list.filter((x) => !noRef.includes(x.state)) : list.filter((x) => toFind.includes(x.state));
	const translatable = list.filter((x) => !noRef.includes(x.state));
	let ai = $state<boolean | null>(null);
	api<AIStatus>('GET', '/api/ai/status').then((s) => (ai = s.configured && !!s.models?.subtitle)).catch(() => (ai = false));

	// ---- Prices, before anything is started. One item is priced at once; several when "Translate" is chosen.
	const plan = new Plan((id) => goto(`/jobs/batch/${id}`));
	onDestroy(() => plan.stop());
	const audio = one ? new AudioPlan(one.rating_key, one.lang) : null;
	let estimate = $state.raw<SubtitleAIEstimate | null>(null);
	const from = $derived(estimate?.reference_lang ? langName(estimate.reference_lang) : '');
	const translatePrice = $derived.by(() => {
		if (plan.data) return `${plan.pricing ? 'so far' : 'about'} ${usd(plan.cost)}`;
		if (!estimate) return one ? '' : 'priced before it starts';
		return estimate.estimate.cached ? 'Already paid' : `about ${usd(estimate.mode === 'batch' ? estimate.estimate.batch_cost : estimate.estimate.cost)}`;
	});
	$effect(() => {
		if (!ai || !one) return;
		untrack(() => {
			audio!.price();
			if (translatable.length) api<SubtitleAIEstimate>('GET', `/api/items/${one.rating_key}/subtitles/translate?lang=${one.lang}`).then((e) => (estimate = e)).catch(() => {});
		});
	});

	const noAI = 'Needs AI: set it up in Settings.';
	const ways = $derived<{ id: Way; name: string; when: string; price: string; off?: string }[]>([
		{
			id: 'find', name: 'Find an existing one', price: 'Free',
			when: findable.length || !one ? `Searches Plex and OpenSubtitles.com, then lines ${one ? 'it' : 'each'} up with the ${noun}.` : 'There is nothing to line it up with here: you pick one from the results.',
			off: one || findable.length ? undefined : 'None of them needs one, or there is nothing to line one up with.'
		},
		{
			id: 'translate', name: 'Translate with AI', price: translatePrice,
			when: `Turns ${one && from ? `the ${from}` : 'another'} subtitle into ${lang}. Good when nobody has made a ${lang} one.`,
			off: ai === false ? noAI : translatable.length ? undefined : 'There is no other subtitle to translate.'
		},
		{
			id: 'audio', name: 'Make it from the audio', price: audio?.est ? `about ${usd(audio.cost)}` : '',
			when: `Listens to the ${noun}. For when there is no subtitle in any language.`,
			off: ai === false ? noAI : one ? (audio?.est || !audio?.error ? undefined : `Not possible here: ${audio.error}.`) : `For one film or episode at a time: open it and choose “Get subtitles”.`
		},
		{
			id: 'files', name: 'Use my own files', price: 'Free', when: `Upload ${one ? 'a file' : 'files'} from your computer.`,
			off: one || show ? undefined : 'For one film, or episodes of one show.'
		}
	]);

	// ---- The choice
	let picked = $state<Way | null>(null);
	const way = $derived(picked ?? (first && !ways.find((w) => w.id === first)?.off ? first : ways.find((w) => !w.off)?.id) ?? 'files');
	const now = $derived(ways.find((w) => w.id === way)!);
	$effect(() => {
		if (way === 'translate' && ai && !now.off) untrack(() => !plan.data && !plan.busy && plan.create(translatable));
	});
	let review = $state(lastChoice());
	let fix = $state(true); // AI corrects the doubtful lines of a file it found
	let more = $state(false);
	let picking = $state(false); // the results, to pick one
	let importing = $state(false);
	let busy = $state('');
	let error = $state('');
	const checkAll = $derived(review || !ai);
	const pickOne = $derived(way === 'find' && !!one && !findable.length);
	const leftOut = $derived(way === 'find' && !one ? list.length - findable.length : way === 'translate' && !plan.data ? list.length - translatable.length : 0);

	async function run(doing: string, what: () => Promise<unknown>) {
		busy = doing;
		error = '';
		try {
			await what();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	const find = () => run('Starting…', async () => {
		try {
			await api('POST', '/api/subtitles/batch', { keys: findable.map((x) => x.rating_key), source: 'plex', mode: checkAll ? 'manual' : 'ai_checks', ai_fix: !!ai && fix });
		} catch (e) {
			if ((e as ApiError).status !== 409 || !(e as Error).message.includes('already running')) throw e;
		}
		goto('/subtitles/batch');
	});
	async function listen() {
		const job = await audio!.start(checkAll);
		if (job) goto(`/jobs/${job.id}`);
	}
	const open = (file: File | undefined) => file && one && run('Reading the file…', async () => {
		const v = await makeDraft(one.rating_key, one.lang, { file });
		goto(editorHref(one.rating_key, one.lang, v.draft.id));
	});
	async function again() {
		if (await plan.discard()) plan.create(translatable);
	}
	// A plan of several items is kept while it is priced; that of one is not worth keeping.
	function closed() {
		if (one && plan.data && !plan.waiting && !plan.starting) plan.discard();
		onclose();
	}
	const label = $derived(
		busy || (way === 'find' ? (pickOne ? 'See the results…' : one ? 'Find a subtitle' : `Find ${files(findable.length)}`) : way === 'translate' ? plan.startLabel : audio?.est ? `Start, about ${usd(audio.cost)}` : 'Counting the price…')
	);
	const ready = $derived(!busy && !now.off && (way === 'translate' ? plan.ready : way === 'audio' ? !!audio?.est && !audio.busy && audio.outputs.length > 0 : true));
	const start = () => (way === 'find' ? (pickOne ? (picking = true) : find()) : way === 'translate' ? plan.start(checkAll) : listen());
	const hasMore = $derived(!now.off && way !== 'files' && !pickOne && !(way === 'find' && ai === false && !one));
	const steps: Record<string, string> = { listen: 'Listen', correct: 'Correct the names', prepare: 'Learn the names and tone', translate: 'Translate', review: 'Read it again', escalate: 'Fix the hard lines' };
</script>

{#if picking && one}<SearchByHand itemKey={one.rating_key} lang={one.lang} label={one.label} {onclose} />
{:else if importing && show}<ImportSubtitleFiles scopeKey={show.key} scopeTitle={show.title} {onclose} />
{:else}
	<Dialog title="Get {lang} subtitles" width="md:w-[40rem]" onclose={closed}>
		<p class="mb-3 text-muted">For {list.length < 3 ? list.map((x) => x.label).join(' and ') : `${list.length} selected items`}</p>
		<fieldset class="grid gap-2.5">
			<legend class="sr-only">How to get {one ? 'it' : 'them'}</legend>
			{#each ways as w (w.id)}
				<label class="flex gap-3 rounded-[10px] border bg-paper px-3.5 py-3 {w.off ? 'opacity-60' : 'cursor-pointer'} {way === w.id && !w.off ? 'border-accent' : 'border-line'}">
					<input type="radio" name="way" class="mt-1 size-4 shrink-0" checked={way === w.id && !w.off} disabled={!!w.off || !!busy} onchange={() => ((picked = w.id), (more = false))} />
					<span class="min-w-0 flex-1">
						<span class="flex flex-wrap items-center gap-x-2.5 gap-y-1"><b class="font-semibold">{w.name}</b>{#if w.id === 'find' && !w.off && !pickOne}<StatusChip tone="ok" label="Best first try" />{/if}
							<span class="ml-auto text-sm">{w.off ? '' : w.price}</span></span>
						<span class="mt-0.5 block text-sm text-muted">{w.off ?? w.when}</span>
					</span>
				</label>
			{/each}
		</fieldset>

		{#if leftOut}<p class="mt-3 text-sm text-muted">{leftOut} of {list.length} {leftOut === 1 ? 'is' : 'are'} left out: {way === 'find' ? 'in sync already, or nothing to line a new one up with' : 'no other subtitle to translate'}.</p>{/if}
		{#if way !== 'files' && !pickOne && !now.off}<WhenReady bind:review many={!one} scored={ai !== false} disabled={!!busy || plan.waiting} />
		{:else if way === 'files'}<p class="mt-4 text-sm text-muted">{one ? 'It opens in the editor, lined up when there is another subtitle to compare with.' : 'You see which file goes with which episode first.'} It goes to Plex only when you say so.</p>{/if}

		{#if way === 'translate' && (more || plan.waiting || plan.over || plan.pricing || plan.error || plan.data?.failed.length || (!plan.pricing && plan.data && !plan.count))}
			<div class="mt-4 border-t border-line pt-1"><TranslatePlan {plan} onagain={again} /></div>
		{:else if more && way === 'find'}
			<div class="mt-4 border-t border-line pt-3">
				{#if ai}<label class="flex items-start gap-2.5"><input type="checkbox" class="mt-0.5 size-4" bind:checked={fix} />
					<span>Let AI correct the doubtful lines<span class="block text-sm text-muted">Only those lines are sent, usually well under $0.02 a file.</span></span></label>{/if}
				<p class="mt-3 text-sm text-muted">Up to 3 files are tried for each: Plex's search first, then your OpenSubtitles.com downloads. Plex adds each file it downloads to the {noun}; one that is not kept is deleted again, which needs “Allow media deletion” in Plex.</p>
				{#if one}<button type="button" class="btn mt-3" onclick={() => (picking = true)}>Pick the file myself…</button>{/if}
			</div>
		{:else if more && way === 'audio' && audio?.est}
			{@const est = audio.est}
			<div class="mt-4 border-t border-line pt-3">
				<div class="grid gap-3 md:grid-cols-2">
					<label class="text-sm text-muted">Audio track
						<select class="field mt-1 block w-full" bind:value={audio.stream} disabled={audio.busy} onchange={() => audio.price()}>
							{#each est.audio.tracks as t (t.id)}<option value={t.id}>{[langName(t.language) || 'Unknown language', t.channels > 2 ? `${t.channels - 1}.1` : t.channels === 2 ? 'stereo' : '', t.default ? 'plays by default' : ''].filter(Boolean).join(', ')}</option>{/each}
						</select></label>
					<label class="text-sm text-muted">AI preset
						<select class="field mt-1 block w-full" bind:value={audio.preset} disabled={audio.busy} onchange={() => audio.price()}>
							{#if est.preset && !audio.presets.some((p) => p.id === est.preset?.id)}<option value={est.preset.id}>{est.preset.name}</option>{/if}
							{#each audio.presets as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
						</select></label>
				</div>
				{#if !est.same_language}
					<fieldset class="mt-3"><legend class="text-sm text-muted">Subtitles to make</legend>
						<label class="mt-1 flex items-center gap-2.5"><input type="checkbox" class="size-4" bind:checked={audio.target} disabled={audio.busy} onchange={() => audio.price()} />{lang}</label>
						<label class="mt-1.5 flex items-center gap-2.5"><input type="checkbox" class="size-4" bind:checked={audio.spoken} disabled={audio.busy} onchange={() => audio.price()} />{langName(est.audio.language)}, what is said</label></fieldset>
				{/if}
				<dl class="mt-3 grid grid-cols-[1fr_auto] gap-x-4 gap-y-1 text-sm">
					{#each est.estimate.steps as s (s.step)}<dt class="text-muted">{steps[s.step] ?? s.step}{s.step === 'listen' ? `, ${Math.round(est.audio.seconds / 60)} min` : ''}</dt><dd class="font-mono">{s.cost < 0 ? 'not known' : usd(s.cost)}</dd>{/each}
					<dt class="text-muted">It stops at</dt><dd class="font-mono">{usd(audio.limit)}</dd>
				</dl>
				<p class="mt-3 text-sm text-muted">The sound is sent to OpenRouter in pieces of 5 minutes. Nothing is kept there.</p>
			</div>
		{/if}
		{#if error || (way === 'audio' && !now.off && audio?.error)}<p class="mt-3 text-danger" role="alert">{error || audio?.error}</p>{/if}

		{#snippet foot()}
			{#if hasMore}<button type="button" class="mr-auto min-h-8 text-link underline underline-offset-2 max-md:basis-full max-md:text-left" aria-expanded={more}
				onclick={() => { more = !more; if (way === 'audio' && !audio?.presets.length) audio?.loadPresets(); }}>{more ? 'Fewer options' : 'More options'}</button>{/if}
			{#if way === 'translate' && plan.data && !one && !plan.starting}<button type="button" class="btn" disabled={plan.busy} onclick={async () => (await plan.discard()) && onclose()}>Discard the plan</button>
			{:else}<button type="button" class="btn md:border-transparent md:bg-transparent" onclick={closed}>Cancel</button>{/if}
			{#if way === 'files' && one}
				<label class="btn btn-main {busy ? 'pointer-events-none opacity-50' : ''}">{busy || 'Choose a file…'}<input type="file" accept={subtitleFiles} class="sr-only" disabled={!!busy} onchange={(e) => open(e.currentTarget.files?.[0])} /></label>
			{:else if way === 'files'}<button type="button" class="btn btn-main" disabled={!show} onclick={() => (importing = true)}>Choose files…</button>
			{:else}<button type="button" class="btn btn-main" disabled={!ready} onclick={start}>{label}</button>{/if}
		{/snippet}
	</Dialog>
{/if}
