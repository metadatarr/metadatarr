<script lang="ts">
	import { api, type CheckView } from '#lib/api.ts';

	let checks = $state<CheckView[] | null>(null);
	// Edited copy: id -> {enabled, weight}.
	let draft = $state<Record<string, { enabled: boolean; weight: number }>>({});
	let saving = $state(false);
	let message = $state<{ ok: boolean; text: string } | null>(null);

	const dirty = $derived(
		checks?.some((c) => draft[c.id]?.enabled !== c.enabled || draft[c.id]?.weight !== c.weight) ?? false
	);

	function reset(list: CheckView[]) {
		checks = list;
		draft = Object.fromEntries(list.map((c) => [c.id, { enabled: c.enabled, weight: c.weight }]));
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
			checks
				.filter((c) => draft[c.id].enabled !== c.enabled || draft[c.id].weight !== c.weight)
				.map((c) => [c.id, { enabled: draft[c.id].enabled, weight: Number(draft[c.id].weight) }])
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
			checks.map((c) => [c.id, { enabled: c.default_enabled, weight: c.default_weight }])
		);
	}

	$effect(() => {
		load();
	});
</script>

<section class="mt-6 max-w-3xl rounded-lg border border-slate-800 p-5">
	<h2 class="text-lg font-semibold">Checks</h2>
	<p class="mt-1 text-sm text-slate-400">
		Each item gets a health score: the weighted share of enabled checks it passes. Checks that don't
		apply to an item (wrong type, or not enough data) are left out of its score.
	</p>

	{#if checks}
		<table class="mt-4 w-full text-sm">
			<thead class="text-left text-xs text-slate-400">
				<tr>
					<th class="pb-2 font-normal">On</th>
					<th class="pb-2 font-normal">Check</th>
					<th class="pb-2 font-normal">Weight</th>
				</tr>
			</thead>
			<tbody class="divide-y divide-slate-800">
				{#each checks as c (c.id)}
					<tr class="align-top">
						<td class="py-2 pr-3">
							<input type="checkbox" bind:checked={draft[c.id].enabled} aria-label="Enable {c.name}"
								class="h-4 w-4 accent-amber-500" />
						</td>
						<td class="py-2 pr-3">
							<div class="font-medium {draft[c.id].enabled ? '' : 'text-slate-500'}">{c.name}</div>
							<div class="text-xs text-slate-400">{c.description}</div>
							<div class="text-xs text-slate-500">Applies to: {c.applies_to.join(', ')}</div>
						</td>
						<td class="py-2">
							<input type="number" min="0" max="10" bind:value={draft[c.id].weight}
								disabled={!draft[c.id].enabled} aria-label="Weight of {c.name}"
								class="w-16 rounded-lg border border-slate-700 bg-slate-900 px-2 py-1 disabled:opacity-40" />
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
		<div class="mt-4 flex flex-wrap gap-2">
			<button class="rounded-lg bg-amber-500 px-3 py-1.5 text-sm font-semibold text-slate-950 hover:bg-amber-400 disabled:opacity-50"
				disabled={!dirty || saving} onclick={save}>{saving ? 'Saving…' : 'Save checks'}</button>
			<button class="rounded-lg border border-slate-700 px-3 py-1.5 text-sm hover:bg-slate-800"
				onclick={restoreDefaults}>Restore defaults</button>
		</div>
	{/if}
	{#if message}
		<p class="mt-3 text-sm {message.ok ? 'text-emerald-400' : 'text-rose-400'}">{message.text}</p>
	{/if}
</section>
