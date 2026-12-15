<script lang="ts">
	import { api, usd, type AIPreset, type ItemAIPreset } from '#lib/api.ts';
	import { modelsLine, presetLine } from '#lib/presets.ts';

	// A show's or a film's AI translation preset (#180, storyboard 14c): its episodes use
	// the show's. Changing it changes no subtitle already made.
	let { itemKey, type }: { itemKey: string; type: 'show' | 'movie' } = $props();

	let info = $state<ItemAIPreset | null>(null);
	let presets = $state<AIPreset[]>([]);
	let error = $state<string | null>(null);
	let saving = $state(false);
	$effect(() => {
		const key = itemKey;
		api<ItemAIPreset>('GET', `/api/items/${key}/ai-preset`).then((x) => (info = x)).catch((e) => (error = (e as Error).message));
		api<{ presets: AIPreset[] }>('GET', '/api/ai/presets').then((x) => (presets = x.presets)).catch(() => {});
	});
	const def = $derived(presets.find((p) => p.is_default));
	const shown = $derived(presets.find((p) => p.id === info?.preset.id) ?? info?.preset);
	async function pick(id: number) {
		saving = true;
		error = null;
		try {
			info = await api<ItemAIPreset>('PUT', `/api/items/${itemKey}/ai-preset`, { preset_id: id });
		} catch (e) {
			error = (e as Error).message;
		} finally {
			saving = false;
		}
	}
	const cost = $derived(info?.estimate ? (info.preset.batch ? info.estimate.batch_cost : info.estimate.cost) : undefined);
</script>

{#if info}
	<section class="mt-6 max-w-3xl card-sticker p-4 text-sm shadow-sticker">
		<div class="flex flex-wrap items-center gap-3">
			<h2 class="text-base font-semibold">✦ AI translation preset</h2>
			<span class="flex-1"></span>
			<label for="item-preset" class="sr-only">AI translation preset</label>
			<select id="item-preset" class="w-full input-sticker px-2 py-1.5 sm:w-60" value={info.own_preset_id} disabled={saving}
				onchange={(e) => pick(+e.currentTarget.value)}>
				<option value={0}>Default (★ {def?.name ?? info.preset.name})</option>
				{#each presets as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
			</select>
		</div>
		{#if shown}
			<p class="mt-2">{type === 'show' ? 'Its episodes are' : 'It is'} translated with <b>{shown.name}</b>{info.own_preset_id ? '' : ' (the default)'}:
				{modelsLine(shown.steps)}, {presetLine(shown)}.{#if cost !== undefined}{' '}~{usd(cost)} an episode.{/if}</p>
		{/if}
		<p class="mt-1 text-xs text-muted">Changing it changes no subtitle already made; it is used from the next translation. <a href="/settings/presets" class="underline">Edit presets in Settings</a></p>
		{#if error}<p class="mt-1 text-xs text-danger" role="alert">{error}</p>{/if}
	</section>
{:else if error}
	<!-- AI not set up: no preset box -->
{/if}
