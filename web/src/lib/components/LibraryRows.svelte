<script lang="ts">
	import Icon from '#lib/components/Icon.svelte';
	import Poster from '#lib/components/Poster.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { bytes } from '#lib/api.ts';
	import { langName } from '#lib/flags.ts';
	import {
		addedOf, aiOf, audioOf, columnNames, failingOf, fill, fixedOptions, healthOf, imagesOf, kidsOf, linksOfRow, linkStatus, sizeOf, subHint, subsOf, subStatus, syncOf, textOf, trackLabel,
		updatedOf, type Column, type Entry, type Row, type Sort, type SortKey, type Status, type Sub
	} from '#lib/library.ts';
	import { ago } from '#lib/time.ts';

	// The list's lines: a table, or on a phone two-line rows. A line with
	// several episodes opens on them. A click opens the item beside the list.
	let { rows, entries, columns, sort, selected, opened, lang, min, threshold, phone, picking, checkNames, unlinkedOnly, onopen, onselect, onsort }: {
		rows: Row[];
		entries: Entry[]; // every item, for the seasons and episodes of an opened line
		columns: Column[];
		sort: Sort;
		selected: Set<string>; // rating keys
		opened: string; // the item in the details panel
		lang: string;
		min: number;
		threshold: number;
		phone: boolean;
		picking: boolean; // phone: a tap selects
		checkNames: Record<string, string>;
		unlinkedOnly: boolean; // the "No hard link" view: sizes of the files without one
		onopen: (r: Row) => void;
		onselect: (keys: string[], on: boolean) => void;
		onsort: (by: SortKey) => void;
	} = $props();

	let unfolded = $state(new Set<string>());
	type Line = { row: Row; depth: number };
	const lines = $derived.by(() => {
		const out: Line[] = [];
		const add = (row: Row, depth: number) => {
			out.push({ row, depth });
			if (row.kids && unfolded.has(row.key)) for (const k of kidsOf(row, entries)) add(k, depth + 1);
		};
		for (const r of rows) add(r, 0);
		return out;
	});
	function fold(key: string) {
		const next = new Set(unfolded);
		if (!next.delete(key)) next.add(key);
		unfolded = next;
	}

	const keysOf = (r: Row) => r.entries.map((e) => e.item.rating_key);
	const all = (r: Row) => r.entries.every((e) => selected.has(e.item.rating_key));
	const some = (r: Row) => r.entries.some((e) => selected.has(e.item.rating_key));
	let last = -1;
	function tick(i: number, e: MouseEvent) {
		const on = !all(lines[i].row);
		const from = e.shiftKey && last >= 0 && last < lines.length ? last : i;
		onselect(lines.slice(Math.min(from, i), Math.max(from, i) + 1).flatMap((l) => keysOf(l.row)), on);
		last = i;
	}
	const everything = $derived(rows.length > 0 && rows.every(all));

	// A plain click opens the item here; a modified one follows the link (new tab).
	function open(r: Row, i: number, e: MouseEvent) {
		if (e.defaultPrevented || (e.target as Element).closest('input, button, a:not([data-open])')) return;
		if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
		e.preventDefault();
		if (picking) tick(i, e);
		else onopen(r);
	}

	const right: Column[] = ['sync', 'ai', 'health', 'updated', 'size'];
	const size = (r: Row) => {
		const n = sizeOf(r, unlinkedOnly);
		return n === null ? '–' : bytes(n);
	};
	// "2 files" beside a film that has several, where hard links are shown.
	const several = (r: Row) => (columns.includes('hardlink') && r.entries.length === 1 && r.entries[0].links?.items.length === 1 && r.entries[0].links.files > 1 ? r.entries[0].links.files : 0);
	const detailOf = (r: Row) => [r.detail, several(r) ? `${several(r)} files` : ''].filter(Boolean).join(' · ');
	const heading = (c: Column) => (c === 'state' && !columns.includes('track') ? fill('{lang} subtitle', min, lang) : fill(columnNames[c], min, lang));
	const aria = (by: SortKey) => (sort.by === by ? (sort.desc ? 'descending' : 'ascending') : 'none');
	const when = (t: number) => (t ? ago(new Date(t * 1000).toISOString()).replace(' ago', '') : '–');
	const day = (t: number) => (t ? new Date(t * 1000).toLocaleString() : 'Unknown');
	const typeNames = { movie: 'Film', show: 'Show', season: 'Season', episode: 'Episode', collection: 'Collection' };
	const choice = (f: 'link' | 'logo', v = '') => {
		const o = fixedOptions[f]!.find((x) => x.value === v);
		return o ? { tone: o.tone ?? 'neutral', label: fill(o.label, min, lang) } : null;
	};
	const stateHref = (subs: Sub[]) => {
		const s = subs.length === 1 ? subs[0] : null;
		return s?.state === 'review' ? '/review' : s?.state === 'progress' ? (s.row.work?.job_id ? `/jobs/${s.row.work.job_id}` : '/jobs/find') : undefined;
	};
	// What the phone's second line of a row says, as chips.
	const chips = (r: Row): Status[] => {
		const sub = subStatus(subsOf(r), min);
		const has = (c: Column) => columns.includes(c);
		const link = has('hardlink') ? linkStatus(linksOfRow(r)) : null;
		const list = [...(link ? [link] : []), ...(has('images') ? imagesOf(r) : []), ...(has('text') ? textOf(r) : []), ...(has('logo') ? [choice('logo', r.open.logo)] : []), ...(has('link') ? [choice('link', r.open.link)] : [])];
		if (has('state') && sub && (sub.tone !== 'ok' || !list.length)) list.unshift(sub);
		const out = list.filter((s) => s !== null);
		return out.length || !has('images') ? out : [{ tone: 'ok', label: 'Nothing missing' }];
	};
	const bars = { ok: 'bg-grass', fix: 'bg-cherry', work: 'bg-sky', other: 'bg-sun' };
	function share(subs: Sub[]) {
		const n = { ok: 0, fix: 0, work: 0, other: 0 };
		for (const { state: s } of subs) {
			if (s === 'ignored') continue;
			n[s === 'synced' ? 'ok' : s === 'missing' || s === 'desync' || s === 'low' ? 'fix' : s === 'progress' || s === 'review' ? 'work' : 'other']++;
		}
		return { n, label: `${n.ok} in sync, ${n.fix} to fix, ${n.work} in progress or to review, ${n.other} not measured or without a reference` };
	}
	const versions = (r: Row) => (r.entries.length === 1 ? (subsOf(r).length === 1 ? (subsOf(r)[0].row.versions ?? []) : []) : []);
