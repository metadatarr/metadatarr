<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';
	import { api, usd, type AIJob, type AIPreset, type AudioEstimate } from '#lib/api.ts';
	import { langName } from '#lib/flags.ts';

	// Subtitles generated from the audio (#239, storyboard page 19, board 19b): Plex's transcoder
	// gives the audio, a speech-to-text model writes it down (Listen), a model corrects the names
	// (Correct), then the usual translation, the AI checks and the write. An item only, never a batch.
	loadChecksMin();
	let { itemKey, lang, title, onclose }: { itemKey: string; lang: string; title: string; onclose: () => void } = $props();
	const base = $derived(`/api/items/${itemKey}/subtitles`);

	let est = $state<AudioEstimate | null>(null);
	let presets = $state<AIPreset[]>([]);
	let error = $state<string | null>(null);
	let busy = $state(false);
	let pricing = $state(true);
	let stream = $state(0);
	let preset = $state(0);
	let makeTarget = $state(true);
	let makeAudio = $state(false);
	let reviewAll = $state(false);

	const outputs = $derived([...(makeTarget ? ['target'] : []), ...(makeAudio && !est?.same_language ? ['audio'] : [])]);
	let lastKey = '';
	async function price() {
		const k = [stream, preset, makeTarget, makeAudio].join();
		if (k === lastKey) return; // the server's own picks changed the selects: already priced
		lastKey = k;
		pricing = true;
		error = null;
		try {
			const q = new URLSearchParams({ source: 'audio', lang, audio_stream: String(stream), preset: String(preset) });
			if (outputs.length) q.set('outputs', outputs.join(','));
			est = await api<AudioEstimate>('GET', `${base}/translate?${q}`);
			// The server's picks (original-language track, the item's preset) fill the selects once.
			if (stream !== est.audio.stream || (est.preset && preset !== est.preset.id)) {
				stream = est.audio.stream;
				if (est.preset) preset = est.preset.id;
				lastKey = [stream, preset, makeTarget, makeAudio].join();
			}
		} catch (e) {
			error = (e as Error).message;
		} finally {
			pricing = false;
		}
	}
	$effect(() => {
		// First reading, then each change of track, preset or outputs.
		void [stream, preset, makeTarget, makeAudio];
		untrack(price);
	});
	api<{ presets: AIPreset[] }>('GET', '/api/ai/presets').then((x) => (presets = x.presets)).catch(() => {});

	const cost = $derived(est?.estimate.cost ?? 0);
	const limit = $derived(Math.max(0.01, Math.ceil(cost * 1.25 * 100) / 100));
	const minutes = $derived(Math.round((est?.audio.seconds ?? 0) / 60));
	const trackLabel = (t: AudioEstimate['audio']['tracks'][number]) =>
		[langName(t.language) || t.language || '?', t.channels ? (t.channels > 2 ? `${t.channels - 1}.1` : t.channels === 2 ? 'stereo' : 'mono') : '', t.default ? 'default' : '']
			.filter(Boolean)
			.join(' · ');
	const stepLabel: Record<string, string> = { listen: '✦ Listen', correct: '✦ Correct', prepare: 'Prepare', translate: 'Translate', review: 'Review', escalate: 'Escalate' };

	async function start() {
		busy = true;
		error = null;
		try {
			const r = await api<{ job: AIJob }>('POST', `${base}/translate`, {
				source: 'audio', lang, audio_stream: stream, version: est?.audio.version ?? 0, outputs, preset,
				mode: est?.mode ?? 'batch', auto_write: !reviewAll
			});
			await goto(`/jobs/${r.job.id}`);
		} catch (e) {
			error = (e as Error).message;
			busy = false;
		}
	}
</script>

