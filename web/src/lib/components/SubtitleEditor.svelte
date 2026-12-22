<script lang="ts">
	import { onDestroy, tick } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';
	import { api, episodeCode, isAISource, isAudioSource, subtitlesHref, usd, type AIStatus, type ItemDetail, type SubtitleInfo } from '#lib/api.ts';
	import { loadSubtitles } from '#lib/catalog.svelte.ts';
	import ClipDialog, { type Moment } from '#lib/components/ClipDialog.svelte';
	import ClipPlayer from '#lib/components/ClipPlayer.svelte';
	import Dialog from '#lib/components/Dialog.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Menu from '#lib/components/Menu.svelte';
	import PgsCaption from '#lib/components/PgsCaption.svelte';
	import Screen from '#lib/components/Screen.svelte';
	import Timeline from '#lib/components/Timeline.svelte';
	import { Editor, lateText, parseStamp, plain, stamp } from '#lib/editor.svelte.ts';
	import { langName } from '#lib/flags.ts';
	import { frame } from '#lib/frame.svelte.ts';
	import { nounOf } from '#lib/item.ts';
	import { replace } from '#lib/nav.svelte.ts';
	import { clock, linesOf, momentsOf } from '#lib/review.ts';
	import { draftFrom, trackKind, trackOf } from '#lib/subtitles.ts';

	// The subtitle editor (storyboard 22u, 22v): the video with the subtitle on it,
	// the lines with their text and time, and the film with the part to fix. The
	// edits stay in the draft; only "Write to Plex…" changes Plex.
	let { itemKey, lang, draft }: { itemKey: string; lang: string; draft: string } = $props();

	const phone = new MediaQuery('max-width: 767px');
	$effect(() => {
		frame.busy = phone.current;
		return () => (frame.busy = false);
	});
	// svelte-ignore state_referenced_locally
	const base = `/api/items/${itemKey}/subtitles`; // the page makes a new editor for each draft
	// svelte-ignore state_referenced_locally
	const ed = new Editor(itemKey, draft);
	ed.open();
	onDestroy(() => void ed.flush());

	let item = $state.raw<ItemDetail | null>(null);
	let info = $state.raw<SubtitleInfo | null>(null);
	let ai = $state(false);
	const loadInfo = async () => (info = await api<SubtitleInfo>('GET', `${base}?lang=${lang}`).catch(() => null));
	loadInfo();
	// svelte-ignore state_referenced_locally
	api<{ item: ItemDetail }>('GET', `/api/items/${itemKey}`).then((r) => (item = r.item)).catch(() => {}); // only the name is lost
	api<AIStatus>('GET', '/api/ai/status').then((s) => (ai = s.configured)).catch(() => {});

	const name = $derived(langName(lang));
	const noun = $derived(item ? nounOf(item) : 'film');
	const label = $derived(!item ? '' : item.show ? `${item.show.title} ${episodeCode(item)}` : `${item.title}${item.year ? ` ${item.year}` : ''}`);
	const doc = $derived(ed.view?.draft);
	const streams = $derived(info?.streams ?? []);
	const others = $derived(streams.filter((s) => s.readable && s.language !== lang && s.reading === undefined));
	const reference = $derived(streams.find((s) => s.id === doc?.reference_id));
	const refName = $derived(langName(reference?.language ?? '') || 'Other');
	const pictures = $derived(reference?.codec.toLowerCase() === 'pgs' && reference.readable ? reference.id : undefined);
	const version = $derived(Math.max(0, (info?.versions ?? []).findIndex((v) => reference && v.part_ids.includes(reference.part_id))));
	const made = $derived(!!doc && isAISource(doc.source)); // its times are those of the subtitle it was made from
	const track = $derived(doc && streams.find((s) => s.id === trackOf(doc)));
	const saved = $derived(ed.busy || (ed.unsaved ? 'Saving…' : doc?.saved_at && !ed.canUndo ? 'This is what Plex has.' : phone.current ? 'Draft saved' : 'Draft saved. Plex has not changed.'));

	// ---- The list
	type Tab = 'all' | 'check' | 'empty';
	let tab = $state<Tab>('all');
	const empty = $derived(ed.byHand ? ed.cues.flatMap((c, i) => (c.text.trim() ? [] : [i])) : []);
	const tabs = $derived<{ id: Tab; label: string; n: number }[]>([
		{ id: 'all', label: 'All lines', n: ed.cues.length },
		...(ed.byHand ? [{ id: 'empty' as const, label: 'To write', n: empty.length }] : []),
		{ id: 'check', label: 'To check', n: ed.toCheck.length }
	]);
	let find = $state('');
	const shown = $derived.by(() => {
		const list = tab === 'all' ? ed.cues.map((_, i) => i) : tab === 'check' ? ed.toCheck : empty;
		const q = find.trim().toLowerCase();
		const some = q ? list.filter((i) => `${ed.cues[i].text} ${ed.refOf(i)?.text ?? ''}`.toLowerCase().includes(q)) : list;
		// The line being edited stays in sight once it is right.
		const s = ed.selected;
		return s === null || q || some.includes(s) ? some : [...some, s].toSorted((a, b) => a - b);
	});
	let follow = $state(false); // moving also moves every line after it
	async function select(i: number, focus = false) {
		ed.selected = i;
		if (watched) player?.seek(ed.cues[i].start);
		await tick();
		const row = document.getElementById(`line-${i}`);
		row?.scrollIntoView({ block: 'nearest' });
		if (focus) row?.querySelector('textarea')?.focus({ preventScroll: true });
	}
	// A mouse click is ready to type; a finger's would open the keyboard each time.
	const touch = new MediaQuery('pointer: coarse');
	const byTouch = (e: MouseEvent) => ((e as PointerEvent).pointerType ? (e as PointerEvent).pointerType !== 'mouse' : touch.current);
	const nudge = (i: number, e: MouseEvent, sign: 1 | -1) => move(i, sign * (e.shiftKey ? 1000 : 100));
	const move = (i: number, ms: number) => ed.shift(i, follow ? ed.cues.length - 1 : i, ms);
	const stretch = (i: number, end: number) => ed.change(i, { end: Math.max(ed.cues[i].start + 100, end) });
	function typed(input: HTMLInputElement, was: number, set: (ms: number) => void) {
		const t = parseStamp(input.value);
		if (t !== null && stamp(t) !== stamp(was)) set(t);
		input.value = stamp(t ?? was);
	}
	const flag = (i: number) => [ed.late[i] ? lateText(ed.late[i]) : '', ...ed.issues[i]].filter(Boolean);

	// ---- The video
	let player = $state<ReturnType<typeof ClipPlayer>>();
	let film = $state(0);
	let watched = $state(false);
	let showRef = $state(true);
	const line = $derived(ed.selected === null ? undefined : ed.cues[ed.selected]);
	function playLine() {
		const c = line ?? ed.cues[0];
		if (!c) return;
		watched = true;
		if (!line) select(0);
		player?.play(Math.max(0, c.start - 500), c.end + 700);
	}
	function seek(ms: number) {
		watched = true;
		player?.seek(ms);
	}
	// Until it plays, the picture shows the selected line.
	$effect(() => {
		if (!watched && line) film = line.start + 1;
	});
	const step = (by: number) => select(Math.max(0, Math.min(ed.cues.length - 1, (ed.selected ?? -1) + by)));

	function onkeydown(e: KeyboardEvent) {
		if (document.querySelector('dialog[open]')) return;
		const typing = (e.target as Element).closest('textarea, input:not([type=checkbox]), select') as HTMLElement | null;
		const key = e.key.toLowerCase();
		if (typing) {
			if (e.key === 'Escape') typing.blur();
			return; // the browser undoes what is being typed
		}
		if (e.ctrlKey || e.metaKey) {
			if (key === 'z') (e.shiftKey ? ed.redo : ed.undo)();
			else if (key === 'y') ed.redo();
			else return;
		} else if (e.altKey) return;
		else if (key === 'j') step(1);
		else if (key === 'k') step(-1);
		else if (key === 'p') playLine();
		else if (key === 'enter' && ed.selected !== null && !(e.target as Element).closest('button, a, [role=button]')) select(ed.selected, true);
		else return;
		e.preventDefault();
	}

	// ---- More
	let note = $state('');
	async function checkFilm() {
		if (!(await ed.match())) return;
		const m = ed.view!.match!;
		tab = m.mismatches ? 'check' : tab;
		note = `${m.mismatches ? `${m.mismatches} of ${m.checked} lines do not say the same as the ${refName} ones. With many, it is the wrong ${noun}.` : `The ${m.checked} lines AI read say the same as the ${refName} ones.`} It cost ${usd(m.cost)}.`;
	}
	let moments = $state.raw<Moment[] | null>(null);
	async function checkVideo() {
		await ed.flush();
		moments = momentsOf(ed.view!, linesOf(ed.view!, null));
	}
	// What "every moment looks right" can record, on a track Plex has. Plex does not change.
	const mark = $derived.by(() => {
		if (!track || ed.canUndo) return undefined;
		const wrote = info!.drafts.find((d) => d.saved_at && d.plex_stream_id === track.id);
		if (wrote?.written_by === 'ai_checks' && !wrote.checked_at) return () => ed.run('Saving…', () => api('POST', `${base}/drafts/${wrote.id}/keep`)).then(loadInfo);
		if (!others.length && info!.validated !== track.id && !isAudioSource(wrote?.source ?? '')) return () => ed.run('Saving…', () => api('POST', `${base}/validated`, { lang, stream: track.id })).then(loadInfo);
		return undefined;
	});
	const plexSync = $derived.by(() => {
		const s = ed.view?.plex_sync;
		if (!s) return '';
		const other = s.names?.verdict === 'wrong' ? ` The characters' names are not in it: it is probably for another ${noun}.` : '';
		if (!s.changed) return `Plex could not line it up: it may be for another ${noun}.${other}`;
		if (s.plex !== undefined) return `Lined up by Plex, it fits ${s.plex} %.${s.ours === undefined ? '' : ` Lined up with the ${refName} one it would fit ${s.ours} %.`}${other}`;
		return `Plex moved it by ${((s.shift_ms ?? 0) / 1000).toFixed(1)} s.${s.validated ? ' It is right: a small move, and the names of the characters are in it.' : ''}${other}`;
	});

	// ---- Write to Plex
	let writing = $state(false);
	let options = $state({ select: true, forced: false, hearing_impaired: false, override: false });
	const poor = $derived(!!ed.view?.poor);
	async function openWrite() {
		await ed.flush();
		options.override = false;
		writing = true;
	}
	async function write() {
		if (!(await ed.write(options))) return;
		loadSubtitles().catch(() => {}); // only its state in the lists
		replace(subtitlesHref(itemKey, lang));
	}
	const cols = 'grid grid-cols-[1fr_auto] gap-x-4 gap-y-1 md:grid-cols-[72px_minmax(0,1fr)_minmax(0,1fr)_96px]';
	const menu = 'flex min-h-9 w-full flex-col justify-center rounded-md px-2.5 py-1 text-left hover:bg-subtle disabled:opacity-50 max-md:min-h-11';
	const square = 'grid size-9 shrink-0 place-items-center rounded-lg text-muted hover:bg-subtle hover:text-ink disabled:opacity-40 max-md:size-11';
