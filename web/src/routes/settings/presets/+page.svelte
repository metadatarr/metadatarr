<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { api, usd, type AIPreset, type ListItem } from '#lib/api.ts';
	import { checksMin, loadChecksMin } from '#lib/checksMin.svelte.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Menu from '#lib/components/Menu.svelte';
	import PresetEditor from '#lib/components/PresetEditor.svelte';
	import SettingsScreen from '#lib/components/SettingsScreen.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { careLine, episodeCost, modelsLine } from '#lib/presets.ts';

	// AI translation presets (#180): which models translate and how carefully.
	// One is the default; a show or a film can be given another here or on its page.
	loadChecksMin();

	let presets = $state.raw<AIPreset[] | null>(null);
	let error = $state('');
	let notice = $state('');
	let removing = $state.raw<AIPreset | null>(null);

	async function load() {
		presets = (await api<{ presets: AIPreset[] }>('GET', '/api/ai/presets')).presets;
	}
	async function run(fn: () => Promise<unknown>, done = '') {
		error = '';
		notice = '';
		try {
			await fn();
			await load();
			notice = done;
		} catch (e) {
			error = (e as Error).message;
		}
	}
	run(async () => {});

	const base = $derived(presets?.find((p) => p.is_default));
	const uses = $derived((presets ?? []).flatMap((p) => p.used_by).toSorted((a, b) => a.title.localeCompare(b.title)));
	// ?edit= and ?copy= hold the preset being edited, so that Back returns to the list.
	const editing = $derived.by(() => {
		const q = page.url.searchParams;
		const from = presets?.find((p) => p.id === Number(q.get('copy') ?? q.get('edit')));
		return from && { from, copy: q.has('copy') };
	});
	const film = (type: string) => (type === 'movie' ? ' (film)' : '');
	function edit(from: AIPreset, copy = false) {
		notice = '';
		error = '';
		goto(`?${copy ? 'copy' : 'edit'}=${from.id}`);
		document.querySelector('[data-scroll]')?.scrollTo(0, 0);
	}
	const close = () => goto('/settings/presets', { replaceState: true });
	async function remove(p: AIPreset) {
		removing = null;
		await run(() => api('DELETE', `/api/ai/presets/${p.id}`), `${p.name} is deleted.`);
	}
	const assign = (key: string, preset_id: number) => run(() => api('PUT', `/api/items/${key}/ai-preset`, { preset_id }));

	// "Give a show its own…": the libraries' shows and films, read when asked.
	let adding = $state(false);
	let query = $state('');
	let given = $state(0);
	let titles = $state.raw<ListItem[] | null>(null);
	const q = $derived(query.trim().toLowerCase());
	const found = $derived(q.length < 2 ? [] : (titles ?? []).filter((x) => `${x.title}\n${x.original_title ?? ''}`.toLowerCase().includes(q)).slice(0, 8));
	async function add() {
		adding = !adding;
		given ||= presets?.find((p) => !p.is_default)?.id ?? base?.id ?? 0;
		if (adding && !titles) titles = (await api<{ items: ListItem[] }>('GET', '/api/items').catch(() => ({ items: [] }))).items.filter((x) => x.type === 'show' || x.type === 'movie');
	}
</script>

