<script lang="ts">
	import { untrack } from 'svelte';
	import { api, type Release, type ReleaseNotes, type VersionInfo } from '#lib/api.ts';
	import { session } from '#lib/session.svelte.ts';
	import GitHubMark from '#lib/components/GitHubMark.svelte';

	// Header version badge (GitHub link + version) and the "What's new" modal.
	// The modal opens by itself the first time a signed-in user opens a version
	// newer than the last one this browser saw; the version button reopens it.

	const SEEN_KEY = 'metadatarr.seenVersion';
	const REPO = 'https://github.com/metadatarr/metadatarr';

	let version = $state<string | null>(null);
	let releases = $state<Release[]>([]);
	let since = $state<string | null>(null);
	let loading = $state(false);
	let error = $state<string | null>(null);
	let dialog = $state<HTMLDialogElement>();

	const isRelease = $derived(!!version && /^\d+\.\d+\.\d+/.test(version));
	const releaseUrl = $derived(isRelease ? `${REPO}/releases/tag/v${version}` : REPO);
	const ready = $derived(!!session.me?.authenticated && !session.me.setup_required);

	function readSeen(): string | null {
		try {
			return localStorage.getItem(SEEN_KEY);
		} catch {
			return null;
		}
	}
	function markSeen() {
		if (!isRelease || !version) return;
		try {
			localStorage.setItem(SEEN_KEY, version);
		} catch {
			// storage unavailable: the notes show again next time
		}
	}

	async function fetchNotes(from: string | null): Promise<Release[]> {
		const q = from ? `?since=${encodeURIComponent(from)}` : '';
		return (await api<ReleaseNotes>('GET', `/api/release-notes${q}`)).releases;
	}

	$effect(() => {
		api<VersionInfo>('GET', '/api/version')
			.then((v) => (version = v.version))
			.catch(() => (version = null));
	});

	// First visit of a new version: show what changed since the last one seen.
	$effect(() => {
		if (!ready || !isRelease) return;
		untrack(async () => {
			const seen = readSeen();
			if (seen === version) return;
			try {
				// Never seen a version here (fresh install or browser): just the running one.
				const rs = seen ? await fetchNotes(seen) : (await fetchNotes(null)).filter((r) => r.version === version);
				if (rs.length === 0) {
					markSeen();
					return;
				}
				releases = rs;
				since = seen;
				error = null;
				dialog?.showModal();
			} catch {
				// Notes are a nicety: try again on the next load.
			}
		});
	});

	// The version button: the full history up to the running version.
	async function openAll() {
		since = null;
		error = null;
		loading = true;
		dialog?.showModal();
		try {
			releases = await fetchNotes(null);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			loading = false;
		}
	}

	const sectionColor = (title: string) => {
		const t = title.toLowerCase();
		if (t.includes('breaking')) return 'bg-sun';
		if (t.includes('feature')) return 'bg-grass';
		if (t.includes('fix')) return 'bg-cherry';
		if (t.includes('perf')) return 'bg-sky';
		return 'bg-card text-ink';
	};
	const linkLabel = (l: { label: string; kind: string }) => (l.kind === 'commit' ? l.label.slice(0, 7) : l.label);
	const linkTitle = { pr: 'Pull request', issue: 'Closes issue', commit: 'Commit' } as Record<string, string>;
</script>

{#if version}
	<span class="inline-flex items-center overflow-hidden rounded-full border-2 border-line bg-card text-ink">
		<!-- Hidden on a phone, where the header row has no room for it. -->
		<a href={releaseUrl} target="_blank" rel="noopener" class="hidden px-2 py-1 hover:bg-sun sm:block"
			title="Metadatarr on GitHub" aria-label="Metadatarr on GitHub">
			<GitHubMark />
		</a>
		{#if isRelease && ready}
			<button class="border-line px-2 py-0.5 sm:border-l-2 font-medium hover:bg-sun" onclick={openAll}
				title="What's new">v{version}</button>
		{:else}
			<span class="border-line px-2 py-0.5 font-medium sm:border-l-2">{isRelease ? `v${version}` : version}</span>
		{/if}
	</span>
{/if}

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog bind:this={dialog} aria-labelledby="release-notes-title" onclose={markSeen}
	onclick={(e) => e.target === dialog && dialog?.close()}
	class="m-auto max-h-[min(48rem,calc(100vh-2rem))] w-[min(44rem,calc(100vw-2rem))] card-sticker bg-paper p-0 text-ink whitespace-normal backdrop:bg-night/60">
	<div class="sticky top-0 flex flex-wrap items-center gap-3 border-b-3 border-line bg-sun px-4 py-3 text-on-fill">
		<h2 id="release-notes-title" class="text-xl font-semibold">What's new</h2>
		<a href={releaseUrl} target="_blank" rel="noopener" title="Release v{version} on GitHub"
			class="inline-flex items-center gap-1.5 rounded-full border-2 border-line bg-card px-2.5 py-0.5 text-sm font-semibold text-ink hover:underline">
			<GitHubMark />
			v{version}
		</a>
		<button class="ml-auto btn-sticker bg-card px-2.5 py-0.5 text-ink" aria-label="Close" onclick={() => dialog?.close()}>✕</button>
	</div>
	<div class="p-4">
		{#if since}
			<p class="mb-3 text-sm text-muted">Changes since v{since}.</p>
		{/if}
		{#if loading}
			<p class="text-muted">Loading…</p>
		{:else if error}
			<p class="text-danger" role="alert">{error}</p>
		{:else if releases.length === 0}
			<p class="text-muted">No release notes in this build. <a href="{REPO}/releases" target="_blank" rel="noopener" class="text-link hover:underline">See them on GitHub ↗</a></p>
		{/if}
		<div class="space-y-5">
			{#each releases as r (r.version)}
				<section>
					<h3 class="flex flex-wrap items-baseline gap-x-2 text-lg">
						<a href={r.url || `${REPO}/releases/tag/v${r.version}`} target="_blank" rel="noopener" class="hover:underline">v{r.version}</a>
						{#if r.date}<span class="text-sm font-normal text-muted">{r.date}</span>{/if}
						{#if r.version === version}<span class="badge-sticker bg-sun px-2 text-xs">current</span>{/if}
					</h3>
					{#each r.sections as s (s.title)}
						<h4 class="mt-2 mb-1"><span class="badge-sticker px-2 py-0.5 text-xs {sectionColor(s.title)}">{s.title}</span></h4>
						<ul class="ml-1 space-y-1.5 text-sm">
							{#each s.changes as c, i (i)}
								<li class="flex flex-wrap items-baseline gap-x-1.5">
									<span aria-hidden="true">•</span>
									{#if c.scope}<span class="font-semibold">{c.scope}:</span>{/if}
									<span>{c.text}</span>
									{#each c.links ?? [] as l (l.url)}
										<a href={l.url} target="_blank" rel="noopener" title={linkTitle[l.kind]}
											class="rounded-md border border-line/40 px-1 font-mono text-xs text-link hover:underline">{linkLabel(l)}</a>
									{/each}
								</li>
							{/each}
						</ul>
					{/each}
				</section>
			{/each}
		</div>
	</div>
</dialog>
