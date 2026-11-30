<script lang="ts">
	import BackLink from '#lib/components/BackLink.svelte';
	import { onDestroy } from 'svelte';
	import { api, episodeCode, type SubtitleBatch, type SubtitleBatchItem } from '#lib/api.ts';

	// Batch fix of missing subtitles (#38). The job prepares drafts in the
	// background (only reads from Plex); this list uploads them to Plex only
	// after the confirmation below, through the studio's save route.
	let data = $state<SubtitleBatch | null>(null);
	let error = $state<string | null>(null);
	let unchecked = $state(new Set<string>());
	let applying = $state<SubtitleBatchItem[]>([]);
	let applied = $state(0);
	let busy = $state(false);
	let dialog: HTMLDialogElement;
	let timer: ReturnType<typeof setTimeout> | undefined;

	async function load() {
		clearTimeout(timer);
		try {
			data = await api<SubtitleBatch>('GET', '/api/subtitles/batch');
			error = null;
		} catch (e) {
			error = (e as Error).message;
		}
		if (data?.batch.state === 'running' || data?.batch.state === 'paused')
			timer = setTimeout(load, data.batch.state === 'running' ? 2000 : 30000);
	}
	load();
	onDestroy(() => clearTimeout(timer));

	const items = $derived(data?.batch.items ?? []);
	const threshold = $derived(data?.threshold ?? 80);
	const doneCount = $derived(items.filter((it) => it.status !== 'pending').length);
	const canApply = (it: SubtitleBatchItem) => it.status === 'ready' && !it.saved_at;
	const toApply = $derived(items.filter((it) => canApply(it) && !unchecked.has(it.rating_key)));
	const resetAt = $derived(
		data?.batch.paused_until
			? new Date(data.batch.paused_until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
			: ''
	);

	function toggle(key: string) {
		const s = new Set(unchecked);
		if (!s.delete(key)) s.add(key);
		unchecked = s;
	}
	async function act(method: string, path: string) {
		busy = true;
		try {
			await api(method, path);
			await load();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
	}
	function confirmApply(list: SubtitleBatchItem[]) {
		applying = list;
		applied = 0;
		dialog.showModal();
	}
	// One upload at a time, the studio's save (it restores Plex's subtitle selection).
	async function apply() {
		busy = true;
		error = null;
		for (const it of applying) {
			try {
				await api('POST', `/api/items/${it.rating_key}/subtitles/drafts/${it.draft_id}/save`, {});
				applied++;
			} catch (e) {
				error = `${label(it)}: ${(e as Error).message}`;
				break;
			}
		}
		busy = false;
		dialog.close();
		await load();
	}
	const label = (it: SubtitleBatchItem) =>
		it.type === 'episode' ? `${it.show_title} ${episodeCode(it)} ${it.title}` : `${it.title}${it.year ? ` (${it.year})` : ''}`;
	const badge: Record<SubtitleBatchItem['status'], string> = {
		pending: 'bg-paper text-ink',
		ready: 'bg-grass',
		poor: 'bg-cherry',
		skipped: 'bg-sun text-on-fill'
	};
</script>

<svelte:head><title>Fix missing subtitles · Metadatarr</title></svelte:head>

<BackLink href="/subtitles" label="Subtitle studio" />
<h1 class="mt-2 text-3xl font-bold">Fix missing subtitles</h1>
<p class="mt-2 max-w-2xl text-muted">
	For each movie or episode, the best OpenSubtitles.com candidates (up to 3) are downloaded, aligned with the reference
	track and kept as a studio draft. Nothing is written to Plex until you apply them below.
</p>

{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}

{#if !data}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !data.batch.state}
	<p class="mt-6 card-sticker p-6 text-center">
		No batch yet: start one from the <a href="/subtitles" class="underline">No subtitle</a> tab.
	</p>
{:else}
	<div class="mt-6 flex flex-wrap items-center gap-2 text-sm">
		<span aria-live="polite">
			{#if data.batch.state === 'running'}Preparing {doneCount} / {items.length}…
			{:else if data.batch.state === 'paused'}<strong>Paused: quota resets at {resetAt}</strong> ({doneCount} / {items.length} prepared)
			{:else}Prepared {items.length} / {items.length}.{/if}
		</span>
		{#if data.batch.state === 'paused'}
			<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={busy} onclick={() => act('POST', '/api/subtitles/batch/resume')}>
				Resume now
			</button>
		{/if}
		<span class="ml-auto flex gap-2">
			<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={busy}
				title="Stops the job and clears this list; the drafts stay in the studio" onclick={() => act('DELETE', '/api/subtitles/batch')}>
				{data.batch.state === 'done' ? 'Clear the list' : 'Stop and clear'}
			</button>
			<button type="button" class="btn-sticker px-3 py-1 font-semibold" disabled={busy || !toApply.length} onclick={() => confirmApply(toApply)}>
				Apply all ≥ {threshold} % ({toApply.length})
			</button>
		</span>
	</div>

	<ul class="mt-4 space-y-2">
		{#each items as it (it.rating_key)}
			<li class="flex items-center gap-3 card-sticker p-2 text-sm">
				<input type="checkbox" aria-label="Apply {label(it)}" disabled={!canApply(it)}
					checked={canApply(it) && !unchecked.has(it.rating_key)} onchange={() => toggle(it.rating_key)} />
				<img src="/api/items/{it.rating_key}/image/poster?w=80" alt="" loading="lazy" width="40" height="60"
					class="h-15 w-10 rounded border-2 border-line object-cover" onerror={(e) => ((e.currentTarget as HTMLElement).style.visibility = 'hidden')} />
				<div class="min-w-0 flex-1">
					<a href="/items/{it.rating_key}" class="font-semibold hover:underline">{label(it)}</a>
					{#if it.release}<span class="block truncate text-xs text-muted" title={it.release}>{it.release} · OpenSubtitles.com</span>{/if}
					{#if it.reason}<span class="block text-xs text-muted">{it.reason}</span>{/if}
				</div>
				<span class="badge-sticker whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-semibold {badge[it.status]}">
					{it.saved_at ? '✓ Applied' : it.status === 'pending' ? 'Waiting' : it.status === 'skipped' ? 'Skipped' : `${it.score} %`}
				</span>
				{#if it.draft_id}
					<a href="/items/{it.rating_key}/subtitles/{it.lang}" class="whitespace-nowrap text-xs underline">Open draft</a>
				{/if}
				{#if canApply(it)}
					<button type="button" class="rounded border border-line px-2 py-0.5 text-xs" disabled={busy} onclick={() => confirmApply([it])}>Apply</button>
				{/if}
			</li>
		{/each}
	</ul>
{/if}

<dialog bind:this={dialog} class="m-auto w-[min(32rem,92vw)] card-sticker p-5 text-ink backdrop:bg-night/60" aria-labelledby="apply-title">
	<h2 id="apply-title" class="text-lg font-semibold">
		Upload {applying.length === 1 ? 'this subtitle' : `${applying.length} subtitles`} to Plex?
	</h2>
	<p class="mt-2 text-sm">
		Each draft is uploaded as a new subtitle track; the subtitle Plex plays stays the one selected now. Check a draft in
		the studio first if the release looks wrong: a good sync score can't tell a different cut or language.
	</p>
	{#if busy}<p class="mt-2 text-sm" aria-live="polite">Uploading {applied} / {applying.length}…</p>{/if}
	<div class="mt-4 flex justify-end gap-2">
		<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={busy} onclick={() => dialog.close()}>Cancel</button>
		<button type="button" class="btn-sticker px-3 py-1 font-semibold" disabled={busy} onclick={apply}>
			{busy ? 'Uploading…' : 'Upload to Plex'}
		</button>
	</div>
</dialog>
