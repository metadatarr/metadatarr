<script lang="ts">
	import { untrack } from 'svelte';
	import { api, type Release, type ReleaseNotes, type VersionInfo } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import type { Tone } from '#lib/library.ts';
	import { frame } from '#lib/frame.svelte.ts';
	import { session } from '#lib/session.svelte.ts';

	// The "What's new" dialog. It opens by itself the first time a signed-in user
	// opens a version newer than the last one this browser saw; the version in the
	// side menu and in Settings reopens it (frame.openNotes).

	const SEEN_KEY = 'metadatarr.seenVersion';
	const REPO = 'https://github.com/metadatarr/metadatarr';

	const version = $derived(frame.version);
	let releases = $state<Release[]>([]);
	let since = $state<string | null>(null);
	let loading = $state(false);
	let error = $state<string | null>(null);
	let open = $state(false);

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
			.then((v) => (frame.version = v.version))
			.catch(() => (frame.version = null));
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
				open = true;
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
		open = true;
		try {
			releases = await fetchNotes(null);
		} catch (e) {
			error = (e as Error).message;
		} finally {
			loading = false;
		}
	}

	$effect(() => {
		frame.openNotes = isRelease && ready ? openAll : null;
	});

	// The kinds of change, in a release's own words, with a status color where it says something.
	const toneOf = (title: string): Tone => {
		const t = title.toLowerCase();
		return t.includes('breaking') ? 'warn' : t.includes('feature') ? 'ok' : 'neutral';
	};
	const linkLabel = (l: { label: string; kind: string }) => (l.kind === 'commit' ? l.label.slice(0, 7) : l.label);
	const linkTitle = { pr: 'Pull request', issue: 'Closes issue', commit: 'Commit' } as Record<string, string>;
</script>

{#if open}
	<Dialog title="What's new" width="md:w-[44rem]" onclose={() => { open = false; markSeen(); }}>
		{#snippet extra()}<a href={releaseUrl} target="_blank" rel="noopener" class="text-sm text-link underline underline-offset-2">Version {version} on GitHub ↗</a>{/snippet}
		{#if since}<p class="mb-3 text-muted">Since version {since}.</p>{/if}
		{#if loading}<p class="text-muted">Loading…</p>
		{:else if error}<p class="text-danger" role="alert">{error}</p>
		{:else if !releases.length}<p class="text-muted">This build has no release notes. <a href="{REPO}/releases" target="_blank" rel="noopener" class="text-link underline underline-offset-2">See them on GitHub ↗</a></p>{/if}
		<div class="space-y-5">
			{#each releases as r (r.version)}
				<section>
					<h3 class="flex flex-wrap items-baseline gap-x-2 text-lg"><a href={r.url || `${REPO}/releases/tag/v${r.version}`} target="_blank" rel="noopener" class="hover:underline">{r.version}</a>
						{#if r.date}<span class="text-sm font-normal text-muted">{r.date}</span>{/if}{#if r.version === version}<span class="text-sm font-normal text-muted">the one you run</span>{/if}</h3>
					{#each r.sections as s (s.title)}
						<h4 class="mt-2 mb-1"><StatusChip tone={toneOf(s.title)} label={s.title} /></h4>
						<ul class="ml-4 list-disc space-y-1">
							{#each s.changes as c, i (i)}
								<li>{#if c.scope}<b class="font-semibold">{c.scope}:</b>{/if} {c.text}
									{#each c.links ?? [] as l (l.url)}<a href={l.url} target="_blank" rel="noopener" title={linkTitle[l.kind]} class="ml-1.5 font-mono text-xs text-link hover:underline">{linkLabel(l)}</a>{/each}</li>
							{/each}
						</ul>
					{/each}
				</section>
			{/each}
		</div>
	</Dialog>
{/if}
