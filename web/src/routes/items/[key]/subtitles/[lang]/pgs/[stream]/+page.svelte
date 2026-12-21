<script lang="ts">
	import Screen from '#lib/components/Screen.svelte';
	import { page } from '$app/state';
	import { api, usd, type ImageLine, type PGSText, subtitlesHref } from '#lib/api.ts';
	import GetSubtitles from '#lib/components/GetSubtitles.svelte';
	import { langName } from '#lib/flags.ts';
	import { clock } from '#lib/review.ts';

	// The text AI read from picture subtitles (#104), each line beside its picture,
	// those it was not sure of first.
	const key = $derived(page.params.key ?? '');
	const lang = $derived(page.params.lang ?? '');
	const streamID = $derived(page.params.stream ?? '');
	const base = $derived(`/api/items/${key}/subtitles/pgs/${streamID}`);

	let pgs = $state<PGSText | null>(null);
	let title = $state('');
	let error = $state('');
	let translating = $state(false);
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
		const stamp = (ms: number) => `${clock(ms)},${String(ms % 1000).padStart(3, '0')}`;
		const srt = lines.filter((l) => l.text).map((l, n) => `${n + 1}\n${stamp(l.start)} --> ${stamp(l.end)}\n${l.text}\n`).join('\n');
		const a = document.createElement('a');
		a.href = URL.createObjectURL(new Blob([srt], { type: 'application/x-subrip' }));
		a.download = `${title || 'subtitle'}.${pgs?.text?.lang || 'und'}.srt`;
		a.click();
		URL.revokeObjectURL(a.href);
	}
</script>

<svelte:head><title>Text read by AI{title ? ` · ${title}` : ''} · Metadatarr</title></svelte:head>

{#snippet actions()}
	{#if pgs?.text}<button type="button" class="btn" onclick={download}>Download the .srt file</button>
		<button type="button" class="btn btn-main" onclick={() => (translating = true)}>Translate to {langName(lang)}…</button>{/if}
{/snippet}

<Screen title={pgs?.text ? `${langName(pgs.text.lang)} text read by AI` : 'Text read by AI'} sub={title} back={{ href: subtitlesHref(key, lang), label: 'Subtitles' }} flush {actions}>
	{#if error}<p class="px-4 py-3 text-danger" role="alert">{error}</p>{/if}
	{#if pgs && !pgs.text}
		<p class="p-4 text-muted">It has not been read yet. <a class="text-link underline underline-offset-2" href={subtitlesHref(key, lang)}>Read it from the Subtitles tab</a></p>
	{:else if pgs?.text}
		<div class="flex flex-wrap items-center gap-3 border-b border-line px-4 py-3">
			<p class="min-w-0 flex-1 basis-72 text-muted">{pgs.unsure ? 'AI was not sure of some lines. Correct them if you like: the text is used as it is.' : 'AI was sure of every line.'} It cost {usd(pgs.text.cost)}. Nothing here goes to Plex.</p>
			{#each [{ v: 'unsure' as const, label: 'To look at', n: pgs.unsure ?? 0 }, { v: 'all' as const, label: 'All', n: lines.length }] as f (f.v)}
				<button type="button" aria-pressed={filter === f.v} class="btn {filter === f.v ? 'border-muted bg-select' : 'font-normal'}" onclick={() => (filter = f.v)}>{f.label} <span class="font-normal text-muted">{f.n.toLocaleString()}</span></button>
			{/each}
		</div>
		<ul class="divide-y divide-line border-b border-line">
			{#each rows.slice(0, shown) as l (l.i)}
				<li class="grid gap-2 px-4 py-2.5 md:grid-cols-[5rem_minmax(0,20rem)_minmax(0,1fr)_8rem] md:items-center md:gap-4">
					<span class="font-mono text-sm text-muted">{clock(l.start)}</span>
					<img src="{base}/pictures/{l.i}" alt="Line {l.i + 1} as in the video" loading="lazy" class="max-h-14 max-w-full justify-self-start rounded bg-white" />
					<textarea rows="1" aria-label="Text of line {l.i + 1}" class="field w-full resize-none py-1.5 [field-sizing:content]" value={edits[l.i] ?? l.text} oninput={(e) => (edits[l.i] = e.currentTarget.value)} onblur={() => save(l)}></textarea>
					<span class="text-sm {l.sure ? 'text-muted' : 'text-warn'}">{saving === l.i ? 'Saving…' : l.fixed ? 'Corrected by you' : !l.sure ? 'Not sure' : !l.text ? 'No text' : ''}</span>
				</li>
			{:else}<li class="p-4 text-muted">Nothing to look at.</li>{/each}
		</ul>
		{#if rows.length > shown}<button type="button" class="btn m-4" onclick={() => (shown += 200)}>Show more, {(rows.length - shown).toLocaleString()} left</button>{/if}
	{:else if !error}<p class="p-4 text-muted">Loading…</p>{/if}
</Screen>
{#if translating}<GetSubtitles items={[{ rating_key: key, lang, state: 'missing', label: title }]} way="translate" onclose={() => (translating = false)} />{/if}
