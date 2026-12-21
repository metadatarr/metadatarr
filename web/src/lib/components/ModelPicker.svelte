<script lang="ts">
	import { modelPrice, type AIModel } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import { modelShort } from '#lib/presets.ts';

	// An AI model: a button with its name that opens the list, with prices.
	// models: null = the service has no list, undefined = still loading; an id can always be typed.
	let { value, models, label, none, batch = false, disabled = false, class: cls = '', onpick }: {
		value: string;
		models: AIModel[] | null | undefined;
		label: string; // what it is for
		none?: { value: string; label: string }; // a choice that is no model, e.g. "Off"
		batch?: boolean; // only models with a batch price
		disabled?: boolean;
		class?: string;
		onpick: (value: string) => void;
	} = $props();

	let open = $state(false);
	let query = $state('');
	let cheap = $state(false);
	const at = (id: string) => models?.find((m) => m.id === id);
	const isNone = $derived(!!none && value === none.value);
	const q = $derived(query.trim().toLowerCase());
	const fits = $derived((models ?? []).filter((m) => ((!batch && !cheap) || m.batch)));
	const shown = $derived(fits.filter((m) => !q || m.name.toLowerCase().includes(q) || m.id.toLowerCase().includes(q)));
	const typed = $derived(query.trim().includes('/') && !at(query.trim()) ? query.trim() : '');
	function pick(v: string) {
		open = false;
		query = '';
		if (v !== value) onpick(v);
	}
</script>

{#snippet row(v: string, name: string, price = '', id = '')}
	<li><button type="button" aria-pressed={v === value} class="flex min-h-11 w-full flex-wrap items-center gap-x-3 rounded-lg px-3 py-1.5 text-left {v === value ? 'bg-select' : 'hover:bg-subtle'}" onclick={() => pick(v)}>
		<span class="min-w-0 flex-1 basis-40"><span class="font-semibold">{name}</span>{#if id}<span class="block font-mono text-xs [overflow-wrap:anywhere] text-muted">{id}</span>{/if}</span>
		<span class="text-sm text-muted">{price}</span></button></li>
{/snippet}

<button type="button" class="field flex items-center gap-2 text-left disabled:opacity-50 {cls}" aria-haspopup="dialog" aria-label="{label}: {isNone ? none?.label : (at(value)?.name ?? modelShort(value)) || 'choose a model'}" title={value} {disabled} onclick={() => (open = true)}>
	<span class="min-w-0 flex-1 truncate">{isNone ? none?.label : (at(value)?.name ?? modelShort(value)) || 'Choose a model…'}</span><Icon name="down" size={16} class="text-muted" /></button>

{#if open}
	<Dialog title={label} width="md:w-[40rem]" onclose={() => (open = false)}>
		<input type="search" class="field w-full" aria-label="Find a model" placeholder={models === null ? 'vendor/model' : 'Find a model…'} bind:value={query} />
		{#if models === null}<p class="mt-2 text-sm text-muted">The list of models could not be read. Type the id of one.</p>
		{:else if !models}<p class="mt-2 text-muted">Loading the models…</p>
		{:else}
			<div class="mt-2 flex flex-wrap items-center justify-between gap-2 text-sm text-muted"><span>Prices are for a million tokens, read / written.</span>
				{#if batch}<span>Only models with a batch price.</span>
				{:else if models.some((m) => m.batch)}<label class="flex items-center gap-2"><input type="checkbox" bind:checked={cheap} />Only with a batch price</label>{/if}</div>
		{/if}
		<ul class="mt-2">
			{#if none && !q}{@render row(none.value, none.label)}{/if}
			{#if value && !isNone && !q && !fits.some((m) => m.id === value)}{@render row(value, at(value)?.name ?? modelShort(value), models ? (at(value) ? 'No batch price' : 'No longer listed') : '', value)}{/if}
			{#if typed}{@render row(typed, `Use ${typed}`)}{/if}
			{#each shown.slice(0, 200) as m (m.id)}{@render row(m.id, m.name, modelPrice(m), m.id)}{/each}
		</ul>
		{#if models && q && !shown.length && !typed}<p class="mt-2 text-muted">No model by that name.</p>{/if}
	</Dialog>
{/if}
