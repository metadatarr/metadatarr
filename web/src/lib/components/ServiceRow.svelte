<script lang="ts" module>
	export type Field = {
		key: string;
		label: string;
		plain?: boolean; // shown, not a secret
		optional?: boolean; // can be removed alone
		restore?: string; // instead of "Remove", for one that has a default
	};
	export type Check = { ok: boolean; error?: string; note?: string };
</script>

<script lang="ts">
	import type { Snippet } from 'svelte';
	import { page } from '$app/state';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { settings } from '#lib/settings.svelte.ts';

	// A service Metadatarr signs in to: its state, checked when the page opens,
	// and its form, which opens in place. The first field is the one it needs.
	let { id, name, about, fields, test, tests = true, good = 'Connected', open = $bindable(''), onsaved, help }: {
		id: string;
		name: string;
		about: string;
		fields: Field[];
		test: (typed: string) => Promise<Check>; // the first field as typed, '' = what is saved
		tests?: boolean; // it can test a key before it is saved
		good?: string;
		open?: string; // the one row that is open
		onsaved?: () => void;
		help: Snippet;
	} = $props();

	const isOpen = $derived(open === id);
	const main = $derived(settings.get(fields[0].key));
	const isSet = $derived(!!main?.is_set);
	const fixed = $derived(fields.every((f) => settings.get(f.key)?.read_only));
	const removable = $derived(fields.filter((f) => settings.get(f.key)?.source === 'db'));
	let typed = $state<Record<string, string>>({}); // kept while another row is open
	let saved = $state<Check | null>(null); // the check of what is saved
	let tried = $state<Check | null>(null); // the last answer, shown in the form
	let busy = $state<'' | 'test' | 'save'>('');
	let error = $state('');
	let removing = $state(false);

	const changes = $derived(Object.fromEntries(fields.filter((f) => typed[f.key] !== undefined && typed[f.key].trim() !== (f.plain ? settings.get(f.key)?.value ?? '' : ''))
		.map((f) => [f.key, typed[f.key].trim()])));
	const changed = $derived(Object.keys(changes).length > 0);
	const newKey = $derived(changes[fields[0].key] ?? '');

	async function check(key = ''): Promise<Check> {
		try {
			return await test(key);
		} catch (e) {
			return { ok: false, error: (e as Error).message };
		}
	}
	const recheck = async () => (saved = isSet ? await check() : null);
	recheck();
	$effect(() => {
		if (page.url.hash === `#${id}`) open = id;
	});

	async function tryIt() {
		busy = 'test';
		error = '';
		tried = await check(newKey);
		if (!newKey) saved = tried;
		busy = '';
	}
	async function save(values: Record<string, string | null>) {
		busy = 'save';
		error = '';
		tried = null;
		try {
			await settings.save(values);
			for (const k of Object.keys(values)) delete typed[k];
			removing = false;
			onsaved?.();
			saved = null;
			tried = await recheck();
			if (!tried || tried.ok) open = '';
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	const scroll = (el: HTMLElement) => {
		if (page.url.hash === `#${id}`) el.scrollIntoView({ block: 'center' });
	};
</script>

<div {id} class="px-4 py-3 {isOpen ? 'bg-select' : ''}" {@attach scroll}>
	<div class="flex flex-wrap items-center gap-x-4 gap-y-2">
		<div class="min-w-0 flex-1 basis-28"><b class="font-semibold">{name}</b><p class="text-sm text-muted">{about}</p></div>
		{#if !isSet}<StatusChip tone="neutral" label="Not set up" />
		{:else if !saved}<StatusChip tone="neutral" label="Checking…" />
		{:else if saved.ok}<StatusChip tone="ok" label={good} title={saved.note} />
		{:else}<StatusChip tone="danger" label="Does not work" title={saved.error} />{/if}
		{#if !isOpen}<button type="button" class="btn" aria-expanded="false" aria-label="{isSet ? 'Edit' : 'Set up'} {name}" onclick={() => (open = id)}>{isSet ? 'Edit' : 'Set up'}</button>{/if}
	</div>
	{#if isOpen}
		<form class="mt-3" onsubmit={(e) => { e.preventDefault(); if (changed) save(changes); }}>
			<p class="max-w-3xl text-sm text-muted">{@render help()}</p>
			<div class="mt-3 flex flex-wrap gap-3">
				{#each fields as f (f.key)}
					{@const st = settings.get(f.key)}
					<div class="min-w-0 flex-1 basis-56">
						<div class="mb-1 flex justify-between gap-2 text-sm text-muted"><label for={f.key}>{f.label}</label>
							{#if f.optional && st?.source === 'db'}<button type="button" class="text-link underline underline-offset-2" disabled={!!busy} onclick={() => save({ [f.key]: null })}>{f.restore ?? 'Remove'}</button>{/if}</div>
						{#if st?.read_only}<p class="py-1.5 text-sm">Set by {st.env}</p>
						{:else}<input id={f.key} type={f.plain ? 'text' : 'password'} autocomplete="off" class="field w-full" placeholder={f.plain ? '' : st?.is_set ? 'Saved, type to replace' : ''}
							value={typed[f.key] ?? (f.plain ? st?.value ?? '' : '')} oninput={(e) => (typed[f.key] = e.currentTarget.value)} />{/if}
					</div>
				{/each}
			</div>
			{#if error}<p class="mt-2 text-sm text-danger" role="alert">Not saved: {error}</p>
			{:else if tried}<p class="mt-2 text-sm {tried.ok ? 'text-ok' : 'text-danger'}" role={tried.ok ? 'status' : 'alert'}>{tried.ok ? (tried.note ?? 'It works.') : tried.error}</p>
			{:else if saved && !saved.ok}<p class="mt-2 text-sm text-danger">{saved.error}</p>{/if}
			<div class="mt-3 flex flex-wrap items-center gap-2">
				{#if removing}
					<span class="mr-1">Remove what is saved for {name}?</span>
					<button type="button" class="btn btn-danger" disabled={!!busy} onclick={() => save(Object.fromEntries(removable.map((f) => [f.key, null])))}>Remove</button>
					<button type="button" class="btn" onclick={() => (removing = false)}>Keep it</button>
				{:else}
					{#if !fixed}<button type="submit" class="btn btn-main" disabled={!changed || !!busy}>{busy === 'save' ? 'Saving…' : 'Save'}</button>{/if}
					<button type="button" class="btn" disabled={!!busy || (changed ? !(tests && newKey) : !isSet)} title={changed && !(tests && newKey) ? 'Saving tests it' : undefined} onclick={tryIt}>{busy === 'test' ? 'Testing…' : 'Test'}</button>
					<button type="button" class="btn border-transparent bg-transparent" onclick={() => { open = ''; typed = {}; tried = null; error = ''; }}>{fixed ? 'Close' : 'Cancel'}</button>
					{#if removable.length}<button type="button" class="btn ml-auto" onclick={() => (removing = true)}>Remove…</button>{/if}
				{/if}
			</div>
		</form>
	{/if}
</div>
