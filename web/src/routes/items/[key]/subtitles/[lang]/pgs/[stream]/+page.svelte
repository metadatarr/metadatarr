<script lang="ts">
	import Screen from '#lib/components/Screen.svelte';
	import { page } from '$app/state';
	import { api, usd, type ImageLine, type PGSText, subtitlesHref } from '#lib/api.ts';
	import { langName } from '#lib/flags.ts';

	// Storyboard 02b (#104): the text AI read from a PGS track, each line next
	// to its picture; the lines the model wasn't sure of first. Fixing one is
	// optional: the text is used as the reference as it is. Nothing goes to Plex.
	const key = $derived(page.params.key ?? '');
	const lang = $derived(page.params.lang ?? '');
	const streamID = $derived(page.params.stream ?? '');
	const base = $derived(`/api/items/${key}/subtitles/pgs/${streamID}`);

	let pgs = $state<PGSText | null>(null);
	let title = $state('');
	let error = $state<string | null>(null);
	let filter = $state<'unsure' | 'all'>('unsure');
	let shown = $state(100);
	let edits = $state<Record<number, string>>({});
	let saving = $state<number | null>(null);

	async function load() {
		try {
			const [p, it] = await Promise.all([
				api<PGSText>('GET', base),
				api<{ item: { title: string } }>('GET', `/api/items/${key}`)
			]);
			pgs = p;
			title = it.item.title;
			if (!p.unsure) filter = 'all';
		} catch (e) {
			error = (e as Error).message;
		}
	}
	$effect(() => {
		if (key && streamID) load();
	});

	const lines = $derived(pgs?.text?.lines ?? []);
	const rows = $derived(lines.map((l, i) => ({ ...l, i })).filter((l) => filter === 'all' || !l.sure || l.fixed));
	const time = (ms: number) => {
		const s = Math.floor(ms / 1000);
		return `${String(Math.floor(s / 3600)).padStart(2, '0')}:${String(Math.floor(s / 60) % 60).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`;
	};

	async function save(l: ImageLine & { i: number }) {
		const text = edits[l.i];
		if (text === undefined || text === l.text) return;
		saving = l.i;
		try {
			const r = await api<{ line: ImageLine }>('PATCH', `${base}/lines/${l.i}`, { text });
			pgs!.text!.lines[l.i] = r.line;
			delete edits[l.i];
		} catch (e) {
			error = (e as Error).message;
		} finally {
			saving = null;
		}
	}

	// The text as an SRT file, to keep or use elsewhere.
	function download() {
		const stamp = (ms: number) =>
			`${time(ms)},${String(ms % 1000).padStart(3, '0')}`;
		const srt = lines.filter((l) => l.text).map((l, n) => `${n + 1}\n${stamp(l.start)} --> ${stamp(l.end)}\n${l.text}\n`).join('\n');
		const a = document.createElement('a');
		a.href = URL.createObjectURL(new Blob([srt], { type: 'application/x-subrip' }));
		a.download = `${title || 'subtitle'}.${pgs?.text?.lang || 'und'}.srt`;
		a.click();
		URL.revokeObjectURL(a.href);
	}
</script>

<svelte:head><title>{title ? `${title} · ` : ''}PGS text · Metadatarr</title></svelte:head>

<Screen title="Text read by AI" back={{ href: subtitlesHref(key, lang), label: 'Subtitles' }} wide>
{#if error}<p class="mt-4 text-sm text-danger">{error}</p>{/if}

{#if pgs && pgs.state !== 'ready'}
	<p class="mt-6 text-sm">This track's text hasn't been read yet. <a class="underline" href={subtitlesHref(key, lang)}>Read it from the subtitle page</a>.</p>
{:else if pgs?.text}
	<div class="mt-4 flex flex-wrap items-end justify-between gap-3">
		<div>
			<p class="text-sm text-muted">
				Reference · {langName(pgs.text.lang)} · PGS, read by AI · {lines.length.toLocaleString()} lines · {usd(pgs.text.cost)} · {pgs.text.model.split('/').pop()}
			</p>
			<h2 class="text-2xl">{title}: {langName(pgs.text.lang)} text is ready</h2>
		</div>
		<div class="flex flex-wrap gap-2">
			<button type="button" class="btn-sticker bg-card px-3 py-1.5 text-sm text-ink" onclick={download}>Download .srt</button>
			<a class="btn-sticker px-3 py-1.5 text-sm" href={subtitlesHref(key, lang)}>✦ Translate into {langName(lang)}</a>
		</div>
	</div>

	<div class="mt-4 flex flex-wrap items-center gap-2 text-sm" role="group" aria-label="Lines shown">
		<button type="button" class="rounded-full border border-line px-3 py-0.5 {filter === 'unsure' ? 'bg-danger-soft font-semibold' : 'bg-card'}"
			aria-pressed={filter === 'unsure'} onclick={() => (filter = 'unsure')}>{pgs.unsure ?? 0} to look at</button>
		<button type="button" class="rounded-full border border-line px-3 py-0.5 {filter === 'all' ? 'bg-select font-semibold' : 'bg-card'}"
			aria-pressed={filter === 'all'} onclick={() => (filter = 'all')}>All {lines.length.toLocaleString()}</button>
		<span class="text-muted">The model marks a caption it can't read for sure. Fixing one is optional: the reference is used as it is.</span>
	</div>

	<div class="mt-3 overflow-hidden card-sticker">
		<div class="hidden grid-cols-[5rem_minmax(0,20rem)_minmax(0,1fr)_7rem] gap-4 border-b border-line px-4 py-2 text-xs text-muted md:grid">
			<span>Time</span><span>Picture from the file</span><span>Text read</span><span></span>
		</div>
		{#each rows.slice(0, shown) as l (l.i)}
			<div class="grid gap-2 border-b border-line px-4 py-2 md:grid-cols-[5rem_minmax(0,20rem)_minmax(0,1fr)_7rem] md:items-center md:gap-4 {!l.sure ? 'bg-cherry/10' : ''}">
				<span class="font-mono text-xs">{time(l.start)}</span>
				<img src="{base}/pictures/{l.i}" alt="Caption {l.i + 1} as shown in the film" loading="lazy"
					class="max-h-14 max-w-full justify-self-start rounded border border-line bg-white" />
				<textarea rows="1" style="field-sizing:content" aria-label="Text of caption {l.i + 1}"
					class="input-sticker w-full resize-y px-2 py-1 font-mono text-sm {l.sure ? 'border-dashed' : ''}"
					value={edits[l.i] ?? l.text} oninput={(e) => (edits[l.i] = e.currentTarget.value)} onblur={() => save(l)}></textarea>
				<span class="text-xs {l.sure ? 'text-muted' : 'text-danger'}">
					{saving === l.i ? 'Saving…' : l.fixed ? 'Fixed by you' : !l.sure ? 'Not sure of a word' : !l.text ? 'No text' : ''}
				</span>
			</div>
		{:else}
			<p class="p-4 text-sm text-muted">Nothing to look at: the model was sure of every caption.</p>
		{/each}
	</div>
	{#if rows.length > shown}
		<button type="button" class="mt-3 btn-sticker bg-card px-3 py-1.5 text-sm text-ink" onclick={() => (shown += 200)}>Show more ({rows.length - shown} left)</button>
	{/if}
	<p class="mt-3 text-xs text-muted">The text is kept with the file (a new file in Plex is read again). It is never written to Plex unless you save it as a track yourself.</p>
{/if}
</Screen>
