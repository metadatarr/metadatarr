<script lang="ts">
	import { modelPrice, type AIModel, type Setting } from '#lib/api.ts';

	// A searchable dropdown of the AI endpoint's models for one setting.
	// models: the list for this case; null = the endpoint has no model list
	// (free text instead); undefined = still loading.
	let {
		setting,
		label,
		help,
		models,
		emptyLabel,
		emptyValue = '',
		batch,
		disabled = false,
		onsave
	}: {
		setting: Setting;
		label: string;
		help: string;
		models: AIModel[] | null | undefined;
		emptyLabel?: string; // an option for emptyValue (e.g. "Same as Translation")
		emptyValue?: string; // "" (the default) or e.g. "off"
		batch?: boolean; // set: list only models with a batch variant (the page's "Run through the Batch API")
		disabled?: boolean; // shown greyed, e.g. a step the Saver mix chooses
		onsave: (value: string | null) => void;
	} = $props();

	const id = $derived(`model-${setting.key}`);
	const current = $derived(setting.value ?? '');
	let value = $state('');
	let query = $state('');
	let batchFilter = $state(false);
	const batchOnly = $derived(batch ?? batchFilter);
	// Only models with a ":batch" variant can run as an OpenRouter batch (#44).
	const hasBatch = $derived(!!models?.some((m) => m.batch));
	$effect(() => {
		value = current;
	});

	const listed = $derived(models?.find((m) => m.id === value));
	// The saved model is no longer offered: keep it, and say so.
	const missing = $derived(!!models && value !== '' && value !== emptyValue && !listed);
	const filtered = $derived.by(() => {
		if (!models) return [];
		const q = query.trim().toLowerCase();
		const list = models.filter((m) => (!batchOnly || m.batch) && (!q || m.name.toLowerCase().includes(q) || m.id.toLowerCase().includes(q)));
		return list.slice(0, 200);
	});
</script>

<div class="mt-4" class:opacity-50={disabled}>
	<label class="block text-sm font-medium" for={id}>{label}</label>
	<p class="text-xs text-muted">{help}</p>
	{#if setting.read_only}
		<p class="mt-1 text-sm">
			<span class="font-mono">{current && current !== emptyValue ? current : emptyLabel || '—'}</span>
			<span class="text-muted">(from {setting.env})</span>
		</p>
	{:else}
		<div class="mt-1 flex flex-wrap gap-2">
			{#if models === null}
				<input {id} class="min-w-0 flex-1 input-sticker px-3 py-1.5 font-mono text-sm" bind:value
					placeholder={setting.default || 'vendor/model'} />
			{:else}
				<input type="search" aria-label="Filter {label} models" placeholder="Filter…" bind:value={query}
					class="w-32 input-sticker px-3 py-1.5 text-sm" disabled={!models || disabled} />
				<select {id} bind:value class="min-w-0 flex-1 basis-56 input-sticker px-3 py-1.5 text-sm" disabled={!models || disabled}>
					{#if emptyLabel}<option value={emptyValue}>{emptyLabel}</option>{/if}
					{#if missing || (!models && value && value !== emptyValue)}<option value={value}>{value}{missing ? ' (no longer listed)' : ''}</option>{/if}
					{#if listed && !filtered.includes(listed)}<option value={listed.id}>{listed.name}</option>{/if}
					{#each filtered as m (m.id)}
						<option value={m.id}>{m.name}{modelPrice(m) ? ` · ${modelPrice(m)}` : ''}</option>
					{/each}
				</select>
				{#if hasBatch && batch === undefined}
					<label class="flex items-center gap-1 text-xs text-muted" title="Only models that can run through OpenRouter's Batch API (about half the price)">
						<input type="checkbox" bind:checked={batchFilter} /> Batch only
					</label>
				{/if}
			{/if}
			<button class="btn-sticker px-3 py-1.5 text-sm" disabled={value === current || disabled}
				onclick={() => onsave(value)}>Save</button>
			{#if setting.source === 'db'}
				<button class="rounded-xl px-3 py-1.5 text-sm text-muted hover:bg-paper" {disabled} onclick={() => onsave(null)}
					title="Back to {setting.default || emptyLabel || 'the default'}">Default</button>
			{/if}
		</div>
		{#if models === undefined}
			<p class="mt-1 text-xs text-muted">Loading the model list…</p>
		{/if}
	{/if}
	{#if listed}
		<p class="mt-1 text-xs text-muted">
			<span class="font-mono">{listed.id}</span>{modelPrice(listed) ? ` · ${modelPrice(listed)}` : ''}{listed.context_length ? ` · ${Math.round(listed.context_length / 1000)}k context` : ''}{listed.pricing.web_search ? ` · web search $${listed.pricing.web_search}/request` : ''}
		</p>
	{:else if missing}
		<p class="mt-1 text-xs text-warn">⚠ {value} is no longer in the model list: drafts with it will probably fail.</p>
	{/if}
</div>
