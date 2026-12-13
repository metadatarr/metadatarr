<script lang="ts">
	import BackLink from '#lib/components/BackLink.svelte';
	import { onDestroy } from 'svelte';
	import JobSteps, { type JobStep } from '#lib/components/JobSteps.svelte';
	import { api, usd, type BulkItem, type BulkJob } from '#lib/api.ts';

	// Batch action review (#59): the server prepares each row's change in the
	// background; nothing is written to Plex until "Apply" below, which then
	// runs in the background too (leaving this page doesn't stop it).
	let job = $state<BulkJob | null>(null);
	let loaded = $state(false);
	let error = $state<string | null>(null);
	let busy = $state(false);
	let unchecked = $state(new Set<string>());
	let timer: ReturnType<typeof setTimeout> | undefined;

	async function load() {
		clearTimeout(timer);
		try {
			job = (await api<{ job: BulkJob | null }>('GET', '/api/bulk')).job;
			error = null;
		} catch (e) {
			error = (e as Error).message;
		}
		loaded = true;
		if (job?.state === 'preparing' || job?.state === 'applying') timer = setTimeout(load, 1000);
	}
	load();
	onDestroy(() => clearTimeout(timer));

	const titles: Record<BulkJob['action'], string> = {
		match: 'Confirm TMDB matches',
		logo: 'Apply the best logo',
		poster: 'Apply the best poster',
		background: 'Apply the best backdrop',
		ai_text: 'AI text'
	};
	const title = $derived(job ? (job.action === 'ai_text' ? `AI ${job.field}` : titles[job.action]) : 'Batch action');
	const items = $derived(job?.items ?? []);
	const prepared = $derived(items.filter((it) => it.status !== 'pending').length);
	const toApply = $derived(items.filter((it) => it.status === 'ready' && !unchecked.has(it.rating_key)));
	const applied = $derived(items.filter((it) => it.status === 'applied').length);
	const failed = $derived(items.filter((it) => it.status === 'failed').length);
	const ready = $derived(items.filter((it) => it.status === 'ready').length);
	// A metadata batch's steps (#157, storyboard 10e).
	const steps = $derived.by<JobStep[]>(() => {
		const st = job?.state;
		return [
			{ label: 'Prepare', note: st === 'preparing' ? `${prepared} of ${items.length} (reads only)` : `${items.length} prepared`, state: st === 'preparing' ? 'running' : 'done' },
			{ label: 'Your review', note: st === 'preparing' ? 'waiting' : st === 'ready' ? `${ready} to tick` : 'done', state: st === 'preparing' ? 'waiting' : st === 'ready' ? 'running' : 'done' },
			{ label: 'Write to Plex', note: st === 'applying' ? `${applied + failed} written` : st === 'done' ? `${applied} written${failed ? ` · ${failed} failed` : ''}` : 'waiting',
				state: st === 'applying' ? 'running' : st === 'done' ? (failed ? 'failed' : 'done') : 'waiting' }
		];
	});

	function toggle(key: string) {
		const s = new Set(unchecked);
		if (!s.delete(key)) s.add(key);
		unchecked = s;
	}
	async function act(method: string, path: string, body?: unknown) {
		busy = true;
		error = null;
		try {
			await api(method, path, body);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = false;
		}
		await load();
	}
	// One in-page confirmation (not window.confirm(), #75) before anything is written.
	let dialog: HTMLDialogElement;
	async function apply() {
		dialog.close();
		await act('POST', '/api/bulk/apply', { id: job!.id, keys: toApply.map((it) => it.rating_key) });
	}

	const badge: Record<BulkItem['status'], [string, string]> = {
		pending: ['bg-paper text-ink', 'Preparing'],
		ready: ['bg-sky', 'To apply'],
		skipped: ['bg-paper text-ink', 'Nothing to do'],
		applied: ['bg-grass', '✓ Applied'],
		failed: ['bg-cherry', 'Failed']
	};
	const hide = (e: Event) => ((e.currentTarget as HTMLElement).style.visibility = 'hidden');
</script>

<svelte:head><title>{title} · Metadatarr</title></svelte:head>

<BackLink href="/jobs" label="Jobs" />
<h1 class="mt-2 text-3xl font-bold">Metadata batch · {title}{items.length ? ` · ${items.length} item${items.length === 1 ? '' : 's'}` : ''}</h1>
<p class="mt-2 max-w-2xl text-muted">
	Each change is prepared first and shown here. Nothing is written to Plex until you apply the checked rows; it then runs in
	the background, so you can leave this page.
</p>

