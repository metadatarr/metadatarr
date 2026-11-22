<script lang="ts">
	import { api, type CheckView } from '#lib/api.ts';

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
			message = { ok: true, text: 'Checks saved and scores recomputed.' };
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

<section class="mt-6 max-w-3xl card-sticker p-5">
	<h2 class="text-lg font-semibold">Checks</h2>
	<p class="mt-1 text-sm text-muted">
		Each item gets a health score: the weighted share of enabled checks it passes. Checks that don't
		apply to an item (wrong type, or not enough data) are left out of its score.
	</p>

	{#if checks}
		<table class="mt-4 w-full text-sm">
			<thead class="text-left text-xs text-muted">
				<tr>
					<th class="pb-2 font-normal">On</th>
					<th class="pb-2 font-normal">Check</th>
					<th class="pb-2 font-normal">Weight</th>
				</tr>
			</thead>
			<tbody class="divide-y-2 divide-line">
				{#each checks as c (c.id)}
					<tr class="align-top">
						<td class="py-2 pr-3">
							<input type="checkbox" bind:checked={draft[c.id].enabled} aria-label="Enable {c.name}"
								class="h-4 w-4 accent-sun" />
						</td>
						<td class="py-2 pr-3">
							<div class="font-medium {draft[c.id].enabled ? '' : 'text-muted'}">{c.name}</div>
							<div class="text-xs text-muted">{c.description}</div>
							<div class="text-xs text-muted">Applies to: {c.applies_to.join(', ')}</div>
							{#if c.min_size}
								<div class="mt-1.5 flex flex-wrap items-center gap-1.5 text-xs">
									<span class="text-muted">Warn below</span>
									<input type="number" min="0" max="10000" step="10" bind:value={draft[c.id].minW}
										disabled={!draft[c.id].enabled} aria-label="Minimum width of {c.name}, in pixels"
										class="w-20 input-sticker px-2 py-0.5 disabled:opacity-40" />
									<span aria-hidden="true">×</span>
									<input type="number" min="0" max="10000" step="10" bind:value={draft[c.id].minH}
										disabled={!draft[c.id].enabled} aria-label="Minimum height of {c.name}, in pixels"
										class="w-20 input-sticker px-2 py-0.5 disabled:opacity-40" />
									<span class="text-muted">px (width × height, 0 = any)</span>
								</div>
							{/if}
						</td>
						<td class="py-2">
							<input type="number" min="0" max="10" bind:value={draft[c.id].weight}
								disabled={!draft[c.id].enabled} aria-label="Weight of {c.name}"
								class="w-16 input-sticker px-2 py-1 disabled:opacity-40" />
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
		<div class="mt-4 flex flex-wrap gap-2">
			<button class="btn-sticker px-3 py-1.5 text-sm"
				disabled={!dirty || saving} onclick={save}>{saving ? 'Saving…' : 'Save checks'}</button>
			<button class="btn-sticker bg-card text-ink px-3 py-1.5 text-sm"
				onclick={restoreDefaults}>Restore defaults</button>
		</div>
	{/if}
	{#if message}
		<p class="mt-3 text-sm {message.ok ? 'text-ok' : 'text-danger'}">{message.text}</p>
	{/if}
</section>
