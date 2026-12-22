<script lang="ts">
	import { flushSync, onDestroy, untrack } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';
	import { page } from '$app/state';
	import { api, episodeCode, isAISource, isAudioSource, subtitlesHref, usd, type AIStatus, type ItemDetail, type SubtitleInfo } from '#lib/api.ts';
	import { loadSubtitles } from '#lib/catalog.svelte.ts';
	import BackLink from '#lib/components/BackLink.svelte';
	import ClipPlayer from '#lib/components/ClipPlayer.svelte';
	import Dialog from '#lib/components/Dialog.svelte';
	import FindReplace from '#lib/components/FindReplace.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Menu from '#lib/components/Menu.svelte';
	import PgsCaption from '#lib/components/PgsCaption.svelte';
	import Timeline from '#lib/components/Timeline.svelte';
	import { Editor, lineAt, MAX_CPS, lateText, parseStamp, plain, readingSpeed, stamp, type Row } from '#lib/editor.svelte.ts';
	import { langName } from '#lib/flags.ts';
	import { frame } from '#lib/frame.svelte.ts';
	import { nounOf } from '#lib/item.ts';
	import { replace } from '#lib/nav.svelte.ts';
	import { clock } from '#lib/review.ts';
	import { draftFrom, trackKind, trackOf } from '#lib/subtitles.ts';
	import { Wave } from '#lib/wave.svelte.ts';
	import { SvelteSet } from 'svelte/reactivity';

	// The subtitle editor (#294, storyboard 26a–26j): one playhead and one current
	// line for the video, the list and the timeline. The keyboard opens only when
	// the text is asked for. Every edit stays in the draft; only "Write to Plex…"
	// changes Plex.
	let { itemKey, lang, draft }: { itemKey: string; lang: string; draft: string } = $props();

	$effect(() => {
		frame.full = true;
		return () => (frame.full = false);
	});
	const phone = new MediaQuery('max-width: 767px');
	const coarse = new MediaQuery('pointer: coarse');
	// svelte-ignore state_referenced_locally
	const base = `/api/items/${itemKey}/subtitles`; // the page makes a new editor for each draft
	// svelte-ignore state_referenced_locally
	const ed = new Editor(itemKey, draft);
	const wave = new Wave();
	let film = $state(0); // the playhead, ms
	const asked = untrack(() => ({ line: page.url.searchParams.get('line'), at: page.url.searchParams.get('at') }));
	ed.open().then(() => {
		if (!ed.cues.length) return;
		const at = asked.at === null ? undefined : Number(asked.at);
		const i = at !== undefined ? lineAt(ed.cues, at)! : Math.max(0, Math.min(ed.cues.length - 1, Number(asked.line ?? 0) || 0));
		ed.selected = i;
		film = at ?? ed.cues[i].start;
		// Opened on a line from Review: show it.
		if (asked.line !== null || asked.at !== null) player?.seek(film);
		scrollToCurrent();
	});
	onDestroy(() => {
		commitText();
		void ed.flush();
	});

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

	// ---- The player
	let player = $state<ReturnType<typeof ClipPlayer>>();
	let playing = $state(false);
	let repeat = $state(false);
	const speeds = [1, 1.5, 0.5, 0.75];
	let rate = $state(1);
	let showRef = $state(true);
	const line = $derived(ed.selected === null ? undefined : ed.cues[ed.selected]);
	let editing = $state<number | null>(null);
	const loop = $derived(repeat && line ? { from: Math.max(0, line.start - 300), to: line.end + 200 } : null);
	// Where the video is. While a line repeats or is edited, it stays the current one.
	function onTime(t: number) {
		film = t;
		if (!repeat && editing === null) ed.selected = lineAt(ed.cues, t, ed.selected);
	}
	// The playhead was moved by hand.
	function moveTo(t: number) {
		film = Math.round(t);
		if (editing === null) ed.selected = lineAt(ed.cues, film, ed.selected);
	}
	function scrub(t: number) {
		if (playing && !resume) {
			resume = true;
			player?.pause();
		}
		follow = true;
		moveTo(t);
		player?.scrub(film);
	}
	let resume = false; // it played before the finger moved it
	function scrubEnd() {
		player?.seek(film);
		if (resume) player?.play();
		resume = false;
	}
	function seek(t: number) {
		moveTo(Math.max(0, t));
		player?.seek(film);
	}
	function go(i: number) {
		if (editing !== null && editing !== i) {
			if (inPanel) return editText(i);
			endEdit(true);
		}
		const c = ed.cues[i];
		if (!c) return;
		ed.selected = i;
		film = c.start;
		follow = true;
		player?.seek(c.start);
	}
	const playPause = () => (playing ? player?.pause() : player?.play());
	function playLine() {
		const c = line ?? ed.cues[0];
		if (!c) return;
		if (!line) ed.selected = 0;
		player?.play(Math.max(0, c.start - 500), c.end + 700);
	}
	const step = (by: number) => {
		if (ed.cues.length) go(Math.max(0, Math.min(ed.cues.length - 1, (ed.selected ?? -1) + by)));
	};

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
	let finding = $state(false);
	let replacing = $state(false);
	const shown = $derived.by(() => {
		const list = tab === 'all' ? ed.cues.map((_, i) => i) : tab === 'check' ? ed.toCheck : empty;
		const q = find.trim().toLowerCase();
		const some = q ? list.filter((i) => `${ed.cues[i].text} ${ed.refOf(i)?.text ?? ''}`.toLowerCase().includes(q)) : list;
		// The current line stays in sight once it is right.
		const s = ed.selected;
		return s === null || q || some.includes(s) || s >= ed.cues.length ? some : [...some, s].toSorted((a, b) => a - b);
	});
	const flag = (i: number) => [ed.late[i] ? lateText(ed.late[i]) : '', ...ed.issues[i]].filter(Boolean);

	// The list follows the current line until it is scrolled by hand.
	let follow = $state(true);
	let list = $state<HTMLElement>();
	function scrollToCurrent() {
		requestAnimationFrame(() => {
			const row = list?.querySelector<HTMLElement>(`[data-line="${ed.selected}"]`);
			if (!list || !row) return;
			const [box, at] = [list.getBoundingClientRect(), row.getBoundingClientRect()];
			list.scrollTop += at.top - box.top - Math.max(0, (box.height - at.height) / 2);
		});
	}
	$effect(() => {
		void ed.selected;
		if (follow) untrack(scrollToCurrent);
	});
	const unfollow = () => (follow = false);

	// ---- Several lines at once
	let selecting = $state(false);
	const picked = new SvelteSet<Row>();
	const chosen = $derived(ed.cues.filter((c) => picked.has(c)));
	const inARow = $derived(chosen.length > 1 && ed.cues.indexOf(chosen.at(-1)!) - ed.cues.indexOf(chosen[0]) === chosen.length - 1);
	function select(on: boolean) {
		selecting = on;
		picked.clear();
		if (on && line) picked.add(line);
	}
	const pick = (i: number) => {
		const c = ed.cues[i];
		if (!picked.delete(c)) picked.add(c);
	};
	const fromHere = () => {
		for (const c of ed.cues.slice(ed.selected ?? 0)) picked.add(c);
	};
	function shiftPicked(ms: number) {
		const moved = ed.shiftRows(picked, ms);
		picked.clear();
		for (const c of moved) picked.add(c);
	}

	// ---- Editing the text
	const inPanel = $derived(phone.current || coarse.current);
	let text = $state('');
	let before = { repeat: false, playing: false };
	let area = $state<HTMLTextAreaElement>();
	function editText(i: number) {
		if (selecting || !ed.cues[i]) return;
		if (editing === null) before = { repeat, playing };
		else commitText();
		ed.selected = i;
		film = ed.cues[i].start;
		follow = true;
		text = ed.cues[i].text;
		editing = i;
		repeat = true; // the line repeats while it is edited
		// Now, inside the tap: a finger's keyboard opens only for a focus it asked for.
		flushSync();
		area?.focus({ preventScroll: true });
		player?.play(Math.max(0, ed.cues[i].start - 300));
		scrollToCurrent();
	}
	function commitText() {
		if (editing !== null && ed.cues[editing]) ed.change(editing, { text });
	}
	function endEdit(keep: boolean) {
		if (editing === null) return;
		if (keep) commitText();
		close();
	}
	function close() {
		tapped = { i: -1, at: 0 }; // the next tap on this line is a first one
		editing = null;
		repeat = before.repeat;
		if (!before.playing) player?.pause();
	}
	// Desktop: clicking elsewhere closes the row. The words are kept at once; the
	// row closes after the click, so what is under the mouse does not move first.
	let pointing = false;
	let leaving = false;
	function leftText() {
		if (editing === null || inPanel) return;
		commitText();
		if (pointing) leaving = true;
		else close();
	}
	function released() {
		pointing = false;
		if (!leaving) return;
		leaving = false;
		setTimeout(() => editing !== null && document.activeElement !== area && close());
	}
	const nextLine = () => editing !== null && editing + 1 < ed.cues.length && editText(editing + 1);
	// The words on the video are the ones being typed, and the dragged times.
	let preview = $state.raw<Row[] | null>(null);
	const videoCues = $derived(preview ?? (editing === null ? ed.cues : ed.cues.with(editing, { ...ed.cues[editing], text })));
	const speed = $derived.by(() => {
		if (editing === null || !ed.cues[editing]) return '';
		const cps = readingSpeed({ ...ed.cues[editing], text });
		return `${Math.round(cps)} characters a second: ${cps > MAX_CPS ? 'too fast to read' : 'easy to read'}.`;
	});
	// Two taps on a line's words, as quick as a double click.
	let tapped = { i: -1, at: 0 };
	function tapRow(i: number) {
		if (selecting) return pick(i);
		const now = performance.now();
		const twice = tapped.i === i && now - tapped.at < 400;
		tapped = { i, at: now };
		if (twice) editText(i);
		else go(i);
	}

	// The keyboard covers the bottom of the page: what is edited stays above it.
	let keyboard = $state<{ top: number; height: number } | null>(null);
	$effect(() => {
		const vv = window.visualViewport;
		if (!vv || editing === null || !inPanel) return;
		const fit = () => (keyboard = { top: vv.offsetTop, height: vv.height });
		fit();
		vv.addEventListener('resize', fit);
		vv.addEventListener('scroll', fit);
		return () => {
			vv.removeEventListener('resize', fit);
			vv.removeEventListener('scroll', fit);
			keyboard = null;
		};
	});

	// ---- Times
	let allAfter = $state(false); // a phone: the lines after move too
	let timing = $state(false); // a phone: the timing panel
	function move(i: number, ms: number) {
		ed.shift(i, allAfter && phone.current ? ed.cues.length - 1 : i, ms);
		seek(ed.cues[ed.selected ?? i].start);
	}
	const stretch = (i: number, end: number) => ed.change(i, { end: Math.max(ed.cues[i].start + 100, end) });
	function setHere(edge: 'start' | 'end') {
		if (ed.selected !== null) ed.setEdge(ed.selected, edge, film);
	}
	function typed(input: HTMLInputElement, was: number, set: (ms: number) => void) {
		const t = parseStamp(input.value);
		if (t !== null && stamp(t) !== stamp(was)) set(t);
		input.value = stamp(t ?? was);
	}

	// ---- Keys
	let keys = $state(false);
	const shortcuts: [string, string][] = [
		['Space', 'play or pause'], ['J K', 'next line, line before'], ['Enter', 'edit the text'], ['[ ]', 'line starts here, ends here'],
		['← →', '0.1 s back or on, 1 s with Shift'], ['R', 'repeat the line'], ['P', 'play this line'], ['Ctrl Z', 'undo']
	];
	function onkeydown(e: KeyboardEvent) {
		if (document.querySelector('dialog[open]')) return;
		const typing = (e.target as Element).closest('textarea, input:not([type=checkbox]), select') as HTMLElement | null;
		const key = e.key.toLowerCase();
		if (typing) return; // the textarea handles its own keys
		if (e.ctrlKey || e.metaKey) {
			if (key === 'z') (e.shiftKey ? ed.redo : ed.undo)();
			else if (key === 'y') ed.redo();
			else return;
		} else if (e.altKey) return;
		else if (key === ' ') playPause();
		else if (key === 'j') step(1);
		else if (key === 'k') step(-1);
		else if (key === 'p') playLine();
		else if (key === 'r') repeat = !repeat;
		else if (key === '[') setHere('start');
		else if (key === ']') setHere('end');
		else if (key === 'arrowleft' || key === 'arrowright') seek(film + (key === 'arrowleft' ? -1 : 1) * (e.shiftKey ? 1000 : 100));
		// Enter on another line's row goes there, as a click does.
		else if (key === 'enter' && ed.selected !== null && !(e.target as Element).closest(`button:not([data-line-button]), a, summary, li:not([data-line="${ed.selected}"]) button`)) editText(ed.selected);
		else return;
		e.preventDefault();
	}
	function typingKeys(e: KeyboardEvent) {
		if (e.key === 'Escape') {
			e.preventDefault();
			e.stopPropagation();
			endEdit(false);
		} else if (e.key === 'Enter' && !e.shiftKey && !inPanel && !e.isComposing) {
			e.preventDefault();
			endEdit(true);
		}
	}

	// ---- More
	let note = $state('');
	async function checkFilm() {
		if (!(await ed.match())) return;
		const m = ed.view!.match!;
		tab = m.mismatches ? 'check' : tab;
		note = `${m.mismatches ? `${m.mismatches} of ${m.checked} lines do not say the same as the ${refName} ones. With many, it is the wrong ${noun}.` : `The ${m.checked} lines AI read say the same as the ${refName} ones.`} It cost ${usd(m.cost)}.`;
	}
	// What "it is right" can record, on a track Plex has. Plex does not change.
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
		endEdit(true);
		await ed.flush();
		options.override = false;
		writing = true;
	}
	async function write() {
		if (!(await ed.write(options))) return;
		loadSubtitles().catch(() => {}); // only its state in the lists
		replace(subtitlesHref(itemKey, lang));
	}

	const menu = 'flex min-h-11 w-full flex-col justify-center rounded-md px-2.5 py-1 text-left hover:bg-subtle disabled:opacity-50';
	const square = 'grid size-11 shrink-0 place-items-center rounded-lg text-muted hover:bg-subtle hover:text-ink disabled:opacity-40';
	const panel = $derived(editing !== null && inPanel);
	const sheet = $derived(timing && phone.current && !panel);
