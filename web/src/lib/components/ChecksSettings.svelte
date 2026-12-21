<script lang="ts">
	import { api, type CheckView } from '#lib/api.ts';

	// The checks of the health score: on or off, how much each counts, and from
	// which size an image is sharp. Saving works out every score again.
	let checks = $state<CheckView[] | null>(null);
	// Edited copy: id -> {enabled, weight, minimum image size (resolution checks)}.
	type Draft = { enabled: boolean; weight: number; minW: number; minH: number };
	let draft = $state<Record<string, Draft>>({});
	let saving = $state(false);
	let message = $state<{ ok: boolean; text: string } | null>(null);

	const toDraft = (enabled: boolean, weight: number, min?: { width: number; height: number }): Draft => ({
		enabled,
		weight,
		minW: min?.width ?? 0,
		minH: min?.height ?? 0
	});
	const sizeChanged = (c: CheckView) =>
		!!c.min_size && (Number(draft[c.id].minW) !== c.min_size.width || Number(draft[c.id].minH) !== c.min_size.height);
	const changed = (c: CheckView) =>
		draft[c.id] && (draft[c.id].enabled !== c.enabled || Number(draft[c.id].weight) !== c.weight || sizeChanged(c));
	const dirty = $derived(checks?.some(changed) ?? false);

	function reset(list: CheckView[]) {
		checks = list;
		draft = Object.fromEntries(list.map((c) => [c.id, toDraft(c.enabled, c.weight, c.min_size)]));
	}

	async function load() {
		try {
			reset((await api<{ checks: CheckView[] }>('GET', '/api/checks')).checks);
		} catch (e) {
			message = { ok: false, text: (e as Error).message };
		}
	}

	async function save() {
		if (!checks) return;
		saving = true;
		message = null;
		const changes = Object.fromEntries(
			checks.filter(changed).map((c) => {
				const d = draft[c.id];
				const min = c.min_size ? { min_size: { width: Number(d.minW), height: Number(d.minH) } } : {};
				return [c.id, { enabled: d.enabled, weight: Number(d.weight), ...min }];
			})
		);
		try {
			reset((await api<{ checks: CheckView[] }>('PUT', '/api/checks', changes)).checks);
			message = { ok: true, text: 'Saved. Every score is up to date.' };
		} catch (e) {
			message = { ok: false, text: (e as Error).message };
		} finally {
			saving = false;
		}
	}

	function restoreDefaults() {
		if (!checks) return;
		draft = Object.fromEntries(
			checks.map((c) => [c.id, toDraft(c.default_enabled, c.default_weight, c.default_min_size)])
		);
	}

	$effect(() => {
		load();
	});
</script>

<section id="checks" class="panel mt-4" aria-labelledby="checks-title">
	<div class="border-b border-line px-4 py-2.5"><h2 id="checks-title" class="text-base">Checks</h2>
		<p class="text-sm text-muted">An item's health is the share of these it passes, each counted by its weight from 0 to 10. A check that does not apply to an item is left out.</p></div>
	{#if checks}
		<ul class="divide-y divide-line">
			{#each checks as c (c.id)}
				{@const d = draft[c.id]}
				<li class="flex flex-wrap items-start gap-x-4 gap-y-2 px-4 py-3">
					<label class="flex min-w-0 flex-1 basis-64 items-start gap-3"><input type="checkbox" class="mt-0.5" bind:checked={d.enabled} />
						<span class={d.enabled ? '' : 'text-muted'}><b class="font-semibold">{c.name}</b><span class="block text-sm text-muted">{c.description}</span></span></label>
					<div class="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm text-muted max-md:pl-7">
						{#if c.min_size}
							<span class="flex items-center gap-1.5">At least
								<input type="number" min="0" max="10000" step="10" bind:value={d.minW} disabled={!d.enabled} aria-label="Minimum width of {c.name}, in pixels" class="field w-20 disabled:opacity-50" />×<input
									type="number" min="0" max="10000" step="10" bind:value={d.minH} disabled={!d.enabled} aria-label="Minimum height of {c.name}, in pixels" class="field w-20 disabled:opacity-50" /></span>
						{/if}
						<label class="flex items-center gap-1.5">Weight <input type="number" min="0" max="10" bind:value={d.weight} disabled={!d.enabled} aria-label="Weight of {c.name}" class="field w-16 disabled:opacity-50" /></label>
					</div>
				</li>
			{/each}
		</ul>
		<div class="sticky bottom-0 flex flex-wrap items-center gap-2 rounded-b-[10px] border-t border-line bg-card px-4 py-3">
			<button type="button" class="btn btn-main" disabled={!dirty || saving} onclick={save}>{saving ? 'Saving…' : 'Save the checks'}</button>
			<button type="button" class="btn" disabled={saving} onclick={restoreDefaults}>Put back the usual values</button>
			{#if message}<p class="text-sm {message.ok ? 'text-ok' : 'text-danger'}" role={message.ok ? 'status' : 'alert'}>{message.text}</p>{/if}
		</div>
	{:else if message}<p class="px-4 py-3 text-danger" role="alert">{message.text}</p>{/if}
</section>
