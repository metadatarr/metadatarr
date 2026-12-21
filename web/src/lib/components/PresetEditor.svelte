<script lang="ts">
	import { api, aiSteps, usd, type AIModel, type AIPreset, type AIStep, type AIStepConfig } from '#lib/api.ts';
	import { stepNames } from '#lib/calls.ts';
	import ModelPicker from '#lib/components/ModelPicker.svelte';
	import { episodeCost, reviewOf } from '#lib/presets.ts';

	// One translation preset, saved as a whole. from: the preset it starts as.
	let { from, copy = false, base, onsaved, oncancel }: {
		from: AIPreset;
		copy?: boolean; // a new one
		base?: AIPreset; // the default one, to compare the price with
		onsaved: (name: string) => void;
		oncancel: () => void;
	} = $props();

	type Step = { model: string; reasoning: string };
	const all = (p: AIPreset) => p.steps as Record<string, AIStepConfig | undefined>;
	const step = (c?: AIStepConfig): Step => ({ model: c?.model ?? '', reasoning: c?.reasoning ?? '' });
	const start = () => {
		const s = all(from);
		const steps = Object.fromEntries(aiSteps.map((k) => [k, step(s[k])])) as Record<AIStep, Step>;
		// A step that is off keeps a model to come back to.
		for (const k of ['review', 'escalate'] as const) steps[k].model ||= steps.translate.model;
		return {
			name: copy ? `${from.name} (copy)` : from.name, is_default: !copy && from.is_default, batch: from.batch,
			review: reviewOf(from.steps), escalate: !!s.escalate?.model, steps,
			listen: s.listen?.model ?? '', correct: { ...step(s.correct), scope: s.correct?.scope === 'all' ? 'all' : 'doubtful' }
		};
	};
	let draft = $state(start());
	let saving = $state(false);
	let error = $state('');

	let models = $state.raw<AIModel[] | null | undefined>(undefined);
	let listeners = $state.raw<{ id: string; name: string; per_hour: number }[]>([]);
	api<{ models: AIModel[] | null }>('GET', '/api/ai/models?case=subtitle_translate').then((r) => (models = r.models)).catch(() => (models = null));
	api<{ models: typeof listeners }>('GET', '/api/ai/listen-models').then((r) => (listeners = r.models ?? [])).catch(() => {});

	const about: Record<AIStep, string> = {
		prepare: 'Reads the whole script once: who is who, who says tu or vous, recurring words. Every episode of the season uses it.',
		translate: 'Most of the price. A cheap model is enough.',
		review: 'Gives back only what it corrects. A strong model is worth it.',
		escalate: 'The few lines that are still too long, missing or not translated.'
	};
	const reviews = [
		{ value: 'off', label: 'Nothing. The cheapest' },
		{ value: 'doubtful', label: 'The doubtful lines: missing, not translated, too fast to read' },
		{ value: 'flagged', label: 'The doubtful lines and 1 line in 20' },
		{ value: 'all', label: 'Every line. The dearest, finds the most' }
	] as const;
	const thinking = [['', 'Usual thinking'], ['none', 'No thinking'], ['low', 'Thinks a little'], ['medium', 'Thinks more'], ['high', 'Thinks the most']];

	async function save() {
		saving = true;
		error = '';
		const steps: Record<string, AIStepConfig> = Object.fromEntries(aiSteps.map((k) => [k, { ...draft.steps[k] }]));
		if (draft.review === 'off') steps.review.model = '';
		else steps.review.scope = draft.review;
		if (!draft.escalate) steps.escalate.model = '';
		// Left out, these two get the usual models.
		if (draft.listen) steps.listen = { model: draft.listen, reasoning: '' };
		if (draft.correct.model) steps.correct = { ...draft.correct } as AIStepConfig;
		const body = { name: draft.name, is_default: draft.is_default, batch: draft.batch, steps };
		try {
			if (copy) await api('POST', '/api/ai/presets', body);
			else await api('PUT', `/api/ai/presets/${from.id}`, body);
			onsaved(draft.name);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			saving = false;
		}
	}
	const cost = $derived(copy ? undefined : from.estimate);
</script>