</script>

<svelte:head><title>Edit the subtitle{label ? ` · ${label}` : ''} · Metadatarr</title></svelte:head>
<svelte:window {onkeydown} onpointerdown={() => (pointing = true)} onpointerup={released} onpointercancel={released} onbeforeunload={(e) => { if (ed.unsaved) { ed.flush(); e.preventDefault(); } }} />

{#snippet stepper(id: string, what: string, value: number, less: (ms: number) => void, more: (ms: number) => void, set: (ms: number) => void, here: () => void)}
	<div class="flex items-center gap-1.5 max-md:w-full" role="group" aria-label={what}><label for={id} class="w-11 text-sm text-muted">{what}</label>
		<button type="button" class="btn size-11 !px-0" aria-label="{what} 0.1 s earlier" title="0.1 s earlier, 1 s with Shift" onclick={(e) => less(e.shiftKey ? 1000 : 100)}><Icon name="minus" size={14} /></button>
		{#if coarse.current}<output {id} class="field grid min-h-11 w-28 place-items-center font-mono max-md:flex-1">{stamp(value)}</output>
		{:else}<input {id} class="field min-h-11 w-28 text-center font-mono max-md:flex-1" value={stamp(value)} onchange={(e) => typed(e.currentTarget, value, set)} />{/if}
		<button type="button" class="btn size-11 !px-0" aria-label="{what} 0.1 s later" title="0.1 s later, 1 s with Shift" onclick={(e) => more(e.shiftKey ? 1000 : 100)}><Icon name="plus" size={14} /></button>
		<button type="button" class="btn min-h-11" title="The {what === 'Starts' ? 'start' : 'end'} goes to the playhead ({what === 'Starts' ? '[' : ']'})" onclick={here}>Set here</button></div>
{/snippet}
{#snippet times(i: number, c: Row)}
	{@render stepper('starts', 'Starts', c.start, (ms) => move(i, -ms), (ms) => move(i, ms), (t) => move(i, t - c.start), () => setHere('start'))}
	{@render stepper('ends', 'Ends', c.end, (ms) => stretch(i, c.end - ms), (ms) => stretch(i, c.end + ms), (t) => stretch(i, t), () => setHere('end'))}
{/snippet}
{#snippet lineActions(cls: string)}
	{@const i = ed.selected!}
	<button type="button" class={cls} title="Split in two at the playhead" onclick={() => ed.split(i, film)}>Split</button>
	<button type="button" class={cls} title="Join with the next line" disabled={i === ed.cues.length - 1} onclick={() => ed.join(i)}>Join</button>
	<button type="button" class={cls} title="Add a line here" onclick={() => ed.add(i)}>Add</button>
	<button type="button" class={cls} title="Delete this line" onclick={() => ed.remove(i)}>Delete</button>
{/snippet}

<div class="editor {panel ? 'editing' : ''} {keyboard ? 'fixed inset-x-0 z-40' : 'h-full'} overflow-y-auto bg-paper" style={keyboard ? `top: ${keyboard.top}px; height: ${keyboard.height}px` : ''}>
	<header class="area-head flex min-h-[60px] flex-wrap items-center gap-x-3 gap-y-1 border-b border-line bg-menu px-3 py-2 max-md:gap-x-1 max-md:px-2">
		<BackLink href={subtitlesHref(itemKey, lang)} label="Subtitles" />
		<div class="flex min-w-0 flex-1 flex-col">
			<h1 class="text-lg leading-snug md:truncate">{phone.current ? `${name} subtitle` : `Edit the ${name} subtitle`}</h1>
			<span class="truncate text-sm text-muted">{phone.current ? saved : label}</span>
		</div>
		<span class="text-sm text-muted max-md:hidden" role="status">{saved}</span>
		<button type="button" class={square} aria-label="Undo" title="Undo (Ctrl Z)" disabled={!ed.canUndo || editing !== null} onclick={ed.undo}><Icon name="undo" /></button>
		<button type="button" class="{square} max-md:hidden" aria-label="Redo" title="Redo (Ctrl Shift Z)" disabled={!ed.canRedo} onclick={ed.redo}><Icon name="redo" /></button>
		<Menu width="w-80" label="More" class={phone.current ? square : 'btn min-h-11'}>
			{#snippet button()}<Icon name="more" size={16} /><span class="max-md:sr-only">More</span>{/snippet}
			<button type="button" class="{menu} md:hidden" disabled={!ed.canRedo} onclick={ed.redo}>Redo</button>
			{#if ed.reference.length}<button type="button" class="{menu} md:hidden" aria-pressed={showRef} onclick={() => (showRef = !showRef)}>{showRef ? 'Hide' : 'Show'} the {refName} line on the video</button>{/if}
			{#if document.fullscreenEnabled}<button type="button" class="{menu} md:hidden" onclick={() => player?.fullScreen()}>Full screen</button>{/if}
			{#if mark}<button type="button" class={menu} disabled={!!ed.busy} onclick={mark}>It is right: mark it as checked<span class="text-xs text-muted">Kept in Metadatarr. Plex does not change</span></button>{/if}
			{#if ed.selected !== null && ed.late[ed.selected] && ed.refOf(ed.selected)}<button type="button" class={menu} onclick={() => move(ed.selected!, ed.refOf(ed.selected!)!.start - line!.start)}>Start with the {refName} line<span class="text-xs text-muted">The current line, {lateText(ed.late[ed.selected])}</span></button>{/if}
			{#if ai && reference && !reference.timing_only && !made}<button type="button" class={menu} disabled={!!ed.busy} onclick={checkFilm}>Is it the right {noun}? Ask AI<span class="text-xs text-muted">Compares some lines, a fraction of a cent</span></button>{/if}
			{#if others.length}<button type="button" class={menu} disabled={!!ed.busy} onclick={() => ed.align(doc!.reference_id || others[0].id)}>Line it all up again<span class="text-xs text-muted">Replaces your edits</span></button>{/if}
			{#if doc?.raw.length && !ed.byHand}<button type="button" class={menu} disabled={!!ed.busy} onclick={() => ed.original()}>Back to the file as it was<span class="text-xs text-muted">Its own text and times</span></button>{/if}
			<a href={ed.href} class={menu} onclick={async (e) => { if (!ed.unsaved) return; e.preventDefault(); await ed.flush(); location.href = ed.href; }}>Download the .srt file</a>
			<button type="button" class={menu} onclick={() => (keys = true)}>Keyboard shortcuts</button>
			{#if doc}
				<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
				<div class="mt-1 border-t border-line px-2.5 py-2 text-sm" onclick={(e) => e.stopPropagation()}>
					<p class="mb-1.5 font-semibold">About this subtitle</p>
					<dl class="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-3 gap-y-2 [&_dt]:text-muted">
						{#if others.length}
							<dt><label for="against">Compared with</label></dt>
							<dd><select id="against" class="field w-full" value={doc.reference_id} disabled={!!ed.busy} title="Another one lines the subtitle up again, and replaces your edits" onchange={(e) => ed.align(+e.currentTarget.value)}>
									{#if !reference}<option value={doc.reference_id}>Nothing</option>{/if}
									{#each others as s (s.id)}<option value={s.id}>{langName(s.language) || 'Unknown language'}, {trackKind(s)}</option>{/each}
								</select></dd>
						{/if}
						<dt>From</dt><dd class="[overflow-wrap:anywhere]">{draftFrom(doc)}</dd>
						{#if !ed.view!.length}<dt>Sync</dt><dd>{ed.view!.analysis.score} %{ed.view!.fit_label && !made && !ed.byHand ? `, after it was lined up (${ed.view!.fit_label})` : ''}</dd>{/if}
						{#if ed.byHand}<dt>Written</dt><dd>{ed.written.toLocaleString()} of {ed.cues.length.toLocaleString()} lines. Empty ones are left out.</dd>{/if}
					</dl>
				</div>
			{/if}
		</Menu>
		<button type="button" class="btn btn-main min-h-11" disabled={!doc || !!ed.busy} onclick={openWrite}>{phone.current ? 'Write…' : 'Write to Plex…'}</button>
	</header>

	<div class="area-video flex min-w-0 flex-col md:min-h-0 md:border-r md:border-line">
		<ClipPlayer bind:this={player} bind:playing {itemKey} {version} {film} reference={ed.reference} cues={videoCues} {pictures} showRef={showRef && !!ed.reference.length} {rate} {loop}
			ontime={onTime} onaudio={(at, data) => wave.add(at, data)} class="video">
			{#if ed.cues.length}<button type="button" class="btn min-h-11" onclick={playPause}><Icon name="play" size={16} />Play</button>{/if}
		</ClipPlayer>
		<div class="flex shrink-0 items-center gap-1 px-2 py-1 md:gap-2 md:px-3 md:py-2">
			<button type="button" class={square} aria-label="Line before" title="Line before (K)" onclick={() => step(-1)}><Icon name="prev" /></button>
			<button type="button" class="{square} !rounded-full bg-select !text-ink" aria-label={playing ? 'Pause' : 'Play'} title="Play or pause (Space)" onclick={playPause}><Icon name={playing ? 'pause' : 'play'} /></button>
			<button type="button" class={square} aria-label="Next line" title="Next line (J)" onclick={() => step(1)}><Icon name="next" /></button>
			<span class="ml-1 font-mono text-sm">{stamp(film)}</span>
			<button type="button" class="ml-auto flex min-h-11 min-w-11 items-center justify-center gap-2 rounded-lg px-2 {repeat ? 'bg-select font-semibold' : 'text-muted hover:text-ink'}" aria-pressed={repeat} title="Repeat this line (R)" onclick={() => (repeat = !repeat)}><Icon name="repeat" /><span class="max-lg:sr-only">Repeat</span></button>
			<button type="button" class="grid min-h-11 min-w-11 place-items-center rounded-lg font-semibold hover:bg-subtle" aria-label="Speed {rate}×" title="Speed" onclick={() => (rate = speeds[(speeds.indexOf(rate) + 1) % speeds.length])}>{rate}×</button>
			{#if ed.reference.length}<button type="button" class="flex min-h-11 min-w-11 items-center justify-center gap-1.5 rounded-lg px-2 max-md:hidden {showRef ? '' : 'text-muted line-through'}" aria-pressed={showRef} aria-label="Show the {refName} line on the video" onclick={() => (showRef = !showRef)}>{#if showRef}<Icon name="check" size={16} />{/if}{refName}</button>{/if}
			{#if document.fullscreenEnabled}<button type="button" class="{square} max-md:hidden" aria-label="Full screen" onclick={() => player?.fullScreen()}><Icon name="full" /></button>{/if}
		</div>
		{#if ed.error || note || plexSync}
			<div class="flex shrink-0 flex-col gap-1 px-4 pb-2 text-sm">
				{#if ed.error}<p class="text-danger" role="alert">{ed.error}</p>{/if}
				{#if note}<p role="status">{note}</p>{/if}
				{#if plexSync}<p>{plexSync}</p>{/if}
			</div>
		{/if}
	</div>

	<div class="area-list relative flex min-h-0 min-w-0 flex-col {sheet ? 'max-md:hidden' : ''}">
		{#if selecting}
			<div class="flex min-h-14 shrink-0 items-center gap-2 border-b border-line px-4">
				<b class="mr-auto" role="status">{chosen.length} line{chosen.length === 1 ? '' : 's'} selected</b>
				<button type="button" class="btn min-h-11" onclick={fromHere}>From here to the end</button>
				<button type="button" class="btn min-h-11" onclick={() => select(false)}>Done</button>
			</div>
		{:else}
			<div class="flex shrink-0 items-center gap-x-4 border-b border-line px-4">
				<div class="flex min-w-0 gap-4 overflow-x-auto" role="tablist" aria-label="Lines shown">
					{#each tabs as t (t.id)}
						<button type="button" role="tab" aria-selected={tab === t.id} class="min-h-12 border-b-2 whitespace-nowrap {tab === t.id ? 'border-accent font-semibold' : 'border-transparent text-muted hover:text-ink'}" onclick={() => (tab = t.id)}>{t.label} <span>{t.n.toLocaleString()}</span></button>
					{/each}
				</div>
				<button type="button" class="{square} ml-auto" aria-label="Find and replace" aria-expanded={finding} onclick={() => { finding = !finding; if (!finding) find = ''; }}><Icon name="search" /></button>
				<button type="button" class="btn min-h-11" disabled={!ed.cues.length} onclick={() => select(true)}>Select</button>
			</div>
			{#if finding}
				<div class="flex shrink-0 items-center gap-2 border-b border-line px-4 py-2">
					<input type="search" class="field min-h-11 min-w-0 flex-1" aria-label="Find a line" placeholder="Find a line…" bind:value={find} />
					<button type="button" class="btn min-h-11" onclick={() => (replacing = true)}>Replace…</button>
				</div>
			{/if}
		{/if}
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div bind:this={list} class="min-h-0 flex-1 overflow-y-auto overscroll-contain" onwheel={unfollow} ontouchmove={unfollow} onpointerdown={(e) => e.target === list && unfollow()}>
			{#if !ed.view}{#if !ed.error}<p class="p-4 text-muted">Loading…</p>{/if}
			{:else}
				<ol>
					{#each shown as i (i)}
						{@const c = ed.cues[i]}
						{@const ref = ed.refOf(i)}
						{@const on = ed.selected === i}
						{@const why = flag(i)}
						<li data-line={i} class="flex items-start border-b border-l-4 border-b-line {on ? 'border-l-ink bg-select' : 'border-l-transparent [contain-intrinsic-size:auto_62px] [content-visibility:auto]'}">
							{#if selecting}<label class="grid min-h-[62px] min-w-11 place-items-center pl-2"><input type="checkbox" class="size-5" checked={picked.has(c)} onchange={() => pick(i)} aria-label="Select the line at {clock(c.start)}" /></label>{/if}
							{#if editing === i && !inPanel}
								<div class="grid min-w-0 flex-1 grid-cols-[72px_minmax(0,1fr)_auto] gap-x-3 px-4 py-2.5">
									<span class="pt-2 font-mono text-sm text-muted">{clock(c.start)}</span>
									<div class="flex min-w-0 flex-col gap-1">
										<textarea bind:this={area} class="field w-full resize-none border-accent py-2 [field-sizing:content]" rows="2" aria-label="{name} text" bind:value={text} onkeydown={typingKeys} onblur={leftText}></textarea>
										<p class="text-xs text-muted">{speed} Enter saves, Shift Enter makes a new line, Esc cancels.</p>
										{#if ref}<p class="whitespace-pre-line text-sm text-muted">{plain(ref.text)}</p>{/if}
									</div>
									<span class="text-right text-sm text-warn">{why[0] ?? ''}</span>
								</div>
							{:else}
								<button type="button" data-line-button class="grid min-h-[62px] min-w-0 flex-1 grid-cols-[72px_minmax(0,1fr)_auto] items-center gap-x-3 px-4 py-2 text-left max-md:grid-cols-[60px_minmax(0,1fr)_auto] max-md:px-3 {on ? '' : 'hover:bg-subtle'}" aria-current={on ? 'true' : undefined} onclick={() => tapRow(i)}>
									<span class="font-mono text-sm {on ? '' : 'text-muted'}">{clock(c.start)}</span>
									<span class="flex min-w-0 flex-col">
										<span class="whitespace-pre-line">{plain(c.text) || '(empty)'}</span>
										<span class="whitespace-pre-line text-sm text-muted">{#if ref && pictures}<PgsCaption {itemKey} stream={pictures} at={Math.round((ref.start + ref.end) / 2)} fallback={plain(ref.text)} />{:else}{plain(ref?.text ?? '')}{/if}</span>
									</span>
									<span class="max-w-32 text-right text-sm text-warn" title={why.join('. ')}>{why[0] ?? ''}</span>
								</button>
							{/if}
						</li>
					{:else}<li class="p-4 text-muted">{find ? 'No line says that.' : tab === 'check' ? 'Nothing to check.' : tab === 'empty' ? 'Every line is written.' : 'There are no lines.'}</li>{/each}
				</ol>
			{/if}
		</div>
		{#if !follow && ed.selected !== null}<button type="button" class="btn absolute bottom-3 left-1/2 min-h-11 -translate-x-1/2 shadow-lg" onclick={() => { follow = true; scrollToCurrent(); }}>Back to the line playing</button>{/if}
	</div>

	{#if panel}
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div class="area-panel flex min-h-0 flex-col gap-2 border-t border-line bg-menu px-4 py-3 md:flex-row md:items-start" onmousedown={(e) => (e.target as Element).closest('button') && e.preventDefault()}>
			<div class="flex min-w-0 flex-1 flex-col gap-1.5 self-stretch">
				{#if editing !== null && ed.refOf(editing)}<p class="text-sm text-muted">{refName}: {plain(ed.refOf(editing)!.text).replace(/\n/g, ' ')}</p>{/if}
				<textarea bind:this={area} class="field min-h-24 w-full flex-1 resize-none border-accent py-2 text-lg" rows="3" aria-label="{name} text" bind:value={text} onkeydown={typingKeys}></textarea>
				<p class="text-sm text-muted">{speed}</p>
			</div>
			<div class="flex shrink-0 gap-2 max-md:justify-end md:w-48 md:flex-col-reverse md:justify-end">
				<button type="button" class="btn min-h-11 max-md:mr-auto" onclick={() => endEdit(false)}>Cancel</button>
				<button type="button" class="btn min-h-11" disabled={editing === ed.cues.length - 1} onclick={nextLine}><Icon name="next" size={16} />Next line</button>
				<button type="button" class="btn btn-main min-h-11" onclick={() => endEdit(true)}><Icon name="check" size={16} />Done</button>
			</div>
		</div>
	{:else}
		{#if sheet && line}
			<div class="area-actions flex flex-col gap-3 border-t border-line bg-menu px-3 py-3">
				<div class="flex items-center"><b class="mr-auto text-lg">Timing</b><button type="button" class="btn min-h-11" onclick={() => (timing = false)}>Done</button></div>
				<p class="whitespace-pre-line">{plain(line.text)}</p>
				{@render times(ed.selected!, line)}
				<div class="flex rounded-lg border border-line bg-field p-0.5" role="group" aria-label="What moves with the start">
					{#each [{ v: false, l: 'Only this line' }, { v: true, l: 'This and all after' }] as o (o.l)}<button type="button" aria-pressed={allAfter === o.v} class="min-h-11 flex-1 rounded-md {allAfter === o.v ? 'bg-select font-semibold' : 'text-muted'}" onclick={() => (allAfter = o.v)}>{o.l}</button>{/each}
				</div>
				<p class="text-sm text-muted">Drag a yellow handle, or play and press “Set here” when the voice starts or stops.</p>
			</div>
		{:else}
			<div class="area-actions flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-line bg-menu px-3 py-2">
				{#if selecting}
					<span class="text-sm text-muted max-md:hidden">Move the {chosen.length} line{chosen.length === 1 ? '' : 's'}</span>
					<div class="flex gap-2 max-md:w-full max-md:overflow-x-auto md:flex-wrap *:shrink-0">
						{#each [[-1000, '1 s earlier'], [-100, '0.1 s earlier'], [100, '0.1 s later'], [1000, '1 s later']] as const as [ms, what] (ms)}<button type="button" class="btn min-h-11" disabled={!chosen.length} onclick={() => shiftPicked(ms)}>{what}</button>{/each}
						<button type="button" class="btn min-h-11" disabled={!chosen.length} onclick={() => shiftPicked(film - chosen[0].start)}>Start at the playhead</button>
					</div>
					<div class="ml-auto flex gap-2">
						<button type="button" class="btn min-h-11" disabled={!inARow} onclick={() => { ed.joinRows(picked); select(false); }}>Join</button>
						<button type="button" class="btn min-h-11" disabled={!chosen.length} onclick={() => { ed.removeRows(picked); picked.clear(); }}><Icon name="trash" size={16} />Delete</button>
					</div>
				{:else if line}
					<button type="button" class="btn min-h-11" onclick={() => editText(ed.selected!)}><Icon name="pencil" size={16} />Edit text</button>
					{#if phone.current}
						<button type="button" class="btn min-h-11" onclick={() => (timing = true)}>Timing</button>
						<button type="button" class="btn ml-auto size-11 !px-0" aria-label="Add a line here" onclick={() => ed.add(ed.selected!)}><Icon name="plus" /></button>
						<Menu label="Split, join, delete, select several" class="btn size-11 !px-0">
							{#snippet button()}<Icon name="more" />{/snippet}
							{@render lineActions(menu)}
							<button type="button" class={menu} onclick={() => select(true)}>Select several</button>
						</Menu>
					{:else}
						{@render times(ed.selected!, line)}
						<div class="ml-auto flex gap-1">{@render lineActions('btn min-h-11 border-transparent bg-transparent')}</div>
					{/if}
				{/if}
			</div>
		{/if}

		<div class="area-timeline min-w-0 border-t border-line bg-menu px-3 py-2 {sheet ? 'max-md:!row-start-3' : ''}">
			<div class="mb-1 flex min-h-11 flex-wrap items-center gap-x-3 gap-y-1 {sheet || selecting ? 'max-md:hidden' : ''}">
				<span class="size-2.5 shrink-0 rounded-full {ed.say.tone === 'ok' ? 'bg-grass' : ed.say.tone === 'warn' ? 'bg-sun' : 'bg-muted'}"></span>
				<p class="min-w-0 max-md:flex-1" role="status"><b class="font-semibold">{ed.say.what}</b> <span class="text-sm text-muted max-md:hidden">{ed.say.more}</span></p>
				{#if ed.slip}
					<button type="button" class="btn min-h-11" disabled={!!ed.busy} onclick={() => { const s = ed.slip; go(s.from); ed.fix([s]); }}>Fix this part</button>
					{#if ed.slips.length > 1}<button type="button" class="btn min-h-11" disabled={!!ed.busy} onclick={() => ed.fix(ed.slips)}>Fix all {ed.slips.length}</button>{/if}
					{#if ed.selected === null || ed.selected < ed.slip.from || ed.selected > ed.slip.to}<button type="button" class="btn min-h-11 max-md:hidden" onclick={() => go(ed.slip.from)}>See it</button>{/if}
				{/if}
			</div>
			<Timeline {ed} {film} picked={selecting ? picked : null} {wave} refLabel={refName} label={name} onscrub={scrub} onscrubend={scrubEnd} ongo={(i) => (selecting ? pick(i) : go(i))} bind:preview />
		</div>

		{#if !coarse.current}
			<div class="area-hints flex flex-wrap items-center gap-x-5 gap-y-1 border-t border-line bg-menu px-4 py-1.5 text-xs text-muted max-md:hidden">
				{#each shortcuts.slice(0, 6) as [k, what] (k)}<span><kbd class="rounded border border-line px-1.5 py-0.5 font-mono">{k}</kbd> {what}</span>{/each}
			</div>
		{/if}
	{/if}
</div>

{#if replacing}<FindReplace {ed} {name} {find} onclose={() => (replacing = false)} />{/if}
{#if keys}
	<Dialog title="Keyboard shortcuts" width="md:w-[26rem]" onclose={() => (keys = false)}>
		<dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2">{#each shortcuts as [k, what] (k)}<dt><kbd class="rounded border border-line px-1.5 py-0.5 font-mono text-sm">{k}</kbd></dt><dd>{what}</dd>{/each}</dl>
	</Dialog>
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

<style>
	/* One page, laid out by areas: the video is the same element at every size. */
	.editor {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		grid-template-rows: auto auto auto auto minmax(12rem, 1fr);
		grid-template-areas: 'head' 'video' 'timeline' 'actions' 'list';
		align-content: stretch;
	}
	.area-head { grid-area: head; }
	.area-video { grid-area: video; }
	.area-list { grid-area: list; }
	.area-actions { grid-area: actions; }
	.area-timeline { grid-area: timeline; }
	.area-panel { grid-area: panel; }
	.area-hints { grid-area: hints; }
	.editor :global(.video) {
		aspect-ratio: 16 / 9;
		max-height: 30dvh;
		flex: none;
	}
	.editor.editing {
		grid-template-rows: auto auto minmax(0, 1fr);
		grid-template-areas: 'head' 'video' 'panel';
	}
	.editor.editing .area-list {
		display: none;
	}
	@media (min-width: 768px) {
		.editor {
			grid-template-columns: 47% minmax(0, 1fr);
			grid-template-rows: auto minmax(16rem, 1fr) auto auto auto;
			grid-template-areas: 'head head' 'video list' 'actions actions' 'timeline timeline' 'hints hints';
		}
		.editor :global(.video) {
			aspect-ratio: auto;
			max-height: none;
			flex: 1 1 0;
		}
		.editor.editing {
			grid-template-rows: minmax(0, 1fr) auto;
			grid-template-areas: 'video list' 'panel panel';
		}
		.editor.editing .area-list {
			display: flex;
		}
		.editor.editing .area-head {
			display: none;
		}
	}
</style>
