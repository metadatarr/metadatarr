<script lang="ts">
	import { onDestroy, untrack } from 'svelte';
	import { goto, replaceState } from '$app/navigation';
	import { page } from '$app/state';
	import { api, editorHref, episodeCode, isAISource, isAudioSource, type HistoryEvent, type ItemDetail, type SubtitleDraft, type SubtitleInfo, type SubtitleScores, type SubtitleStream } from '#lib/api.ts';
	import { loadSubtitles } from '#lib/catalog.svelte.ts';
	import { checksMin } from '#lib/checksMin.svelte.ts';
	import CheckLines from '#lib/components/CheckLines.svelte';
	import Dialog from '#lib/components/Dialog.svelte';
	import DriftChart from '#lib/components/DriftChart.svelte';
	import GetSubtitles, { type Way } from '#lib/components/GetSubtitles.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Menu from '#lib/components/Menu.svelte';
	import PgsText from '#lib/components/PgsText.svelte';
	import SearchByHand from '#lib/components/SearchByHand.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import SubtitleNeeds from '#lib/components/SubtitleNeeds.svelte';
	import TrackLines from '#lib/components/TrackLines.svelte';
	import { langName } from '#lib/flags.ts';
	import { nounOf, titleOf } from '#lib/item.ts';
	import type { Status, Sub } from '#lib/library.ts';
	import { replace } from '#lib/nav.svelte.ts';
	import { draftFrom, makeDraft, trackKind, trackOf, type DraftFrom, type Wanted } from '#lib/subtitles.ts';
	import { ago } from '#lib/time.ts';

	// The subtitles of a film or an episode (storyboard 22b, 22l): what is wrong and
	// the button that fixes it, how late the track is, then every track Plex has.
	let { item, lang, sub, onhistory }: {
		item: ItemDetail;
		lang: string;
		sub?: Sub; // its state in the Library, when it is the library's language
		onhistory: () => void;
	} = $props();

	const key = $derived(item.rating_key);
	const base = $derived(`/api/items/${key}/subtitles`);
	const name = $derived(langName(lang));
	const noun = $derived(nounOf(item));
	const label = $derived(item.show ? `${item.show.title} ${episodeCode(item)}` : titleOf(item));

	let info = $state.raw<SubtitleInfo | null>(null);
	let fits = $state.raw<SubtitleScores | null>(null);
	let events = $state.raw<HistoryEvent[]>([]);
	let error = $state('');
	let busy = $state('');
	let alive = true;
	let timer: ReturnType<typeof setTimeout> | undefined;
	onDestroy(() => {
		alive = false;
		clearTimeout(timer);
	});
	async function load() {
		clearTimeout(timer);
		try {
			const got = await api<SubtitleInfo>('GET', `${base}?lang=${lang}`);
			if (!alive) return;
			info = got;
			// A track inside the video file is read whole the first time.
			if (got.streams.some((s) => s.reading !== undefined)) timer = setTimeout(load, 3000);
			else loadFits();
		} catch (e) {
			error = (e as Error).message;
		}
		api<{ events: HistoryEvent[] }>('GET', `/api/items/${key}/history`).then((r) => alive && (events = r.events.filter((x) => !x.lang || x.lang === lang).slice(0, 4))).catch(() => {});
	}
	async function loadFits() {
		if (!reference || !own.length) return void (fits = null);
		fits = await api<SubtitleScores>('GET', `${base}/scores?lang=${lang}&reference=${reference.id}`).catch(() => null);
	}
	// From a job: ?get= opens the dialog on a way, ?find=hand the search, ?try= uses a result. ?draft= is an old link to the editor.
	$effect(() => {
		const q = new URLSearchParams(location.search);
		untrack(() => {
			const draft = q.get('draft'), chosen = q.get('try'), way = q.get('get');
			if (draft) return void replace(editorHref(key, lang, draft));
			if (q.get('find') || chosen || way) {
				q.delete('find');
				q.delete('try');
				q.delete('get');
				replaceState(`?${q}`, page.state);
				if (chosen) edit({ candidate: chosen }, 'Reading the file…');
				else if (way) return void load().then(() => (getting = { way: way as Way }));
				else searching = true;
			}
			load();
		});
	});

	// ---- Tracks
	const versions = $derived(info?.versions ?? []);
	let version = $state(0);
	const tracks = $derived((info?.streams ?? []).filter((s) => versions.length < 2 || versions[version].part_ids.includes(s.part_id)));
	const isOwn = (s: SubtitleStream) => s.language === lang;
	const usable = $derived((info?.streams ?? []).filter((s) => s.readable && !isOwn(s)));
	let refPick = $state(0);
	const reference = $derived(usable.find((s) => s.id === (refPick || info?.reference_id)));
	const own = $derived(tracks.filter((s) => s.kind === 'external' && isOwn(s)));
	// The one the Library measured, else the one Plex plays, else the best.
	const main = $derived(own.find((s) => s.id === sub?.row.check?.stream_id) ?? own.find((s) => s.selected && !s.forced) ?? own.filter((s) => !s.forced).toSorted((a, b) => (scoreOf(b) ?? 0) - (scoreOf(a) ?? 0) || b.id - a.id)[0]);
	const scoreOf = (s: SubtitleStream) => fits?.scores[s.id];
	const poor = (s: SubtitleStream) => (scoreOf(s) ?? 100) < (info?.threshold ?? 80);
	const draftOf = (s: SubtitleStream) => info?.drafts.find((d) => d.saved_at && d.plex_stream_id === s.id);
	const waiting = $derived((info?.drafts ?? []).filter((d) => !d.saved_at && !own.some((s) => s.id === trackOf(d))));
	const unread = $derived(own.map((s) => ({ s, d: draftOf(s) })).find((x) => x.d?.written_by === 'ai_checks' && !x.d.checked_at));
	function madeBy(s: SubtitleStream): string {
		const d = draftOf(s);
		if (!d) return s.title && s.title !== name ? s.title : '';
		return `${isAudioSource(d.source) ? 'Made from the audio by AI' : isAISource(d.source) ? 'Translated by AI' : 'Found file'}${d.written_by === 'ai_checks' ? `, scored ${d.ai_score}` : ''}`;
	}
	// A track made from the audio is timed on it: it needs no other subtitle to compare with.
	const fromAudio = (s: SubtitleStream) => isAudioSource(draftOf(s)?.source ?? '');
	function chipOf(s: SubtitleStream): Status | null {
		if (s.reading !== undefined) return { tone: 'run', label: `Reading the file, ${s.reading} %` };
		if (s.id === reference?.id) return { tone: 'neutral', label: 'Used for timing' };
		if (!isOwn(s)) return s.kind === 'image' || s.timing_only ? { tone: 'neutral', label: 'Image subtitles' } : null;
		if (s.kind !== 'external') return { tone: 'ok', label: 'Part of the video' };
		if (info?.validated === s.id) return { tone: 'ok', label: 'Checked by you' };
		if (!reference && fromAudio(s)) return { tone: 'ok', label: 'Timed on the audio' };
		if (scoreOf(s) === undefined) return { tone: 'neutral', label: reference ? 'Not measured' : 'Not compared' };
		return poor(s) ? { tone: 'warn', label: 'Out of sync' } : { tone: 'ok', label: 'In sync' };
	}
	const drift = $derived(main ? fits?.drift[main.id] : undefined);
	const points = $derived(drift?.points ?? []);
	const worst = $derived(points.reduce((m, p) => (Math.abs(p.late) > Math.abs(m) ? p.late : m), 0));
	const steady = $derived(points.every((p) => Math.abs(p.late - worst) < 300));
	const fixable = $derived(!!main && poor(main) && !!drift && drift.aligned >= (info?.threshold ?? 80));

	// ---- Actions
	async function run(doing: string, what: () => Promise<unknown>) {
		busy = doing;
		error = '';
		try {
			await what();
		} catch (e) {
			if (alive) error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	const refresh = () => {
		loadSubtitles().catch(() => {}); // only the state in the lists
		return load();
	};
	const edit = (from: DraftFrom, doing: string) => run(doing, async () => {
		const v = await makeDraft(key, lang, from, refPick);
		await goto(editorHref(key, lang, v.draft.id));
	});
	// The draft a track was edited in is opened again; else one is made, lined up with the other subtitle.
	function openTrack(s: SubtitleStream) {
		const d = info?.drafts.find((x) => x.plex_stream_id === s.id || (!x.plex_stream_id && x.source === `Plex track #${s.id}`));
		if (d) goto(editorHref(key, lang, d.id));
		else edit({ stream: s.id }, 'Lining it up…');
	}
	const measure = () => run('Measuring…', async () => {
		await api('POST', `${base}/sync`);
		await refresh();
	});
	const right = (s: SubtitleStream) => run('Saving…', async () => {
		await api('POST', `${base}/validated`, { lang, stream: s.id });
		await refresh();
	});
	const keep = (d: SubtitleDraft) => run('Saving…', async () => {
		await api('POST', `${base}/drafts/${d.id}/keep`);
		await refresh();
	});
	let getting = $state<{ way?: Way } | null>(null);
	let searching = $state(false);
	let checking = $state(false);
	let reading = $state.raw<SubtitleStream | null>(null);
	let pictures = $state.raw<SubtitleStream | null>(null);
	let deleting = $state.raw<{ s?: SubtitleStream; d?: SubtitleDraft } | null>(null);
	let deleteError = $state('');
	async function remove() {
		const { s, d } = deleting!;
		deleteError = '';
		try {
			busy = 'Deleting…';
			await api('DELETE', s ? `${base}/streams/${s.id}` : `${base}/drafts/${d!.id}`);
			deleting = null;
			refresh();
		} catch (e) {
			deleteError = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	const wanted = $derived<Wanted>({ rating_key: key, lang, label, state: sub?.row.state ?? (usable.length ? 'missing' : 'missing_no_ref') });

	// ---- What is wrong, in one sentence, with the button that fixes it
	type Act = { label: string; href?: string; run?: () => void };
	type Say = { title: string; why: string; act?: Act; other?: Act };
	const get = (text: string): Act => ({ label: text, run: () => (getting = {}) });
	const say = $derived.by<Say>(() => {
		const other = reference ? langName(reference.language) : 'other';
		const by = `${(Math.abs(worst) / 1000).toFixed(1)} s`;
		const embedded = tracks.some((s) => s.kind !== 'external' && isOwn(s) && !s.forced);
		const has = !!main || embedded;
		const work = sub?.row.work;
		if (sub?.state === 'review' && work?.draft_id) return { title: `A ${name} subtitle waits for you`, why: 'Check it, then write it to Plex.', act: { label: 'Check it', href: `/review?draft=${encodeURIComponent(work.draft_id)}` } };
		if (sub?.state === 'progress') return { title: `A ${name} subtitle is on its way`, why: 'You can leave this page.', act: { label: 'See the job', href: work?.job_id ? `/jobs/${work.job_id}` : '/jobs/find' } };
		if (!has && !usable.length) return { title: `There is no ${name} subtitle`, why: 'And no other one to line it up with or to translate. AI can make one from the audio, or you can pick a file.', act: get('Get one…') };
		if (!has) return { title: tracks.some(isOwn) ? `Only the signs and foreign lines are in ${name}` : `There is no ${name} subtitle`, why: `We can find one, translate the ${other} one, or make it from the audio.`, act: get('Get one…') };
		if (!main || (embedded && poor(main))) return { title: `${name} is part of the video file`, why: `So it is in sync.${main ? ` The other ${name} track is not: you can delete it.` : ''}` };
		const another = get('Get another…');
		if (!reference) {
			if (info?.validated === main.id) return { title: `You checked the ${name} subtitle`, why: 'There is no other subtitle to compare its timing with.', other: another };
			if (fromAudio(main)) return { title: `The ${name} subtitle was made from the audio`, why: 'So its timing follows what is said.', other: another };
			return { title: 'Its timing was not compared', why: `Plex has no other subtitle for this ${noun}. Watch a few lines, then say if it is right.`, act: { label: 'It is right', run: () => right(main!) }, other: another };
		}
		if (scoreOf(main) === undefined) return fits ? { title: `The ${name} subtitle could not be read`, why: 'Plex did not give its lines. Measure it again, or get another one.', act: { label: 'Measure it again', run: measure }, other: another } : { title: `Comparing ${name} with the ${other} subtitle…`, why: 'This takes a few seconds.' };
		if (poor(main) && fixable) return { title: Math.abs(worst) < 100 ? `${name} is out of sync` : `${name} appears ${steady ? '' : 'up to '}${by} ${worst < 0 ? 'early' : 'late'}`, why: `We can line it up with the ${other} subtitle. You check the result before it goes to Plex.`, act: { label: 'Fix the timing', run: () => openTrack(main!) }, other: another };
		if (poor(main)) return { title: `${name} does not fit this ${noun}`, why: `Its lines and the ${other} ones are not at the same moments. It may be made for another version.`, act: another };
		if (sub?.state === 'low') return { title: 'Some lines may be wrong', why: `Its timing is good, but AI scored it ${sub.row.ai_check?.score}, under ${checksMin.value}.`, act: another, other: { label: 'Look at the lines', run: () => openTrack(main!) } };
		return { title: `The ${name} subtitle is in sync`, why: `Compared with the ${other} one${sub?.row.ai_check ? `, and scored ${sub.row.ai_check.score} by AI` : ''}.`, other: another };
	});
	const menu = 'block w-full rounded-md px-2.5 py-1.5 text-left hover:bg-subtle max-md:min-h-11';
</script>

{#snippet act(a: Act, cls = '')}
	{#if a.href}<a href={a.href} class="btn {cls}">{a.label}</a>{:else}<button type="button" class="btn {cls}" disabled={!!busy} onclick={a.run}>{a.label}</button>{/if}
{/snippet}
{#snippet title(id: string, text: string)}<h3 {id} class="border-b border-line px-4 py-2.5 text-lg">{text}</h3>{/snippet}

<div class="grid gap-4 @5xl:grid-cols-[minmax(0,1fr)_280px]">
	<div class="flex min-w-0 flex-col gap-4">
		{#if error}<p class="rounded-lg bg-danger-soft px-3 py-2 text-danger" role="alert">{error}</p>{/if}
		{#if !info}{#if !error}<p class="text-muted">Loading…</p>{/if}
		{:else}
			<section class="panel flex flex-wrap items-center gap-x-4 gap-y-3 px-4 py-3.5" aria-label="What to do">
				<div class="min-w-0 flex-1 basis-60"><h3 class="text-lg">{say.title}</h3><p class="text-muted">{busy || say.why}</p></div>
				<div class="flex flex-wrap gap-2.5">
					{#if say.act}{@render act(say.act, 'btn-main')}{/if}
					{#if say.other}{@render act(say.other)}{/if}
					<Menu width="w-72">
						{#snippet button()}<Icon name="more" size={16} />More{/snippet}
						{#if main && reference}<button type="button" class={menu} onclick={() => (checking = true)}>Check the lines with AI…<span class="block text-xs text-muted">Gives a score, usually well under $0.01</span></button>{/if}
						<button type="button" class={menu} onclick={() => (searching = true)}>Search by hand…</button>
						{#if reference}<button type="button" class={menu} disabled={!!busy} onclick={() => edit({ blank: true }, 'Opening the editor…')}>Write it by hand<span class="block text-xs text-muted">Beside the {langName(reference.language)} lines, at their times</span></button>{/if}
						{#if main?.can_auto_sync}<button type="button" class={menu} disabled={!!busy} onclick={() => edit({ stream: main!.id, plexSync: true }, 'Plex is lining it up…')}>Let Plex fix the timing<span class="block text-xs text-muted">From the voices in the audio</span></button>{/if}
						{#if main && reference && sub}<button type="button" class={menu} disabled={!!busy} onclick={measure}>Measure the sync again</button>{/if}
						{#if main && !reference && info.validated !== main.id}<button type="button" class={menu} onclick={() => openTrack(main!)}>Open it in the editor</button>{/if}
						{#if main}<button type="button" class={menu} onclick={() => (deleting = { s: main })}>Delete the {name} track…</button>{/if}
					</Menu>
				</div>
			</section>
			{#if unread}
				<section class="panel flex flex-wrap items-center gap-x-4 gap-y-3 px-4 py-3.5" aria-label="Written for you">
					<div class="min-w-0 flex-1 basis-60"><h3 class="text-lg">Written to Plex for you, score {unread.d!.ai_score}</h3><p class="text-muted">You have not looked at it yet. {ago(unread.d!.saved_at)}, {unread.d!.source}.</p></div>
					<div class="flex flex-wrap gap-2.5">
						{@render act({ label: 'It is right', run: () => keep(unread!.d!) })}
						{@render act({ label: 'Look at it', run: () => openTrack(unread!.s) })}
					</div>
				</section>
			{/if}
			{#if fixable && points.length > 1 && Math.abs(worst) >= 300}
				<section class="panel" aria-labelledby="drift-title">
					{@render title('drift-title', `How late the ${name} track is, over the ${noun}`)}
					<div class="px-3 py-3"><DriftChart {points} label="How late the {name} track is" /></div>
				</section>
			{/if}
			<section class="panel" aria-labelledby="tracks-title">
				{@render title('tracks-title', 'Tracks')}
				{#if versions.length > 1}
					<div class="flex flex-wrap gap-2 border-b border-line px-4 py-2.5" role="group" aria-label="Version of the video">
						{#each versions as v, i (i)}<button type="button" class="btn {i === version ? 'border-muted bg-select' : 'font-normal'}" aria-pressed={i === version} title={v.file} onclick={() => ((version = i), loadFits())}>{v.resolution || `Version ${i + 1}`}</button>{/each}
						<p class="w-full truncate text-sm text-muted" title={versions[version].file}>{versions[version].file}</p>
					</div>
				{/if}
				<ul class="divide-y divide-line">
					{#each tracks as s (s.id)}
						{@const chip = chipOf(s)}
						{@const score = isOwn(s) ? scoreOf(s) : undefined}
						<li class="flex flex-wrap items-center gap-x-4 gap-y-1.5 px-4 py-2">
							<div class="min-w-0 flex-1 basis-40"><b class="font-semibold">{s.language ? langName(s.language) : 'Unknown language'}</b>{#if s.selected}<span class="ml-2 text-sm text-muted">Plex plays it</span>{/if}
								<p class="text-sm [overflow-wrap:anywhere] text-muted">{[trackKind(s), madeBy(s)].filter(Boolean).join(' · ')}</p></div>
							{#if score !== undefined}<span class="font-mono text-sm" title="Sync">{score} %</span>{/if}
							{#if chip}<StatusChip {...chip} />{/if}
							<div class="ml-auto flex gap-2">
								{#if !isOwn(s) && s.readable && s.id !== reference?.id && s.reading === undefined}<button type="button" class="btn font-normal" title="Line the {name} subtitle up with this one" onclick={() => ((refPick = s.id), loadFits())}>Use for timing</button>{/if}
								{#if s.kind === 'external' && isOwn(s)}<button type="button" class="btn" disabled={!!busy} onclick={() => openTrack(s)}>Edit</button>
								{:else if s.ai_text}<a class="btn" href="/items/{key}/subtitles/{lang}/pgs/{s.id}">See the text</a>
								{:else if s.timing_only}<button type="button" class="btn" onclick={() => (pictures = s)}>Read with AI…</button>
								{:else if s.readable && s.reading === undefined}<button type="button" class="btn" onclick={() => (reading = s)}>Read</button>{/if}
								{#if s.kind === 'external' && isOwn(s) && s.id !== main?.id}<button type="button" class="btn" aria-label="Delete this track" onclick={() => (deleting = { s })}>Delete…</button>{/if}
							</div>
						</li>
					{:else}<li class="px-4 py-3 text-muted">Plex has no subtitle for this {noun}.</li>{/each}
					{#each waiting as d (d.id)}
						<li class="flex flex-wrap items-center gap-x-4 gap-y-1.5 px-4 py-2">
							<div class="min-w-0 flex-1 basis-40"><b class="font-semibold">{name}</b><p class="text-sm [overflow-wrap:anywhere] text-muted">{draftFrom(d)}, {ago(d.updated_at)}</p></div>
							<StatusChip tone="wait" label="Not in Plex yet" />
							<div class="ml-auto flex gap-2"><a class="btn" href={editorHref(key, lang, d.id)}>Open</a><button type="button" class="btn" onclick={() => (deleting = { d })}>Delete…</button></div>
						</li>
					{/each}
				</ul>
			</section>
		{/if}
	</div>
	<div class="flex min-w-0 flex-col gap-4">
		<SubtitleNeeds {item} onchanged={() => loadSubtitles().catch(() => {})} />
		{#if events.length}
			<section class="panel" aria-labelledby="events-title">
				{@render title('events-title', 'What happened')}
				<ul class="flex flex-col gap-2 px-4 py-3 text-sm">{#each events as e, i (i)}<li class="[overflow-wrap:anywhere]">{e.text} <span class="text-muted">{ago(e.at)}</span></li>{/each}</ul>
				<button type="button" class="px-4 pb-3 text-sm text-link underline underline-offset-2" onclick={onhistory}>See all of it</button>
			</section>
		{/if}
	</div>
</div>

{#if getting}<GetSubtitles items={[wanted]} way={getting.way} onclose={() => (getting = null)} />{/if}
{#if searching}<SearchByHand itemKey={key} {lang} {label} onclose={() => ((searching = false), load())} />{/if}
{#if checking}<CheckLines items={[{ ...wanted, state: 'synced' }]} onclose={() => (checking = false)} />{/if}
{#if reading}<TrackLines itemKey={key} stream={reading.id} title="{langName(reading.language)} subtitle" onclose={() => (reading = null)} />{/if}
{#if pictures}<PgsText {base} {lang} stream={pictures} href="/items/{key}/subtitles/{lang}/pgs/{pictures.id}" onclose={() => ((pictures = null), load())} />{/if}
{#if deleting}
	<Dialog title={deleting.s ? `Delete the ${langName(deleting.s.language)} track from Plex?` : 'Delete this subtitle?'} width="md:w-[30rem]" onclose={() => (deleting = null)}>
		{#if deleting.s}
			<p class="[overflow-wrap:anywhere]">{[trackKind(deleting.s), deleting.s.title].filter(Boolean).join(' · ')}. This cannot be undone.</p>
			<p class="mt-2 text-muted">A subtitle that Plex downloaded or that was uploaded is deleted. A file beside the video may come back at Plex's next scan: remove it on the disk too.</p>
		{:else}<p>It was never written to Plex, so Plex does not change.</p>{/if}
		{#if deleteError}<p class="mt-3 text-danger" role="alert">{deleteError}</p>{/if}
		{#snippet foot()}
			<button type="button" class="btn" onclick={() => (deleting = null)}>Cancel</button>
			<button type="button" class="btn btn-danger" disabled={!!busy} onclick={remove}>{deleting?.s ? 'Delete it from Plex' : 'Delete it'}</button>
		{/snippet}
	</Dialog>
{/if}