<SettingsScreen title={editing ? (editing.copy ? 'New preset' : editing.from.name) : 'Translation presets'} parent={{ href: '/settings/ai', label: 'AI' }}>
	{#if editing}
		<PresetEditor {...editing} {base} oncancel={close} onsaved={(name) => { close(); run(async () => {}, `${name} is saved.`); }} />
	{:else}
		<div class="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2"><p class="min-w-0 flex-1 basis-72 text-muted">A preset says which models translate a subtitle and how carefully. Give a show its own to spend more or less on it.</p>
			<button type="button" class="btn btn-main" disabled={!base} onclick={() => base && edit(base, true)}>New preset</button></div>
		{#if notice}<p class="mb-3 text-ok" role="status">{notice}</p>{/if}
		{#if error}<p class="mb-3 text-danger" role="alert">{error}</p>{/if}
		{#if !presets}{#if !error}<p class="text-muted">Loading…</p>{/if}
		{:else}
			<ul class="panel divide-y divide-line" aria-label="Presets">
				{#each presets as p (p.id)}
					{@const cost = episodeCost(p)}
					<li class="flex flex-wrap items-center gap-x-5 gap-y-2 px-4 py-3">
						<div class="min-w-0 flex-1 basis-72">
							<p class="flex flex-wrap items-center gap-2"><b class="text-lg font-semibold">{p.name}</b>{#if p.is_default}<StatusChip tone="neutral" label="Used unless a show has its own" />{/if}</p>
							<p class="text-sm">{modelsLine(p.steps)}. {careLine(p)}.</p>
							{#if p.used_by.length}<p class="text-sm text-muted">For {p.used_by.slice(0, 3).map((u) => u.title).join(', ')}{p.used_by.length > 3 ? ` and ${p.used_by.length - 3} more` : ''}</p>{/if}
						</div>
						<p class="text-right max-md:flex-1 max-md:text-left"><b class="font-mono font-semibold">{cost === undefined ? '…' : `about ${usd(cost)}`}</b><span class="block text-sm text-muted">an episode, {p.batch ? 'batch price' : 'at once'}</span></p>
						<div class="flex gap-2"><button type="button" class="btn" aria-label="Edit {p.name}" onclick={() => edit(p)}>Edit</button>
							<Menu label="More for {p.name}" class="btn px-2">
								{#snippet button()}<Icon name="more" />{/snippet}
								{#snippet children()}
									{#if !p.is_default}<button type="button" class="block w-full rounded-lg px-3 py-2 text-left hover:bg-subtle" onclick={() => run(() => api('PUT', `/api/ai/presets/${p.id}`, { ...p, is_default: true }), `${p.name} is now the usual one.`)}>Use it for every show</button>{/if}
									<button type="button" class="block w-full rounded-lg px-3 py-2 text-left hover:bg-subtle" onclick={() => edit(p, true)}>Duplicate</button>
									{#if !p.is_default}<button type="button" class="block w-full rounded-lg px-3 py-2 text-left text-danger hover:bg-subtle" onclick={() => (removing = p)}>Delete…</button>{/if}
								{/snippet}
							</Menu></div>
					</li>
				{/each}
			</ul>
			<p class="mt-2 text-sm text-muted">Whatever the preset, a translation is only written to Plex for you from <a href="/settings/subtitles#subtitle_ai_checks_min" class="text-link underline underline-offset-2">a score of {checksMin.value}</a>. Not sure which one? <a href="/settings/lab" class="text-link underline underline-offset-2">Compare them in the lab</a>.</p>

			<section class="panel mt-4" aria-labelledby="own-title">
				<div class="flex flex-wrap items-center gap-3 px-4 py-2.5"><h2 id="own-title" class="flex-1 text-base">Shows and films with their own preset</h2>
					<button type="button" class="btn" aria-expanded={adding} onclick={add}>{adding ? 'Close' : 'Give a show its own…'}</button></div>
				{#if adding}
					<div class="border-t border-line bg-select px-4 py-3">
						<div class="flex flex-wrap gap-2"><input type="search" class="field min-w-0 flex-1 basis-48" aria-label="Show or film" placeholder="Name of a show or a film…" bind:value={query} />
							<select class="field max-md:flex-1" aria-label="Preset to give" bind:value={given}>{#each presets as p (p.id)}<option value={p.id}>{p.name}</option>{/each}</select></div>
						{#each found as x (x.rating_key)}
							<div class="mt-2 flex items-center gap-3"><span class="min-w-0 flex-1 truncate">{x.title}{film(x.type)}</span>
								<button type="button" class="btn" aria-label="Give {x.title} this preset" onclick={() => { assign(x.rating_key, given); query = ''; }}>Give it {presets.find((p) => p.id === given)?.name}</button></div>
						{:else}{#if q.length > 1}<p class="mt-2 text-sm text-muted">{titles ? 'No show or film by that name.' : 'Reading your libraries…'}</p>{/if}{/each}
					</div>
				{/if}
				{#each uses as u (u.rating_key)}
					<div class="flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-line px-4 py-2.5"><a href="/items/{u.rating_key}" class="min-w-0 flex-1 basis-40 truncate hover:underline">{u.title}{film(u.type)}</a>
						<select class="field" aria-label="Preset of {u.title}" value={u.preset_id} onchange={(e) => assign(u.rating_key, +e.currentTarget.value)}>
							<option value={0}>The usual one ({base?.name})</option>{#each presets as p (p.id)}<option value={p.id}>{p.name}</option>{/each}</select></div>
				{:else}<p class="border-t border-line px-4 py-3 text-sm text-muted">None yet: {base?.name} translates everything.</p>{/each}
			</section>
		{/if}
	{/if}
</SettingsScreen>

{#if removing}
	{@const p = removing}
	<Dialog title="Delete {p.name}?" width="md:w-[28rem]" onclose={() => (removing = null)}>
		<p>{p.used_by.length ? `${p.used_by.map((u) => u.title).join(', ')} will use ${base?.name} again.` : 'No show uses it.'}</p>
		{#snippet foot()}
			<button type="button" class="btn" onclick={() => (removing = null)}>Keep it</button>
			<button type="button" class="btn btn-danger" onclick={() => remove(p)}>Delete the preset</button>
		{/snippet}
	</Dialog>
{/if}