{#if error}<p class="mt-4 text-sm text-danger" role="alert">{error}</p>{/if}

{#if !loaded}
	<p class="mt-6 text-muted">Loading…</p>
{:else if !job}
	<p class="mt-6 card-sticker p-6 text-center">
		No batch action: select rows in a <a href="/" class="underline">library</a>, then pick an action.
		Subtitle drafts are checked in <a href="/subtitles/review" class="underline">Review</a>.
	</p>
{:else}
	<JobSteps {steps} />
	<div class="sticky top-0 z-20 mt-6 flex flex-wrap items-center gap-2 border-b-2 border-line/15 bg-paper py-2 text-sm">
		<span aria-live="polite">
			{#if job.state === 'preparing'}Preparing {prepared} / {items.length}…
			{:else if job.state === 'applying'}Applying {applied + failed} / {applied + failed + ready}…
			{:else if job.state === 'done'}<strong>Done:</strong> {applied} applied{failed ? `, ${failed} failed` : ''}.
			{:else}{ready} change{ready === 1 ? '' : 's'} to review, {items.length - ready} with nothing to do.{/if}
			{#if job.action === 'ai_text'}<span class="text-muted">AI cost: {usd(job.cost)}</span>{/if}
		</span>
		<span class="ml-auto flex gap-2">
			{#if job.state !== 'applying'}
				<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" disabled={busy} onclick={() => act('DELETE', '/api/bulk')}>
					{job.state === 'preparing' ? 'Stop' : 'Clear'}
				</button>
			{/if}
			{#if job.state === 'ready'}
				<button type="button" class="btn-sticker px-3 py-1 font-semibold" disabled={busy || !toApply.length} onclick={() => dialog.showModal()}>
					Write {toApply.length} change{toApply.length === 1 ? '' : 's'} to Plex
				</button>
			{/if}
		</span>
	</div>

	<ul class="mt-4 space-y-2">
		{#each items as it (it.rating_key)}
			<li class="flex items-center gap-3 card-sticker p-2 text-sm">
				<input type="checkbox" aria-label="Apply {it.title}" disabled={job.state !== 'ready' || it.status !== 'ready'}
					checked={it.status === 'ready' && !unchecked.has(it.rating_key)} onchange={() => toggle(it.rating_key)} />
				<div class="min-w-0 flex-1">
					<a href="/items/{it.rating_key}" class="font-semibold hover:underline">{it.title}</a>
					{#if it.reason}<span class="block text-xs text-muted">{it.reason}</span>{/if}
					{#if it.status !== 'pending' && !it.image && (it.before || it.after)}
						<div class="mt-1 grid gap-1 text-xs md:grid-cols-2">
							{#if it.before}<p class="text-muted line-through decoration-1">{it.before}</p>{/if}
							{#if it.after}<p>{it.after}</p>{/if}
						</div>
					{/if}
				</div>
				{#if it.image}
					<div class="flex items-center gap-2">
						{#if it.before}<img src={it.before} alt="Now" title="Now in Plex" loading="lazy" onerror={hide}
							class="h-16 max-w-28 rounded border-2 border-line bg-night object-contain opacity-60" />
							<span aria-hidden="true">→</span>{/if}
						{#if it.after}<img src={it.after} alt="New" title="Will be applied" loading="lazy" onerror={hide}
							class="h-16 max-w-28 rounded border-2 border-line bg-night object-contain" />{/if}
					</div>
				{/if}
				<span class="badge-sticker whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-semibold {badge[it.status][0]}">
					{job.state === 'done' && it.status === 'ready' ? 'Not applied' : badge[it.status][1]}
				</span>
			</li>
		{/each}
	</ul>
{/if}

<dialog bind:this={dialog} class="m-auto w-[min(32rem,92vw)] card-sticker p-5 text-ink backdrop:bg-night/60" aria-labelledby="apply-title">
	<h2 id="apply-title" class="text-lg font-semibold">Write {toApply.length} change{toApply.length === 1 ? '' : 's'} to Plex?</h2>
	<p class="mt-2 text-sm">
		{#if job?.action === 'match'}Each item is linked to the TMDB entry shown; its checks are recomputed.
		{:else}Each change is written and locked in Plex, so a Plex metadata refresh keeps it.{/if}
		It runs in the background, one item at a time.
	</p>
	<div class="mt-4 flex justify-end gap-2">
		<button type="button" class="btn-sticker bg-card px-3 py-1 text-ink" onclick={() => dialog.close()}>Cancel</button>
		<button type="button" class="btn-sticker px-3 py-1 font-semibold" onclick={apply}>Write to Plex</button>
	</div>
</dialog>
