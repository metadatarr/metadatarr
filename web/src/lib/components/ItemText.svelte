<script lang="ts">
	import { onDestroy } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';
	import { api, usd, type AIDraft, type AIStatus, type ItemDetail } from '#lib/api.ts';
	import Icon from '#lib/components/Icon.svelte';
	import Menu from '#lib/components/Menu.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { langName } from '#lib/flags.ts';
	import { frame } from '#lib/frame.svelte.ts';
	import { aiFields, setKept, type TextField, type TextKey } from '#lib/item.ts';
	import type { PlexWrite } from '#lib/plexWrite.svelte.ts';

	// Every text of the item, edited in place. A fix only fills the field; one
	// bar writes all the changes to Plex.
	let { item, fields, drafts = $bindable(), changed, busy, write, onchanged }: {
		item: ItemDetail;
		fields: TextField[];
		drafts: Partial<Record<TextKey, string>>;
		changed: number;
		busy: boolean;
		write: (...a: Parameters<PlexWrite['write']>) => Promise<boolean>;
		onchanged: (updated: ItemDetail) => void; // a text was kept, or checked again
	} = $props();

	const phone = new MediaQuery('max-width: 767px');
	$effect(() => {
		frame.busy = phone.current && changed > 0;
		return () => (frame.busy = false);
	});
	const lang = $derived(item.target_language ? langName(item.target_language) : '');
	const now = (f: TextField) => drafts[f.key] ?? f.value;
	const edited = (f: TextField) => now(f) !== f.value;
	const needing = $derived(fields.filter((f) => f.needs && !edited(f)));
	const fillable = $derived(fields.filter((f) => !now(f) && f.tmdb));

	// ---- AI
	let status = $state<AIStatus | null>(null);
	api<AIStatus>('GET', '/api/ai/status').then((s) => (status = s)).catch(() => {});
	let made = $state<Partial<Record<TextKey, AIDraft>>>({});
	let failed = $state<Partial<Record<TextKey, string>>>({});
	let working = $state<TextKey | null>(null);
	async function ask(f: TextField, opts: { web?: boolean; regenerate?: boolean } = {}) {
		working = f.key;
		failed[f.key] = '';
		try {
			const d = await api<AIDraft>('POST', `/api/items/${item.rating_key}/ai/text`, { field: f.key, ...opts });
			made[f.key] = d;
			if (!d.not_found) drafts[f.key] = d.text;
		} catch (e) {
			failed[f.key] = (e as Error).message;
		} finally {
			working = null;
		}
	}
	const price = $derived.by(() => {
		const known = [status?.costs?.translation, status?.costs?.web, status?.costs?.metadata].filter((c) => c !== undefined);
		return known.length ? `about ${usd(known[0])}` : 'a fraction of a cent';
	});
	const verb = (f: TextField) => (f.value ? 'Translate with AI' : 'Write with AI');
	const basis = (d: AIDraft) =>
		d.basis === 'translation' ? `Translated by AI from TMDB's ${langName(d.source_lang ?? '')} text.`
			: d.basis === 'web' ? (d.unverified ? 'Written by AI from a web search, without a source: check it.' : 'Written by AI from a web search:')
				: 'Written by AI from the title, year and genres only: check it.';

	// ---- Keep a text as it is (#285): Metadatarr only, undone from the notice.
	let notice = $state<{ text: string; undo: () => void } | null>(null);
	let noticeTimer: ReturnType<typeof setTimeout> | undefined;
	onDestroy(() => clearTimeout(noticeTimer));
	let keeping = $state(false);
	async function keep(f: TextField, on: boolean) {
		keeping = true;
		failed[f.key] = '';
		clearTimeout(noticeTimer);
		notice = null;
		try {
			const key = item.rating_key;
			onchanged(await setKept(key, f.key, on));
			if (on) {
				notice = { text: `${f.label} kept. Nothing was written to Plex.`, undo: () => keep(f, false) };
				noticeTimer = setTimeout(() => (notice = null), 10_000);
			}
		} catch (e) {
			failed[f.key] = (e as Error).message;
		} finally {
			keeping = false;
		}
	}

	function undo(f: TextField) {
		delete drafts[f.key];
		delete made[f.key];
	}
	function undoAll() {
		drafts = {};
		made = {};
	}
	async function save(e?: SubmitEvent) {
		e?.preventDefault();
		const body = Object.fromEntries(fields.filter(edited).map((f) => [f.key, now(f)]));
		const names = fields.filter(edited).map((f) => f.label.toLowerCase());
		const last = names.pop();
		const ok = await write('PATCH', `/api/items/${item.rating_key}`, { fields: body }, {
			title: `Save ${changed} change${changed > 1 ? 's' : ''} to Plex?`, text: `The ${names.length ? `${names.join(', ')} and ` : ''}${last} will change.`, action: 'Save to Plex'
		});
		if (ok) undoAll();
	}