</script>

<svelte:head><title>Edit the subtitle{label ? ` · ${label}` : ''} · Metadatarr</title></svelte:head>
<svelte:window {onkeydown} onbeforeunload={(e) => { if (ed.unsaved) { ed.flush(); e.preventDefault(); } }} />

{#snippet actions()}
	<span class="mr-2 text-sm text-muted max-md:hidden" role="status">{saved}</span>
	<button type="button" class={square} aria-label="Undo" title="Undo (Ctrl Z)" disabled={!ed.canUndo} onclick={ed.undo}><Icon name="undo" /></button>
	<button type="button" class="{square} max-md:hidden" aria-label="Redo" title="Redo (Ctrl Shift Z)" disabled={!ed.canRedo} onclick={ed.redo}><Icon name="redo" /></button>
	<Menu width="w-72" label="More" class={phone.current ? square : 'btn'}>
		{#snippet button()}<Icon name="more" size={16} /><span class="max-md:sr-only">More</span>{/snippet}
		<button type="button" class="{menu} md:hidden" disabled={!ed.canRedo} onclick={ed.redo}>Redo</button>
		<button type="button" class={menu} disabled={!ed.cues.length} onclick={checkVideo}>Check it on the video…<span class="text-xs text-muted">The start, some doubtful lines, the middle, the end</span></button>
		{#if ai && reference && !reference.timing_only && !made}<button type="button" class={menu} disabled={!!ed.busy} onclick={checkFilm}>Is it the right {noun}? Ask AI<span class="text-xs text-muted">Compares some lines, a fraction of a cent</span></button>{/if}
		{#if others.length}<button type="button" class={menu} disabled={!!ed.busy} onclick={() => ed.align(doc!.reference_id || others[0].id)}>Line it all up again<span class="text-xs text-muted">Replaces your edits</span></button>{/if}
		{#if doc?.raw.length && !ed.byHand}<button type="button" class={menu} disabled={!!ed.busy} onclick={() => ed.original()}>Back to the file as it was<span class="text-xs text-muted">Its own text and times</span></button>{/if}
		<a href={ed.href} class={menu} onclick={async (e) => { if (!ed.unsaved) return; e.preventDefault(); await ed.flush(); location.href = ed.href; }}>Download the .srt file</a>
	</Menu>
	<button type="button" class="btn btn-main max-md:hidden" disabled={!doc || !!ed.busy} onclick={openWrite}>Write to Plex…</button>
{/snippet}

{#snippet timing()}
	<span class="size-2.5 shrink-0 rounded-full {ed.say.tone === 'ok' ? 'bg-grass' : ed.say.tone === 'warn' ? 'bg-sun' : 'bg-muted'}"></span>
	<p class="min-w-0 max-md:flex-1" role="status"><b class="font-semibold">{ed.say.what}</b> <span class="text-sm text-muted max-md:hidden">{ed.say.more}</span></p>
	{#if ed.slip}
		<button type="button" class="btn" disabled={!!ed.busy} onclick={() => { const s = ed.slip; select(s.from); ed.fix([s]); }}>Fix this part</button>
		{#if ed.slips.length > 1}<button type="button" class="btn" disabled={!!ed.busy} onclick={() => ed.fix(ed.slips)}>Fix all {ed.slips.length}</button>{/if}
		{#if ed.selected === null || ed.selected < ed.slip.from || ed.selected > ed.slip.to}<button type="button" class="btn max-md:hidden" onclick={() => select(ed.slip.from)}>See it</button>{/if}
	{/if}
{/snippet}

{#snippet side()}
	<div class="flex shrink-0 flex-col border-line md:w-[46.5%] md:overflow-y-auto md:border-r md:p-4">
		<ClipPlayer bind:this={player} bind:film {itemKey} {version} reference={ed.reference} cues={ed.cues} {pictures} showRef={showRef && !!ed.reference.length} class="md:rounded-lg max-md:max-h-[34dvh]">
			<button type="button" class="btn max-md:hidden" disabled={!ed.cues.length} onclick={playLine}><Icon name="play" size={16} />Play {line ? 'this line' : 'the first line'}</button>
		</ClipPlayer>
		<div class="flex items-center gap-2 border-b border-line px-4 py-2 md:hidden">
			{@render timing()}
			<button type="button" class="btn" disabled={!ed.cues.length} onclick={playLine}><Icon name="play" size={16} />Play</button>
		</div>
		<div class="mt-3 flex flex-wrap items-center gap-x-3 gap-y-2 max-md:hidden">
			<button type="button" class="btn" disabled={!ed.cues.length} onclick={playLine}><Icon name="play" size={16} />Play this line</button>
			<button type="button" class={square} aria-label="Line before" title="Line before (K)" onclick={() => step(-1)}><Icon name="back" /></button>
			<button type="button" class={square} aria-label="Next line" title="Next line (J)" onclick={() => step(1)}><Icon name="right" /></button>
			<span class="font-mono text-sm">{stamp(film)}</span>
			{#if ed.reference.length}<label class="ml-auto flex min-h-9 items-center gap-2"><input type="checkbox" class="size-4" bind:checked={showRef} />Show {refName} on top</label>{/if}
			{#if document.fullscreenEnabled}<button type="button" class={square} aria-label="Full screen" onclick={() => player?.fullScreen()}><Icon name="full" /></button>{/if}
		</div>
		{#if ed.error || note || plexSync}
			<div class="mt-2 flex flex-col gap-1 text-sm max-md:px-4 max-md:pb-2">
				{#if ed.error}<p class="text-danger" role="alert">{ed.error}</p>{/if}
				{#if note}<p role="status">{note}</p>{/if}
				{#if plexSync}<p>{plexSync}</p>{/if}
			</div>
		{/if}
		{#if doc}
			<dl class="mt-4 grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-4 gap-y-2 border-t border-line pt-3 text-sm max-md:hidden [&_dt]:text-muted">
				{#if others.length}
					<dt><label for="against">Compared with</label></dt>
					<dd><select id="against" class="field w-full max-w-sm" value={doc.reference_id} disabled={!!ed.busy} title="Another one lines the subtitle up again, and replaces your edits" onchange={(e) => ed.align(+e.currentTarget.value)}>
							{#if !reference}<option value={doc.reference_id}>Nothing</option>{/if}
							{#each others as s (s.id)}<option value={s.id}>{langName(s.language) || 'Unknown language'}, {trackKind(s)}</option>{/each}
						</select></dd>
				{/if}
				<dt>From</dt><dd class="[overflow-wrap:anywhere]">{draftFrom(doc)}</dd>
				{#if !ed.view!.length}<dt>Sync</dt><dd>{ed.view!.analysis.score} %{ed.view!.fit_label && !made && !ed.byHand ? `, after it was lined up (${ed.view!.fit_label})` : ''}</dd>{/if}
				{#if ed.byHand}<dt>Written</dt><dd>{ed.written.toLocaleString()} of {ed.cues.length.toLocaleString()} lines. Empty ones are left out.</dd>{/if}
			</dl>
		{/if}
	</div>
{/snippet}

{#snippet bar()}
	<div class="flex shrink-0 items-center gap-x-5 border-b border-line px-4 max-md:hidden" role="tablist" aria-label="Lines">
		{#each tabs as t (t.id)}
			<button type="button" role="tab" aria-selected={tab === t.id} class="flex min-h-11 items-center gap-1.5 border-b-2 whitespace-nowrap {tab === t.id ? 'border-accent font-semibold' : 'border-transparent text-muted hover:text-ink'}" onclick={() => (tab = t.id)}>{t.label} <span>{t.n.toLocaleString()}</span></button>
		{/each}
		<label class="relative ml-auto w-48"><span class="sr-only">Find a line</span><Icon name="search" size={15} class="absolute top-1/2 left-2.5 -translate-y-1/2 text-muted" /><input type="search" class="field w-full pl-8" placeholder="Find a line…" bind:value={find} /></label>
	</div>
	<div class="{cols} shrink-0 border-b border-line px-4 py-2 text-sm font-semibold text-muted max-md:hidden"><span>Time</span><span>{ed.reference.length ? refName : ''}</span><span>{name}, {touch.current ? 'tap twice to edit' : 'click to edit'}</span><span></span></div>
{/snippet}

{#snippet stepper(id: string, name: string, value: number, less: (e: MouseEvent) => void, more: (e: MouseEvent) => void, set: (ms: number) => void)}
	<div class="flex items-center gap-2" role="group" aria-label={name}><label for={id} class="w-12 text-sm text-muted">{name}</label>
		<button type="button" class="btn max-md:min-w-11" aria-label="0.1 s earlier" title="0.1 s earlier, 1 s with Shift" onclick={less}><Icon name="minus" size={14} /></button>
		<input {id} class="field w-28 text-center font-mono" value={stamp(value)} onchange={(e) => typed(e.currentTarget, value, set)} />
		<button type="button" class="btn max-md:min-w-11" aria-label="0.1 s later" title="0.1 s later, 1 s with Shift" onclick={more}><Icon name="plus" size={14} /></button></div>
{/snippet}

{#snippet dock()}
	<div class="relative shrink-0 border-t border-line bg-menu px-4 pt-3 pb-2 max-md:hidden">
		<div class="mb-2.5 flex min-h-9 items-center gap-3 pr-64">{@render timing()}</div>
		<Timeline {ed} film={watched ? film : null} onseek={seek} onselect={(i) => select(i)} refLabel={refName} label={name} />
		<p class="mt-1 text-sm text-muted">{touch.current ? 'Tap' : 'Click'} the timeline to move the video. Drag a {name} block to move it, or drag its edge to make it shorter or longer. J and K change line, Enter edits, P plays.</p>
	</div>
	<div class="shrink-0 border-t border-line bg-menu px-4 pt-3 pb-[calc(12px+env(safe-area-inset-bottom))] md:hidden"><button type="button" class="btn btn-main w-full" disabled={!doc || !!ed.busy} onclick={openWrite}>Write to Plex…</button></div>
{/snippet}

<Screen title={phone.current ? `${name} subtitle` : `Edit the ${name} subtitle`} sub={phone.current ? saved : label} back={{ href: subtitlesHref(itemKey, lang), label: 'Subtitles' }} listed="{ed.cues.length.toLocaleString()} lines" flush {actions} {side} {bar} {dock}>
	{#if !ed.view}{#if !ed.error}<p class="p-4 text-muted">Loading…</p>{/if}
	{:else}
		<div class="flex items-center gap-2 border-b border-line px-4 py-2 md:hidden">
			<select class="field" aria-label="Lines shown" bind:value={tab}>{#each tabs as t (t.id)}<option value={t.id}>{t.label} {t.n.toLocaleString()}</option>{/each}</select>
			<input type="search" class="field min-w-0 flex-1" aria-label="Find a line" placeholder="Find a line…" bind:value={find} />
		</div>
		<ol>
			{#each shown as i (i)}
				{@const c = ed.cues[i]}
				{@const ref = ed.refOf(i)}
				{@const on = ed.selected === i}
				{@const why = flag(i)}
				<li id="line-{i}" class="scroll-my-12 border-b border-line {on ? 'bg-select' : '[contain-intrinsic-size:auto_46px] [content-visibility:auto]'}">
					{#if !on}
						<button type="button" class="{cols} min-h-[46px] w-full items-center px-4 py-2.5 text-left hover:bg-subtle" onclick={(e) => select(i, !byTouch(e))}>
							<span class="font-mono text-sm text-muted">{clock(c.start)}</span>
							<span class="whitespace-pre-line text-muted max-md:hidden">{#if ref && pictures}<PgsCaption {itemKey} stream={pictures} at={Math.round((ref.start + ref.end) / 2)} fallback={plain(ref.text)} />{:else}{plain(ref?.text ?? '')}{/if}</span>
							<span class="whitespace-pre-line max-md:order-4 max-md:col-span-2">{plain(c.text) || '(empty)'}</span>
							<span class="text-right text-sm text-warn" title={why.join('. ')}>{why[0] ?? ''}</span>
						</button>
					{:else}
						<div class="{cols} items-start px-4 pt-3">
							<span class="font-mono text-sm text-muted md:pt-2">{clock(c.start)}</span>
							<span class="whitespace-pre-line max-md:order-3 max-md:col-span-2 max-md:text-muted md:pt-2">{#if ref && pictures}<PgsCaption {itemKey} stream={pictures} at={Math.round((ref.start + ref.end) / 2)} fallback={plain(ref.text)} />{:else}{plain(ref?.text ?? '')}{/if}</span>
							<textarea class="field w-full resize-none border-accent py-2 [field-sizing:content] max-md:order-4 max-md:col-span-2" rows="2" aria-label="{name} text" value={c.text} onchange={(e) => ed.change(i, { text: e.currentTarget.value })}></textarea>
							<span class="text-right text-sm text-warn md:pt-2">{why.join('. ')}</span>
						</div>
						<div class="flex flex-col gap-2.5 px-4 pt-2.5 pb-3 md:pl-[104px]">
							<div class="flex flex-wrap gap-x-5 gap-y-2">
								{@render stepper('starts', 'Starts', c.start, (e) => nudge(i, e, -1), (e) => nudge(i, e, 1), (t) => move(i, t - c.start))}
								{@render stepper('ends', 'Ends', c.end, (e) => stretch(i, c.end - (e.shiftKey ? 1000 : 100)), (e) => stretch(i, c.end + (e.shiftKey ? 1000 : 100)), (t) => stretch(i, t))}
							</div>
							<div class="flex flex-wrap items-center gap-2" role="group" aria-label="What moves with the start"><span class="w-12 text-sm text-muted">Move</span>
								<div class="flex rounded-lg border border-line bg-field p-0.5 text-sm">
									{#each [{ v: false, l: 'only this line' }, { v: true, l: 'this line and all after it' }] as o (o.l)}<button type="button" aria-pressed={follow === o.v} class="min-h-7 rounded-md px-2.5 max-md:min-h-10 {follow === o.v ? 'bg-select font-semibold' : 'text-muted hover:text-ink'}" onclick={() => (follow = o.v)}>{o.l}</button>{/each}
								</div>
								{#if c.file !== undefined && Math.abs(c.file - c.start) >= 100}<span class="text-sm text-muted">In the file: {stamp(c.file)}</span>{/if}</div>
							<div class="flex flex-wrap gap-2">
								{#if ref && ed.late[i]}<button type="button" class="btn" onclick={() => move(i, ref.start - c.start)}>Start with the {refName} line</button>{/if}
								<button type="button" class="btn" onclick={() => ed.split(i)}>Split in two</button>
								<button type="button" class="btn" disabled={i === ed.cues.length - 1} onclick={() => ed.join(i)}>Join with next</button>
								<button type="button" class="btn" onclick={() => ed.add(i)}>Add a line</button>
								<button type="button" class="btn" onclick={() => ed.remove(i)}>Delete</button>
							</div>
						</div>
					{/if}
				</li>
			{:else}<li class="p-4 text-muted">{find ? 'No line says that.' : tab === 'check' ? 'Nothing to check.' : tab === 'empty' ? 'Every line is written.' : 'There are no lines.'}</li>{/each}
		</ol>
	{/if}
</Screen>

{#if moments}
	<ClipDialog {itemKey} {version} {moments} reference={ed.reference} cues={ed.cues} refLabel={refName} {pictures} label={name} onnudge={made ? undefined : (from, to, ms) => ed.shift(from, to, ms)}
		rightLabel="Count it as checked by you. Plex does not change." onright={mark} onclose={() => (moments = null)} />
{/if}
{#if writing && ed.view}
	<Dialog title="Write this subtitle to Plex?" onclose={() => (writing = false)}>
		<p>{(ed.byHand ? ed.written : ed.cues.length).toLocaleString()} {name} lines for {label || `this ${noun}`}{ed.view.length ? '' : `, sync ${ed.view.analysis.score} %`}. {track ? `Plex keeps the ${name} track it has: delete it in the Subtitles tab if you no longer want it.` : 'It is added as a new track.'}</p>
		{#if ed.slips.length}<p class="mt-2 text-warn">{ed.slips.length === 1 ? 'One part is' : `${ed.slips.length} parts are`} still too early or too late. You can fix {ed.slips.length === 1 ? 'it' : 'them'} first.</p>{/if}
		<label class="mt-3 flex min-h-10 items-center gap-3"><input type="checkbox" class="size-4 shrink-0" bind:checked={options.select} />Plex plays this one from now on</label>
		<label class="flex min-h-10 items-center gap-3"><input type="checkbox" class="size-4 shrink-0" bind:checked={options.forced} />It only has signs and foreign lines (forced)</label>
		<label class="flex min-h-10 items-center gap-3"><input type="checkbox" class="size-4 shrink-0" bind:checked={options.hearing_impaired} />It also describes the sounds, for the deaf (SDH)</label>
		{#if poor}<label class="mt-2 flex items-center gap-3 rounded-lg bg-warn-soft px-3 py-2.5 text-warn"><input type="checkbox" class="size-4 shrink-0" bind:checked={options.override} />{ed.view.length ? 'Its length does not fit the video.' : `Its timing fits only ${ed.view.analysis.score} %, under ${ed.view.threshold} %.`} Write it anyway</label>{/if}
		{#if ed.error}<p class="mt-3 text-danger" role="alert">{ed.error}</p>{/if}
		{#snippet foot()}
			<button type="button" class="btn" onclick={() => (writing = false)}>Cancel</button>
			<button type="button" class="btn btn-main" disabled={!!ed.busy || (poor && !options.override)} onclick={write}>{ed.busy || 'Write to Plex'}</button>
		{/snippet}
	</Dialog>
{/if}
