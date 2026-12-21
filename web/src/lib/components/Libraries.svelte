<script lang="ts">
	import { onMount } from 'svelte';
	import { api, scoreClass, type Library, type Scan } from '#lib/api.ts';

	// onscanned is called whenever the latest scan is known to be finished
	// (on load and when a running scan completes).
	let { onscanned }: { onscanned?: () => void } = $props();

	let libraries = $state<Library[] | null>(null);
	let scan = $state<Scan | null>(null);
	let error = $state<string | null>(null);
	let stale = $state(false);
	let updated = $state('');
	let reading = $state(false);
	let starting = $state(false);
	let disposed = false;
	let retries = 0;
	let timer: ReturnType<typeof setTimeout> | undefined;

	const running = $derived(scan?.status === 'running');
	const percent = $derived(
		scan && scan.total > 0 ? Math.min(100, Math.round((scan.done / scan.total) * 100)) : 0
	);

	async function loadLibraries() {
		libraries = (await api<{ libraries: Library[] }>('GET', '/api/libraries')).libraries;
	}

	// Retry status reads only. A lost POST response may still mean Plex is scanning.
	async function pollScan() {
		if (disposed || reading) return;
		clearTimeout(timer);
		reading = true;
		try {
			scan = (await api<{ scan: Scan | null }>('GET', '/api/scans/latest')).scan;
			if (disposed) return;
			if (scan?.status === 'running') {
				timer = setTimeout(pollScan, 1000);
			} else {
				await loadLibraries();
				if (!disposed) onscanned?.();
			}
			stale = false;
			retries = 0;
			updated = new Date().toLocaleTimeString();
		} catch {
			stale = true;
			if (!disposed) timer = setTimeout(pollScan, Math.min(30000, 2000 * 2 ** retries++));
		} finally {
			reading = false;
		}
	}

	const blocked = $derived(running || starting || reading || stale);
	async function start(libraryKey = '') {
		if (blocked) return;
		starting = true;
		error = null;
		try {
			scan = (await api<{ scan: Scan }>('POST', '/api/scans', { library_key: libraryKey })).scan;
			updated = new Date().toLocaleTimeString();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			if (!disposed) timer = setTimeout(() => {
				starting = false;
				pollScan();
			}, 500);
		}
	}

	const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`;

	function label(l: Library): string {
		const c = l.counts;
		const parts =
			l.type === 'movie'
				? [plural(c.movie ?? 0, 'movie')]
				: [plural(c.show ?? 0, 'show'), plural(c.season ?? 0, 'season'), plural(c.episode ?? 0, 'episode')];
		if (c.collection) parts.push(plural(c.collection, 'collection'));
		return parts.join(' · ');
	}

	function when(ts: string | null): string {
		return ts ? new Date(ts).toLocaleString() : 'never scanned';
	}

	onMount(() => {
		pollScan();
		return () => {
			disposed = true;
			clearTimeout(timer);
		};
	});
</script>

<section class="mt-10">
	<div class="flex items-center justify-between">
		<h2 class="text-xl font-semibold">Libraries</h2>
		<button
			class="btn-sticker px-3 py-1.5 text-sm"
			disabled={blocked}
			onclick={() => start()}
		>
			Scan all
		</button>
	</div>

	{#if stale}
		<div class="mt-4 flex flex-wrap items-center gap-2 text-sm" role="status">
			Status unavailable. {#if updated}Last updated {updated}.{/if} Retrying…
			<button class="text-link underline" disabled={reading} onclick={pollScan}>Refresh status</button>
		</div>
	{/if}

	{#if scan && (running || scan.status === 'failed' || scan.message)}
		<div class="mt-4 card-sticker p-4 text-sm" aria-live="polite">
			{#if running}
				<div class="flex justify-between text-ink">
					<span>
						{scan.phase === 'tmdb'
							? 'Linking with TMDB…'
							: scan.phase === 'fanart'
								? 'Looking up logos and square art on fanart.tv…'
								: `Reading ${scan.library_key ? 'library' : 'all libraries'} from Plex…`}
					</span>
					<span>{scan.done} / {scan.total || '?'}</span>
				</div>
				<div class="mt-2 h-[18px] overflow-hidden rounded-full border-3 border-line bg-paper">
					<div class="h-full border-r-3 border-line bg-[repeating-linear-gradient(45deg,var(--color-sun)_0_10px,#ffb100_10px_20px)] transition-all" style="width: {percent}%"></div>
				</div>
			{:else if scan.status === 'failed'}
				<span class="text-danger">Last scan failed: {scan.error}</span>
			{:else if scan.message}
				<span class="text-warn">{scan.message}</span>
				<a href="/settings" class="ml-1 text-link underline">Open settings</a>
			{/if}
		</div>
	{/if}

	{#if error}
		<p class="mt-4 text-sm text-danger">{error}</p>
	{/if}

	{#if libraries === null}
		{#if !stale}<p class="mt-4 text-muted">Loading…</p>{/if}
	{:else if libraries.length === 0 && !running}
		<p class="mt-4 text-muted">
			No library scanned yet. Click <span class="font-semibold">Scan all</span> to read your movie and
			TV libraries from Plex.
		</p>
	{:else}
		<ul class="mt-4 card-sticker divide-y-2 divide-line overflow-hidden">
			{#each libraries as l (l.key)}
				<li class="flex items-center justify-between gap-4 p-4">
					<span class="flex h-14 w-14 shrink-0 items-center justify-center !border-3 text-center text-sm font-semibold {scoreClass(l.health?.average_score ?? null)}"
						title="Average health">
						{l.health?.average_score == null ? '—' : `${Math.round(l.health.average_score)}%`}
					</span>
					<div class="min-w-0 flex-1">
						<div class="font-semibold">
							<a href="/libraries/{l.key}" class="hover:text-link">{l.title}</a>
							<span class="ml-2 rounded badge-sticker bg-sky px-1.5 py-0.5 text-xs font-normal ">
								{l.type === 'movie' ? 'Movies' : 'TV'} · {l.language || '?'}
							</span>
						</div>
						<div class="mt-0.5 text-xs text-muted">{label(l)} · {when(l.scanned_at)}</div>
						{#if l.health?.top_failing.length}
							<div class="mt-1.5 flex flex-wrap gap-1">
								{#each l.health.top_failing as f (f.id)}
									<a href="/libraries/{l.key}?failing={f.id}"
										class="rounded badge-sticker bg-cherry px-1.5 py-0.5 text-xs hover:brightness-105">
										{f.name}: {f.count}
									</a>
								{/each}
							</div>
						{/if}
					</div>
					<button
						class="shrink-0 btn-sticker bg-card text-ink px-3 py-1.5 text-sm"
						disabled={blocked}
						onclick={() => start(l.key)}
					>
						Scan
					</button>
				</li>
			{/each}
		</ul>
	{/if}
</section>