</script>

<div class="max-w-[62rem]">
	<div class="mb-3 flex min-h-8 flex-wrap items-center justify-between gap-2">
		<p>{!needing.length && changed ? 'Every text is ready to save.' : needing.length ? `${needing.length} text${needing.length > 1 ? 's need' : ' needs'} work.` : 'The texts are fine.'}{lang ? ` This library is in ${lang}.` : ''}</p>
		{#if fillable.length > 1}<button type="button" class="btn" onclick={() => fillable.forEach((f) => (drafts[f.key] = f.tmdb))}>Use TMDB for all empty ones</button>{/if}
	</div>
	<form id="texts" class="panel divide-y divide-line" onsubmit={save}>
		{#each fields as f (f.key)}
			{@const d = made[f.key]}
			{@const mine = edited(f)}
			<div class="grid gap-x-4 gap-y-2 px-4 py-3.5 @3xl:grid-cols-[150px_minmax(0,1fr)]">
				<div class="flex items-start gap-2.5 @3xl:flex-col @3xl:gap-1">
					<label for="text-{f.key}" class="font-semibold">{f.label}</label>
					{#if mine}<StatusChip tone="run" label="Changed, not saved" />{:else}<StatusChip tone={f.status.tone} label={f.status.label} />{/if}
				</div>
				<div class="min-w-0">
					{#if f.key === 'summary'}
						<textarea id="text-{f.key}" rows="5" class="field w-full resize-y py-2 {mine ? 'border-accent' : ''}" value={now(f)} oninput={(e) => (drafts[f.key] = e.currentTarget.value)}></textarea>
					{:else}
						<input id="text-{f.key}" class="field w-full {mine ? 'border-accent' : ''}" inputmode={f.key === 'year' ? 'numeric' : undefined} autocomplete="off" value={now(f)} oninput={(e) => (drafts[f.key] = e.currentTarget.value)} />
					{/if}
					<div class="mt-1.5 flex flex-wrap items-start justify-between gap-x-4 gap-y-2 text-sm">
						<div class="min-w-0 flex-1 basis-60 text-muted">
							{#if f.kept && !mine}
								<p>You keep this {f.label.toLowerCase()}. It is not checked for {lang} again unless it changes in Plex.</p>
								{#if f.tmdb && f.tmdb !== f.value}<p class="line-clamp-2">TMDB, in {lang}: <span class="text-ink">{f.tmdb}</span></p>{/if}
							{:else if mine}
								{#if d && !d.not_found && now(f) === d.text}<p class={d.unverified || d.basis === 'metadata' ? 'text-warn' : ''}>{basis(d)} {d.cached ? 'Kept from before, no cost.' : d.cost > 0 ? `It cost ${usd(d.cost)}.` : ''} Read it before saving.</p>
									{#each d.citations as c (c.url)}<a class="block truncate text-link underline underline-offset-2" href={c.url} target="_blank" rel="noopener noreferrer">{c.title}</a>{/each}{/if}
								<p class="line-clamp-3">Was: {f.value || 'empty'}</p>
							{:else if f.tmdb && f.tmdb !== f.value}
								<p class={f.needs ? '' : 'line-clamp-2'}>TMDB{['title', 'tagline', 'summary'].includes(f.key) && item.tmdb?.target ? `, in ${lang}` : ''}: <span class="text-ink">{f.tmdb}</span></p>
							{:else if f.needs && (item.tmdb || status?.configured)}<p>{#if item.tmdb}TMDB has no {lang} {f.label.toLowerCase()}.{' '}{/if}{#if status?.configured}AI can {f.value ? 'translate this one' : 'write one'}, {price}. You read it before saving.{/if}</p>
							{:else if f.key === 'sort_title' && !f.value}<p>Plex sorts it by its title. Fill it to sort it elsewhere.</p>{/if}
							{#if d?.not_found}<p class="text-warn">AI found nothing reliable, so the field stays as it was.</p>{/if}
							{#if failed[f.key]}<p class="text-danger" role="alert">{failed[f.key]}</p>{/if}
						</div>
						<div class="flex flex-wrap justify-end gap-2">
							{#if mine}
								{#if f.tmdb && now(f) !== f.tmdb}<button type="button" class="btn" onclick={() => (drafts[f.key] = f.tmdb)}>Use TMDB</button>{/if}
								<button type="button" class="btn" onclick={() => undo(f)}>Undo</button>
							{:else}
								{#if f.kept}<button type="button" class="btn" disabled={keeping} onclick={() => keep(f, false)}>Check it again</button>
								{:else if f.foreign}<button type="button" class="btn" disabled={keeping} onclick={() => keep(f, true)}>Keep this {f.label.toLowerCase()}</button>{/if}
								{#if f.tmdb && f.tmdb !== f.value}<button type="button" class="btn" onclick={() => (drafts[f.key] = f.tmdb)}>Use it</button>{/if}
							{/if}
							{#if status?.configured && aiFields.includes(f.key)}
								{#if f.needs && !mine && !f.tmdb}
									<button type="button" class="btn" disabled={working !== null} onclick={() => ask(f)}><Icon name="ai" size={16} />{working === f.key ? 'Writing…' : verb(f)}</button>
								{/if}
								<Menu label="AI for the {f.label.toLowerCase()}" width="w-72">
									{#snippet button()}{#if working === f.key && (mine || f.tmdb || !f.needs)}Writing…{:else if f.needs && !mine && !f.tmdb}<Icon name="down" size={16} />{:else}<Icon name="ai" size={16} />AI<Icon name="down" size={14} />{/if}{/snippet}
									{#each [
										...(d ? [{ label: 'Try again', hint: `A new answer, ${price}`, opts: { regenerate: true } }] : [{ label: verb(f), hint: `It fills the field, ${price}`, opts: {} }]),
										...(status.web_search ? [{ label: 'Without a web search', hint: 'Only from what TMDB and Plex know', opts: { web: false, regenerate: !!d } }] : [])
									] as o (o.label)}
										<button type="button" class="block min-h-11 w-full rounded-md px-2.5 py-1.5 text-left hover:bg-subtle" disabled={working !== null} onclick={() => ask(f, o.opts)}>{o.label}<span class="block text-xs text-muted">{o.hint}</span></button>
									{/each}
								</Menu>
							{/if}
						</div>
					</div>
				</div>
			</div>
		{/each}
	</form>
	{#if notice}
		<div class="fixed inset-x-3 bottom-[calc(72px+env(safe-area-inset-bottom))] z-30 mx-auto flex w-fit max-w-full items-center gap-4 rounded-lg border border-line bg-menu px-4 py-2.5 shadow-lg md:bottom-10" role="status">
			<span>{notice.text}</span>
			<button type="button" class="min-h-11 font-semibold text-link underline" onclick={() => notice?.undo()}>Undo</button>
		</div>
	{/if}
	{#if item.tmdb && !item.tmdb.target}<p class="mt-3 text-sm text-muted">TMDB has nothing in {lang || 'the library\'s language'} for it. It has: {item.tmdb.languages.map(langName).join(', ') || 'no translation'}.</p>{/if}
</div>

{#if changed}
	<div class="sticky bottom-0 z-10 -mx-4 mt-4 -mb-4 flex flex-wrap items-center gap-x-3 gap-y-2 border-t border-line bg-select px-4 py-2.5 @3xl:-mx-6 @3xl:px-6 max-md:bg-menu max-md:pb-[calc(12px+env(safe-area-inset-bottom))]" role="region" aria-label="Changes to save">
		<b class="max-md:sr-only">{changed} change{changed > 1 ? 's' : ''} to save</b>
		<span class="flex-1 text-sm text-muted max-md:hidden">Plex keeps your text, even after it refreshes the {item.type === 'movie' ? 'film' : 'item'}.</span>
		<button type="button" class="btn md:border-transparent md:bg-transparent" disabled={busy} onclick={undoAll}>Undo all</button>
		<button type="submit" form="texts" class="btn btn-main max-md:flex-1" disabled={busy}>{busy ? 'Saving…' : phone.current ? `Save ${changed} change${changed > 1 ? 's' : ''} to Plex` : 'Save to Plex'}</button>
	</div>
{/if}
