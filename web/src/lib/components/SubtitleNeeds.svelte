<script lang="ts">
	import { api, shortDate, usd, type AIPreset, type ItemAIPreset, type ItemDetail, type ItemIgnore } from '#lib/api.ts';
	import { checksMin } from '#lib/checksMin.svelte.ts';
	import IgnoreDialog from '#lib/components/IgnoreDialog.svelte';
	import { langName } from '#lib/flags.ts';
	import { nounOf } from '#lib/item.ts';
	import { modelsLine } from '#lib/presets.ts';

	// Whether a film or a show needs subtitles, and how AI translates them. An
	// episode or a season follows its show and links to it.
	let { item, onchanged }: { item: ItemDetail; onchanged: () => void } = $props();

	const noun = $derived(nounOf(item));
	const own = $derived(item.type === 'movie' || item.type === 'show');
	const show = $derived(item.show ?? (item.type === 'season' ? item.parent : undefined));
	const lang = $derived(item.target_language ? langName(item.target_language) : '');
	let need = $state.raw<ItemIgnore | null>(null);
	let preset = $state.raw<ItemAIPreset | null>(null);
	let presets = $state.raw<AIPreset[]>([]);
	let asking = $state(false);
	let saving = $state(false);
	let error = $state('');
	const readNeed = () => run(async () => void (need = await api<ItemIgnore>('GET', `/api/items/${item.rating_key}/ignore`)));
	async function run(fn: () => Promise<void>) {
		saving = true;
		error = '';
		try {
			await fn();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			saving = false;
		}
	}
	$effect(() => {
		readNeed();
		if (!own) return;
		// Without AI there is no preset to choose.
		api<ItemAIPreset>('GET', `/api/items/${item.rating_key}/ai-preset`).then((p) => (preset = p)).catch(() => {});
		api<{ presets: AIPreset[] }>('GET', '/api/ai/presets').then((r) => (presets = r.presets)).catch(() => {});
	});
	const needAgain = () => run(async () => {
		need = await api<ItemIgnore>('DELETE', `/api/items/${item.rating_key}/ignore`);
		onchanged();
	});
	const pick = (id: number) => run(async () => void (preset = await api<ItemAIPreset>('PUT', `/api/items/${item.rating_key}/ai-preset`, { preset_id: id })));
	const used = $derived(presets.find((p) => p.id === preset?.preset.id) ?? preset?.preset);
	const cost = $derived(preset?.estimate ? (preset.preset.batch ? preset.estimate.batch_cost : preset.estimate.cost) : undefined);
</script>

<aside class="panel h-fit px-4 py-3" aria-labelledby="needs-title">
	<h3 id="needs-title" class="text-lg">For this {noun}</h3>
	<dl class="mt-2 grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-sm">
		<dt class="text-muted">Subtitle needed</dt>
		<dd class="text-right font-semibold">{!need ? '…' : need.ignored ? 'No' : `Yes${lang ? `, ${lang}` : ''}`}</dd>
		{#if own}<dt class="text-muted">Written for you from</dt><dd class="text-right font-mono">{checksMin.value}</dd>{/if}
	</dl>
	{#if need?.ignored}<p class="mt-2 text-sm text-muted">{own ? `Left out since ${shortDate(need.ignored_at)}.` : 'Its show is left out.'} Searches, translations and AI checks skip it.</p>{/if}
	{#if own}
		{#if need?.ignored}<button type="button" class="btn mt-3" disabled={saving} onclick={needAgain}>It needs subtitles after all</button>
		{:else}<button type="button" class="btn mt-3" disabled={!need} onclick={() => (asking = true)}>No subtitle needed…</button>{/if}
	{:else if show}<p class="mt-3 text-sm"><a href="/items/{show.rating_key}?tab=seasons" class="text-link underline underline-offset-2">Change it for all of {show.title}</a></p>{/if}
	{#if own && preset}
		<label for="preset" class="mt-4 block border-t border-line pt-3 text-sm text-muted">How AI translates it</label>
		<select id="preset" class="field mt-1 w-full" value={preset.own_preset_id} disabled={saving} onchange={(e) => pick(+e.currentTarget.value)}>
			<option value={0}>Default ({presets.find((p) => p.is_default)?.name ?? preset.preset.name})</option>
			{#each presets as p (p.id)}<option value={p.id}>{p.name}</option>{/each}
		</select>
		{#if used}<p class="mt-2 text-sm text-muted">{modelsLine(used.steps)}.{cost !== undefined ? ` About ${usd(cost)} ${item.type === 'show' ? 'an episode' : 'for it'}.` : ''} Used from the next translation. <a href="/settings/presets" class="text-link underline underline-offset-2">Edit the presets</a></p>{/if}
	{/if}
	{#if error}<p class="mt-2 text-sm text-danger" role="alert">{error}</p>{/if}
</aside>
{#if asking}
	<IgnoreDialog keys={[item.rating_key]} title={item.title} shows={item.type === 'show' ? 1 : 0} movies={item.type === 'movie' ? 1 : 0}
		ondone={() => { asking = false; readNeed(); onchanged(); }} onclose={() => (asking = false)} />
{/if}