<div class="text-sm text-ink">
	<div class="flex flex-wrap items-center gap-2">
		<h2 id="audio-title" class="font-semibold">✦ From the audio · {title}</h2>
	</div>
	<ol class="mt-2 flex flex-wrap gap-x-1 gap-y-1 text-xs" aria-label="Steps">
		{#each ['Plan', '✦ Listen', '✦ Correct', ...(est?.same_language ? [] : ['Translate']), '✦ AI checks', 'Write'] as s, i (s)}
			<li class="rounded-full border-2 border-line px-2 py-0.5 {i === 0 ? 'bg-sky' : 'bg-paper'}">{s}</li>
		{/each}
	</ol>
	{#if error}<p class="mt-2 text-danger" role="alert">{error}</p>{/if}
	{#if !est}
		<p class="mt-3 text-muted" role="status">{pricing ? 'Reading the audio tracks from Plex…' : ''}</p>
	{:else}
		<div class="mt-3 grid gap-3 sm:grid-cols-2">
			<label class="block">
				<span class="text-xs font-semibold text-muted">Audio track</span>
				<select class="input-sticker mt-0.5 w-full px-2 py-1" bind:value={stream} disabled={busy}>
					{#each est.audio.tracks as t (t.id)}<option value={t.id}>{trackLabel(t)}</option>{/each}
				</select>
			</label>
			<label class="block">
				<span class="text-xs font-semibold text-muted">Preset</span>
				<select class="input-sticker mt-0.5 w-full px-2 py-1" bind:value={preset} disabled={busy}>
					{#if est.preset && !presets.some((p) => p.id === est?.preset?.id)}<option value={est.preset.id}>{est.preset.name}</option>{/if}
					{#each presets as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
				</select>
			</label>
		</div>
		<fieldset class="mt-3">
			<legend class="text-xs font-semibold text-muted">Make</legend>
			<label class="mt-1 flex items-center gap-2"><input type="checkbox" bind:checked={makeTarget} disabled={busy} /> {langName(lang)} subtitle</label>
			{#if !est.same_language}
				<label class="mt-1 flex items-center gap-2"><input type="checkbox" bind:checked={makeAudio} disabled={busy} /> {langName(est.audio.language)} subtitle (what is said)</label>
			{/if}
		</fieldset>
		<ul class="mt-3 divide-y divide-line/20 border-y-2 border-line text-xs" aria-label="Cost">
			{#each est.estimate.steps as st (st.step)}
				<li class="flex flex-wrap items-baseline justify-between gap-x-3 py-1.5">
					<span><b>{stepLabel[st.step] ?? st.step}</b> <span class="font-mono text-muted [overflow-wrap:anywhere]">{st.model}</span>
						{#if st.step === 'listen'}<span class="text-muted">· {minutes} min</span>{/if}</span>
					<b>{st.cost < 0 ? 'price unknown' : usd(st.cost)}</b>
				</li>
			{/each}
			<li class="flex justify-between py-1.5 font-semibold"><span>Total</span><span>about {usd(cost)}</span></li>
		</ul>
		<p class="mt-2 rounded-lg bg-sun/30 p-2 text-xs">
			Each subtitle whose AI checks score is {checksMin.value ?? 85} or more goes to Plex, marked “Made from the audio by AI”.
			The others wait in Review.
		</p>
		<label class="mt-2 flex items-center gap-2 text-xs"><input type="checkbox" bind:checked={reviewAll} disabled={busy} /> Send every one to Review instead</label>
		<p class="mt-2 text-xs text-muted">Plex reads the audio and sends it to OpenRouter in 5-minute pieces. Nothing is kept there.</p>
		<div class="mt-3 flex flex-wrap items-center gap-2">
			<button type="button" class="btn-sticker px-3 py-1 font-semibold" disabled={busy || pricing || !outputs.length} onclick={start}>
				{busy ? 'Starting…' : `Start · up to ${usd(limit)}`}
			</button>
			<button type="button" class="btn-sticker bg-card px-3 py-1" onclick={onclose}>Close</button>
		</div>
	{/if}
</div>
