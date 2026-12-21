<script lang="ts">
	import { onDestroy } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';
	import { goto } from '$app/navigation';
	import { api, usd, type AIJobList } from '#lib/api.ts';
	import Icon from '#lib/components/Icon.svelte';
	import JobView from '#lib/components/JobView.svelte';
	import Menu from '#lib/components/Menu.svelte';
	import Screen from '#lib/components/Screen.svelte';
	import SidePanel from '#lib/components/SidePanel.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { jobKinds, jobRows, jobStates, kindName, type JobRow } from '#lib/jobs.ts';
	import { listParams } from '#lib/nav.svelte.ts';
	import { ago } from '#lib/time.ts';

	// Everything done in the background, in one list: where it is and what it waits
	// for. A row opens the job beside the list, on a phone on its own page.
	let data = $state.raw<AIJobList | null>(null);
	let error = $state('');
	let timer: ReturnType<typeof setTimeout> | undefined;
	let gone = false;
	async function load() {
		clearTimeout(timer);
		try {
			data = await api<AIJobList>('GET', '/api/jobs');
			error = '';
		} catch (e) {
			error = (e as Error).message;
		}
		if (!gone && (data?.running || data?.plans?.some((p) => p.state !== 'priced'))) timer = setTimeout(load, 5000);
	}
	load();
	onDestroy(() => {
		gone = true;
		clearTimeout(timer);
	});

	// ---- Filters and the opened job, kept in the URL
	const params = listParams('jobs');
	const list = (k: string) => params.get(k).split(',').filter(Boolean);
	const old: Record<string, string> = { in_review: 'waiting', ready: 'waiting', uploaded: 'done', cancelled: 'done' }; // old links
	let states = $state(list('state').map((s) => old[s] ?? s));
	let kinds = $state(list('kind'));
	let opened = $state(new URLSearchParams(location.search).get('job') ?? '');
	$effect(() => params.save({ state: states.join(','), kind: kinds.join(','), job: opened }));

	// "Clear finished" hides what was finished by then, in this browser. Nothing is deleted.
	const KEY = 'metadatarr.jobs.cleared';
	const read = () => {
		try {
			return localStorage.getItem(KEY) ?? '';
		} catch {
			return '';
		}
	};
	let cleared = $state(read());
	function clear(at: string) {
		cleared = at;
		try {
			localStorage.setItem(KEY, at);
		} catch {
			// storage unavailable: hidden on this page only
		}
	}

	const every = $derived(data ? jobRows(data) : []);
	const finished = (r: JobRow) => r.state === 'done' || r.state === 'failed';
	const rows = $derived(every.filter((r) => !finished(r) || r.updated > cleared));
	const hidden = $derived(every.length - rows.length);
	const [byState, byKind] = $derived([rows.filter((r) => !kinds.length || kinds.includes(r.kind)), rows.filter((r) => !states.length || states.includes(r.state))]);
	const shown = $derived(byState.filter((r) => !states.length || states.includes(r.state)));
	const facets = $derived([
		{ name: 'State', on: states, set: (v: string[]) => (states = v), options: jobStates.map((s) => ({ ...s, n: byState.filter((r) => r.state === s.value).length })) },
		{ name: 'Kind', on: kinds, set: (v: string[]) => (kinds = v), options: jobKinds.map((k) => ({ ...k, tone: undefined, n: byKind.filter((r) => r.kind === k.value).length })).filter((k) => k.n || kinds.includes(k.value)) }
	]);
	const toggle = (on: string[], v: string) => (on.includes(v) ? on.filter((x) => x !== v) : [...on, v]);
	const dots = { ok: 'bg-grass', danger: 'bg-cherry', run: 'bg-sky', wait: 'bg-wait', warn: 'bg-sun', neutral: 'bg-muted' };

	// ---- What can be done
	let busy = $state(false);
	let said = $state('');
	const failed = $derived(shown.flatMap((r) => r.retry));
	async function retry(ids: number[]) {
		busy = true;
		try {
			const r = await api<{ retried: number[]; skipped: number[] }>('POST', '/api/jobs/retry', { ids });
			said = `${r.retried.length} started again${r.skipped.length ? `, ${r.skipped.length} had nothing to try again` : ''}.`;
			await load();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
	const phone = new MediaQuery('max-width: 767px');
	function open(e: MouseEvent, r: JobRow) {
		if ((e.target as Element).closest('a, button') && !(e.target as Element).closest('a[data-row]')) return;
		if (e.ctrlKey || e.metaKey || e.shiftKey) return;
		e.preventDefault();
		if (r.view && !phone.current) opened = r.view;
		else goto(r.href);
	}
	const cols = $derived(`md:grid md:items-center ${opened ? 'md:gap-2.5 md:grid-cols-[minmax(0,1fr)_144px_106px_66px]' : 'md:gap-4 md:grid-cols-[minmax(0,1fr)_170px_150px_90px]'}`);
</script>

<svelte:head><title>Jobs · Metadatarr</title></svelte:head>

{#snippet choices(f: (typeof facets)[number])}
	{#each f.options as o (o.value)}
		<label class="flex min-h-[29px] cursor-pointer items-center gap-2.5 rounded-md px-1 hover:bg-subtle max-md:min-h-11">
			<input type="checkbox" checked={f.on.includes(o.value)} onchange={() => f.set(toggle(f.on, o.value))} />
			{#if o.tone}<span class="size-2 shrink-0 rounded-full {dots[o.tone]}" aria-hidden="true"></span>{/if}
			<span class="min-w-0 flex-1 truncate">{o.label}</span><span class="font-mono text-xs text-muted">{o.n.toLocaleString()}</span>
		</label>
	{/each}
{/snippet}
{#snippet side()}
	<aside aria-label="Filters" class="hidden w-[262px] shrink-0 flex-col gap-2.5 overflow-y-auto border-r border-line p-3 lg:flex">
		<div class="flex items-center justify-between px-0.5"><span class="text-lg font-semibold">Filters</span>
			<button type="button" class="text-sm text-link hover:underline {states.length || kinds.length ? '' : 'invisible'}" onclick={() => (states = kinds = [])}>Clear</button></div>
		{#each facets as f (f.name)}<section class="panel px-3 py-2"><h2 class="pb-1 text-sm">{f.name}</h2>{@render choices(f)}</section>{/each}
	</aside>
{/snippet}
{#snippet bar()}
	<div class="flex shrink-0 gap-2 border-b border-line px-4 py-2 lg:hidden">
		{#each facets as f, i (f.name)}
			<Menu stay class="btn rounded-full font-normal text-muted" width="w-64" start={i === 0}>
				{#snippet button()}{f.name} <b class="text-ink">{f.on.length === 0 ? 'All' : f.on.length === 1 ? (f.options.find((o) => o.value === f.on[0])?.label ?? f.on[0]) : f.on.length}</b><Icon name="down" size={14} />{/snippet}
				{@render choices(f)}
			</Menu>
		{/each}
	</div>
	{#if shown.length}<div class="{cols} hidden shrink-0 border-b border-line px-3 py-2 text-sm font-semibold text-muted"><span>What</span><span>State</span><span>What you can do</span><span class="text-right">When</span></div>{/if}
{/snippet}
{#snippet actions()}
	{#if failed.length > 1}<button type="button" class="btn" disabled={busy} onclick={() => retry(failed)}>Try the {failed.length} failed again</button>{/if}
	{#if rows.some(finished)}<button type="button" class="btn" title="Hides what is done or failed. Nothing is deleted" onclick={() => clear(new Date().toISOString())}>Clear finished</button>{/if}
{/snippet}
{#snippet panel()}
	{#if opened && !phone.current}
		<SidePanel href="/jobs/{opened}" onclose={() => (opened = '')} width="w-[min(400px,100%)]">
			<JobView view={opened} onchanged={load} ongone={() => { opened = ''; load(); }} />
		</SidePanel>
	{/if}
{/snippet}

<Screen title="Jobs" sub={!data ? '' : phone.current ? `${data.running} running · this month ${usd(data.spent_month)}` : `${rows.length} in all`} listed="{shown.length.toLocaleString()} job{shown.length === 1 ? '' : 's'}" flush {side} {bar} {actions} {panel}>
	{#if error}<p class="px-4 py-3 text-danger" role="alert">{error}</p>{/if}
	{#if said}<p class="border-b border-line px-4 py-2 text-muted" role="status">{said}</p>{/if}
	{#if !data}{#if !error}<p class="p-4 text-muted">Loading…</p>{/if}
	{:else}
		<ul class="divide-y divide-line {shown.length ? 'border-b border-line' : ''}">
			{#each shown as r (r.key)}
				{@const again = r.state === 'failed' && r.retry.length}
				<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
				<li class="{cols} flex min-h-[57px] cursor-pointer items-center gap-3 px-3 py-2 max-md:px-4 max-md:py-3.5 {opened && r.view === opened ? 'bg-select' : 'hover:bg-subtle'}" onclick={(e) => open(e, r)}>
					<div class="min-w-0 max-md:flex-1"><a data-row href={r.href} class="block truncate font-semibold hover:underline" title={r.title}>{r.title}</a>
						<span class="block truncate text-sm {r.state === 'failed' ? 'text-danger' : 'text-muted'}" title={r.note}><span class="text-muted">{kindName(r.kind)}{phone.current ? ` · ${ago(r.updated)}` : ''}</span>{r.note && !phone.current ? ` · ${r.note}` : ''}</span></div>
					<span><StatusChip tone={r.tone} label={r.label} /></span>
					<span class="max-md:hidden">{#if r.act}<a href={r.act.href} class="btn">{r.act.label}</a>{:else if again}<button type="button" class="btn" disabled={busy} onclick={() => retry(r.retry)}>Try again</button>{/if}</span>
					<span class="text-right text-sm text-muted max-md:hidden">{ago(r.updated)}</span>
					<Icon name="right" size={16} class="shrink-0 text-muted md:hidden" />
				</li>
			{/each}
		</ul>
		{#if !shown.length}
			<div class="mx-auto max-w-md px-4 py-16 text-center"><Icon name="jobs" size={32} class="mx-auto text-muted" />
				<h2 class="mt-3 text-xl">{rows.length ? 'No job like that' : 'No job here'}</h2>
				<p class="mt-1 text-muted">{rows.length ? 'Other filters may show some.' : 'Searches, translations and changes to many items show here while they run, and after.'}</p>
				{#if rows.length}<button type="button" class="btn mt-4" onclick={() => (states = kinds = [])}>Clear the filters</button>{:else}<a href="/library" class="btn btn-main mt-4">Choose items in the Library</a>{/if}</div>
		{/if}
		{#if hidden}<p class="px-4 py-3 text-sm text-muted">{hidden.toLocaleString()} finished job{hidden === 1 ? '' : 's'} cleared. <button type="button" class="text-link underline underline-offset-2" onclick={() => clear('')}>Show {hidden === 1 ? 'it' : 'them'}</button></p>{/if}
	{/if}
</Screen>
