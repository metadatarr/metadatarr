<script lang="ts">
	import { api, scoreClass, type Library, type Scan } from '#lib/api.ts';

	// onscanned is called whenever the latest scan is known to be finished
	// (on load and when a running scan completes).
	let { onscanned }: { onscanned?: () => void } = $props();

	let libraries = $state<Library[] | null>(null);
	let scan = $state<Scan | null>(null);
	let error = $state<string | null>(null);
	let timer: ReturnType<typeof setTimeout> | undefined;

	const running = $derived(scan?.status === 'running');
	const percent = $derived(
		scan && scan.total > 0 ? Math.min(100, Math.round((scan.done / scan.total) * 100)) : 0
	);

	async function loadLibraries() {
		libraries = (await api<{ libraries: Library[] }>('GET', '/api/libraries')).libraries;
	}

	async function pollScan() {
		clearTimeout(timer);
		try {
			scan = (await api<{ scan: Scan | null }>('GET', '/api/scans/latest')).scan;
			if (scan?.status === 'running') {
				timer = setTimeout(pollScan, 1000);
			} else {
				await loadLibraries();
				onscanned?.();
			}
		} catch (e) {
			error = (e as Error).message;
		}
	}

	async function start(libraryKey = '') {
		error = null;
		try {
			scan = (await api<{ scan: Scan }>('POST', '/api/scans', { library_key: libraryKey })).scan;
			timer = setTimeout(pollScan, 500);
		} catch (e) {
			error = (e as Error).message;
		}
	}

	const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`;

	function label(l: Library): string {
		const c = l.counts;
		const parts =
			l.type === 'movie'
				? [plural(c.movie ?? 0, 'movie')]
				: [plural(c.show ?? 0, 'show'), plural(c.season ?? 0, 'season')];
		if (c.collection) parts.push(plural(c.collection, 'collection'));
		return parts.join(' · ');
	}

	function when(ts: string | null): string {
		return ts ? new Date(ts).toLocaleString() : 'never scanned';
	}

	$effect(() => {
		pollScan();
		return () => clearTimeout(timer);
	});
</script>

<section class="mt-10">
	<div class="flex items-center justify-between">
		<h2 class="text-xl font-semibold">Libraries</h2>
		<button
			class="rounded-lg bg-amber-500 px-3 py-1.5 text-sm font-semibold text-slate-950 hover:bg-amber-400 disabled:opacity-60"
			disabled={running}
			onclick={() => start()}
		>
			Scan all
		</button>
	</div>

	{#if scan && (running || scan.status === 'failed' || scan.message)}
		<div class="mt-4 rounded-lg border border-slate-800 p-4 text-sm" aria-live="polite">
			{#if running}
				<div class="flex justify-between text-slate-300">
					<span>
						{scan.phase === 'tmdb'
							? 'Linking with TMDB…'
							: `Reading ${scan.library_key ? 'library' : 'all libraries'} from Plex…`}
					</span>
					<span>{scan.done} / {scan.total || '?'}</span>
				</div>
				<div class="mt-2 h-2 overflow-hidden rounded bg-slate-800">
					<div class="h-full bg-amber-500 transition-all" style="width: {percent}%"></div>
				</div>
			{:else if scan.status === 'failed'}
				<span class="text-rose-400">Last scan failed: {scan.error}</span>
			{:else if scan.message}
				<span class="text-amber-300">{scan.message}</span>
				<a href="/settings" class="ml-1 text-amber-400 underline">Open settings</a>
			{/if}
		</div>
	{/if}

	{#if error}
		<p class="mt-4 text-sm text-rose-400">{error}</p>
	{/if}

	{#if libraries === null}
		<p class="mt-4 text-slate-400">Loading…</p>
	{:else if libraries.length === 0 && !running}
		<p class="mt-4 text-slate-400">
			No library scanned yet. Click <span class="font-semibold">Scan all</span> to read your movie and
			TV libraries from Plex.
		</p>
	{:else}
		<ul class="mt-4 divide-y divide-slate-800 rounded-lg border border-slate-800">
			{#each libraries as l (l.key)}
				<li class="flex items-center justify-between gap-4 p-4">
					<span class="w-14 shrink-0 rounded px-1.5 py-1 text-center text-sm font-semibold {scoreClass(l.health?.average_score ?? null)}"
						title="Average health">
						{l.health?.average_score == null ? '—' : `${Math.round(l.health.average_score)}%`}
					</span>
					<div class="min-w-0 flex-1">
						<div class="font-semibold">
							<a href="/libraries/{l.key}" class="hover:text-amber-400">{l.title}</a>
							<span class="ml-2 rounded bg-slate-800 px-1.5 py-0.5 text-xs font-normal text-slate-400">
								{l.type === 'movie' ? 'Movies' : 'TV'} · {l.language || '?'}
							</span>
						</div>
						<div class="mt-0.5 text-xs text-slate-400">{label(l)} · {when(l.scanned_at)}</div>
						{#if l.health?.top_failing.length}
							<div class="mt-1.5 flex flex-wrap gap-1">
								{#each l.health.top_failing as f (f.id)}
									<a href="/libraries/{l.key}?failing={f.id}"
										class="rounded bg-rose-500/10 px-1.5 py-0.5 text-xs text-rose-300 hover:bg-rose-500/20">
										{f.name}: {f.count}
									</a>
								{/each}
							</div>
						{/if}
					</div>
					<button
						class="shrink-0 rounded-lg border border-slate-700 px-3 py-1.5 text-sm hover:bg-slate-800 disabled:opacity-50"
						disabled={running}
						onclick={() => start(l.key)}
					>
						Scan
					</button>
				</li>
			{/each}
		</ul>
	{/if}
</section>