</script>

{#snippet few(list: Status[])}
	{#if list.length}
		<span class="inline-flex items-center gap-1.5" title={list.map((s) => s.label).join(', ')}><StatusChip {...list[0]} />{#if list.length > 1}<span class="text-xs text-muted">+{list.length - 1}</span>{/if}</span>
	{:else}<span class="text-muted">Good</span>{/if}
{/snippet}

{#snippet state(r: Row)}
	{@const subs = subsOf(r)}
	{@const st = subStatus(subs, min)}
	{#if !st}<span class="text-muted">–</span>
	{:else}<StatusChip {...st} href={stateHref(subs)} title={subs.length === 1 ? subHint(subs[0].row, threshold) : share(subs).label} />{/if}
{/snippet}

{#snippet cell(c: Column, r: Row)}
	{#if c === 'images'}{@render few(imagesOf(r))}
	{:else if c === 'text'}{#if r.open.type === 'season' && r.entries.length === 1}<span class="text-muted">–</span>{:else}{@render few(textOf(r))}{/if}
	{:else if c === 'state'}{@render state(r)}
	{:else if c === 'track'}
		{@const subs = subsOf(r)}
		{#if subs.length > 1}
			{@const s = share(subs)}
			<span class="flex h-2 w-24 gap-px overflow-hidden rounded-full" role="img" aria-label={s.label} title={s.label}>
				{#each Object.entries(s.n) as [k, n] (k)}{#if n}<span class={bars[k as keyof typeof bars]} style="flex:{n};min-width:4px"></span>{/if}{/each}
			</span>
		{:else}<span class={trackLabel(subs) === 'None' ? 'text-muted' : ''}>{trackLabel(subs) || '–'}</span>{/if}
	{:else if c === 'hardlink'}
		{@const st = linkStatus(linksOfRow(r))}
		{#if st}<StatusChip {...st} />{:else}<span class="text-muted">–</span>{/if}
	{:else if c === 'size'}{size(r)}
	{:else if c === 'library'}{r.entries[0].library}
	{:else if c === 'type'}{typeNames[r.open.type]}
	{:else if c === 'audio'}<span class="block max-w-40 truncate" title={audioOf(r)}>{audioOf(r) || '–'}</span>
	{:else if c === 'sync'}{syncOf(r) === null ? '–' : `${syncOf(r)} %`}
	{:else if c === 'ai'}{aiOf(r) ?? '–'}
	{:else if c === 'health'}{healthOf(r) === null ? '–' : `${Math.round(healthOf(r)!)} %`}
	{:else if c === 'logo' || c === 'link'}
		{@const o = choice(c, r.open[c])}
		{#if o}<StatusChip {...o} />{:else}<span class="text-muted">In Plex</span>{/if}
	{:else if c === 'checks'}
		{@const f = failingOf(r)}
		<span class="block max-w-64 truncate" title={f.map((id) => checkNames[id] ?? id).join('\n')}>{f.length ? f.map((id) => checkNames[id] ?? id).join(', ') : 'None'}</span>
	{:else}
		{@const t = c === 'added' ? addedOf(r) : updatedOf(r)}
		<span title={day(t)}>{when(t)}</span>
	{/if}
{/snippet}

{#snippet box(r: Row, i: number)}
	<input type="checkbox" aria-label="Select {r.title} {r.detail}" checked={all(r)} indeterminate={!all(r) && some(r)} onclick={(e) => tick(i, e)} />
{/snippet}
{#snippet unfold(r: Row)}
	{#if r.kids}
		<button type="button" class="-ml-1 grid size-6 shrink-0 place-items-center rounded text-muted hover:text-ink max-md:size-11" aria-expanded={unfolded.has(r.key)}
			aria-label="{unfolded.has(r.key) ? 'Hide' : 'Show'} the episodes of {r.title} {r.detail}" onclick={() => fold(r.key)}><Icon name={unfolded.has(r.key) ? 'down' : 'right'} size={14} /></button>
	{/if}
{/snippet}

{#if phone}
	<ul>
		{#each lines as { row: r, depth }, i (r.key)}
			<!-- The title inside is a link: the keyboard goes through it. -->
			<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
			<li class="flex min-h-[82px] items-center gap-3 border-b border-line px-4 py-2 {some(r) ? 'bg-select' : ''}" style="padding-left:{16 + depth * 16}px" onclick={(e) => open(r, i, e)}>
				{#if picking}<span class="grid size-6 shrink-0 place-items-center">{@render box(r, i)}</span>{/if}
				<Poster row={r} width={80} class="h-[50px] w-[34px] rounded" />
				<div class="min-w-0 flex-1">
					<a data-open href="/items/{r.open.rating_key}" class="block truncate text-lg leading-5 font-semibold">{r.title}</a>
					<span class="block truncate text-xs leading-5 text-muted">{detailOf(r)}{columns.includes('added') && addedOf(r) ? ` · added ${ago(new Date(addedOf(r) * 1000).toISOString())}` : ''}</span>
					<span class="flex flex-wrap gap-1">{#each chips(r).slice(0, 3) as s (s.label)}<StatusChip {...s} />{/each}{#if chips(r).length > 3}<span class="text-xs leading-5 text-muted">+{chips(r).length - 3}</span>{/if}</span>
				</div>
				{#if columns.includes('ai') && aiOf(r) !== null}<span class="font-mono text-xs">{aiOf(r)}</span>{/if}
				{#if columns.includes('size')}<span class="shrink-0 font-mono text-xs">{size(r)}</span>{/if}
				{#if r.kids}{@render unfold(r)}{:else}<Icon name="right" size={16} class="text-muted" />{/if}
			</li>
		{/each}
	</ul>
{:else}
	<table class="w-full border-separate border-spacing-0 text-base">
		<thead class="sticky top-0 z-10 bg-card text-xs text-muted">
			<tr class="h-[38px] *:border-b *:border-line *:font-medium">
				<th scope="col" class="w-10 pl-3 text-left"><input type="checkbox" aria-label="Select every row" checked={everything}
					onchange={() => onselect(rows.flatMap(keysOf), !everything)} /></th>
				{#each ['title', ...columns] as const as c (c)}
					<th scope="col" aria-sort={aria(c)} class="px-2.5 whitespace-nowrap {right.includes(c as Column) ? 'text-right' : 'text-left'}">
						<button type="button" class="hover:text-ink {sort.by === c ? 'text-ink' : ''}" onclick={() => onsort(c)}>{c === 'title' ? 'Title' : heading(c)}{sort.by === c ? (sort.desc ? ' ↓' : ' ↑') : ''}</button>
					</th>
				{/each}
			</tr>
		</thead>
		<tbody>
			{#each lines as { row: r, depth }, i (r.key)}
				{@const vs = versions(r)}
				<tr class="h-[45px] cursor-pointer *:border-b *:border-line {some(r) || r.open.rating_key === opened ? 'bg-select' : 'hover:bg-subtle'}" onclick={(e) => open(r, i, e)}>
					<td class="pl-3">{@render box(r, i)}</td>
					<td class="w-full max-w-0 min-w-44 px-2.5">
						<div class="flex items-center gap-2.5" style="padding-left:{depth * 22}px">
							<Poster row={r} width={80} class="h-8 w-[22px] rounded-[3px]" />
							<a data-open href="/items/{r.open.rating_key}" class="max-w-[calc(100%-4rem)] shrink-0 truncate font-semibold hover:underline" title={r.title}>{r.title}</a>
							<span class="min-w-0 truncate text-muted" title={detailOf(r)}>{detailOf(r)}</span>
							{#if vs.length > 1}<span class="shrink-0 text-xs text-muted" title={vs.map((v) => `${v.resolution || 'Version'}: ${v.external.map(langName).join(', ') || 'no external subtitle'}`).join('\n')}>{vs.length} versions</span>{/if}
							{@render unfold(r)}
						</div>
					</td>
					{#each columns as c (c)}
						<td class="px-2.5 whitespace-nowrap {right.includes(c) ? 'text-right font-mono text-xs' : ''} {['library', 'type', 'added', 'audio', 'updated', 'checks'].includes(c) ? 'text-muted' : ''}">{@render cell(c, r)}</td>
					{/each}
				</tr>
			{/each}
		</tbody>
	</table>
{/if}