{#snippet think(s: Step, label: string)}
	<select class="field max-md:flex-1" aria-label={label} bind:value={s.reasoning} disabled={!s.model}>{#each thinking as [v, l] (v)}<option value={v}>{l}</option>{/each}</select>
{/snippet}
{#snippet line(title: string, text: string, controls: import('svelte').Snippet)}
	<div class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3"><div class="min-w-0 flex-1 basis-60"><b class="font-semibold">{title}</b><p class="text-sm text-muted">{text}</p></div>
		<div class="flex flex-wrap items-center gap-2 max-md:w-full">{@render controls()}</div></div>
{/snippet}

<form onsubmit={(e) => { e.preventDefault(); save(); }}>
	<div class="flex flex-wrap items-end gap-x-6 gap-y-3">
		<label class="text-sm text-muted">Name<input class="field mt-1 block w-72 max-w-full text-ink" maxlength="40" required bind:value={draft.name} /></label>
		<label class="flex min-h-9 items-center gap-2.5"><input type="checkbox" bind:checked={draft.is_default} disabled={!copy && from.is_default} />Use it for every show without its own</label>
	</div>
	{#if cost}
		<p class="mt-3">About <b class="font-mono font-semibold">{usd(episodeCost(from)!)}</b> an episode of 600 lines, as it is saved now.
			<span class="text-sm text-muted">{usd(cost.cost)} at once, {usd(cost.batch_cost)} at the batch price, and {usd(from.batch ? cost.bible_batch : cost.bible)} more for the first episode of a season.{base?.estimate && base.id !== from.id && cost.cost > base.estimate.cost * 1.5 ? ` About ${Math.round(cost.cost / base.estimate.cost)} times ${base.name}.` : ''} Save to see the price of a change.</span></p>
	{/if}

	<section class="panel mt-4 divide-y divide-line" aria-labelledby="steps-title">
		<h2 id="steps-title" class="px-4 py-2.5 text-base">The steps of a translation</h2>
		{#each aiSteps as s (s)}
			{@const off = (s === 'review' && draft.review === 'off') || (s === 'escalate' && !draft.escalate)}
			{#snippet controls()}
				{#if s === 'escalate'}<select class="field max-md:flex-1" aria-label="{stepNames[s]}, on or off" value={draft.escalate ? 'on' : 'off'} onchange={(e) => (draft.escalate = e.currentTarget.value === 'on')}><option value="on">On</option><option value="off">Off</option></select>{/if}
				{#if !off}
					<ModelPicker class="w-60 max-md:w-full" value={draft.steps[s].model} {models} label="{stepNames[s]}, model" batch={draft.batch} none={s === 'prepare' ? { value: '', label: 'Off' } : undefined} onpick={(v) => (draft.steps[s].model = v)} />
					{@render think(draft.steps[s], `${stepNames[s]}, thinking`)}
				{/if}
			{/snippet}
			{@render line(stepNames[s], about[s], controls)}
			{#if s === 'translate'}
				<fieldset class="px-4 py-3"><legend class="float-left mb-1 w-full font-semibold">What is read again after that</legend>
					{#each reviews as r (r.value)}<label class="flex min-h-9 w-full items-center gap-2.5 max-md:min-h-11"><input type="radio" name="review" value={r.value} bind:group={draft.review} />{r.label}</label>{/each}
				</fieldset>
			{/if}
		{/each}
		<label class="flex items-start gap-2.5 px-4 py-3"><input type="checkbox" class="mt-0.5" bind:checked={draft.batch} />
			<span><b class="font-semibold">Use the batch price</b><span class="block text-sm text-muted">About half the price. Usually takes minutes, at most a day. Only models that offer it can be chosen.</span></span></label>
	</section>

	<section class="panel mt-4 divide-y divide-line" aria-labelledby="audio-title">
		<h2 id="audio-title" class="px-4 py-2.5 text-base">When the subtitle is made from the audio</h2>
		{#snippet listen()}<select class="field w-72 max-md:w-full" aria-label="{stepNames.listen}, model" bind:value={draft.listen}><option value="">The usual one (Whisper large v3)</option>
			{#each listeners as m (m.id)}<option value={m.id}>{m.name}{m.per_hour >= 0 ? `, $${m.per_hour.toFixed(3)} an hour` : ''}</option>{/each}
			{#if draft.listen && !listeners.some((m) => m.id === draft.listen)}<option value={draft.listen}>{draft.listen}</option>{/if}</select>{/snippet}
		{@render line(stepNames.listen, 'Turns speech into lines.', listen)}
		{#snippet correct()}
			<ModelPicker class="w-60 max-md:w-full" value={draft.correct.model} {models} label="{stepNames.correct}, model" batch={draft.batch} none={{ value: '', label: 'The usual one' }} onpick={(v) => (draft.correct.model = v)} />
			{#if draft.correct.model}{@render think(draft.correct, `${stepNames.correct}, thinking`)}
				<select class="field max-md:flex-1" aria-label="{stepNames.correct}, lines read" bind:value={draft.correct.scope}><option value="doubtful">Doubtful lines</option><option value="all">Every line</option></select>{/if}
		{/snippet}
		{@render line(stepNames.correct, 'Names from the cast first, then lines that make no sense.', correct)}
	</section>

	<p class="mt-3 text-sm text-muted">Thinking is billed as text written. A change applies to the next translations; those already started keep the preset as it was.</p>
	{#if error}<p class="mt-3 text-danger" role="alert">Not saved: {error}</p>{/if}
	<div class="mt-4 flex flex-wrap gap-2">
		<button type="submit" class="btn btn-main" disabled={saving || !draft.name.trim() || !draft.steps.translate.model}>{saving ? 'Saving…' : 'Save the preset'}</button>
		<button type="button" class="btn" onclick={oncancel}>Cancel</button>
	</div>
</form>
