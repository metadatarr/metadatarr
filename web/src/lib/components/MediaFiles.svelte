<script lang="ts">
	import { onDestroy } from 'svelte';
	import { page } from '$app/state';
	import { api, type HardlinkStatus, type MediaFolder } from '#lib/api.ts';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { ago } from '#lib/time.ts';

	// Settings, Connections: the media folders for hard links (#287). There is
	// no switch: finding a folder in the container turns it on.
	let { open = $bindable('') }: { open?: string } = $props();

	let status = $state.raw<HardlinkStatus | null>(null);
	let error = $state('');
	let busy = $state(false);
	let lines = $state(false); // in use: the setup lines are shown
	let copied = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;
	onDestroy(() => clearTimeout(timer));

	const isOpen = $derived(open === 'media');
	function set(s: HardlinkStatus) {
		status = s;
		clearTimeout(timer);
		if (s.checking) timer = setTimeout(() => load('GET', '/api/hardlinks'), 1500);
	}
	async function load(method: string, url: string) {
		try {
			set(await api<HardlinkStatus>(method, url));
			error = '';
		} catch (e) {
			error = (e as Error).message;
		}
	}
	load('GET', '/api/hardlinks');
	async function check() {
		busy = true;
		await load('POST', '/api/hardlinks/check');
		busy = false;
	}

	const found = $derived(status?.folders.filter((f) => f.found).length ?? 0);
	// The line of each folder; only the part before the colon is the user's.
	const volumes = $derived.by(() => {
		const seen: Record<string, number> = {};
		return (status?.folders ?? []).map((f: MediaFolder) => {
			const name = f.library.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, '-').replace(/^-|-$/g, '') || 'media';
			const i = (seen[name] = (seen[name] ?? 0) + 1);
			return { yours: `/your/folder/for/${name}${i > 1 ? `-${i}` : ''}`, rest: `:${f.path}:ro` };
		});
	});
	async function copy() {
		try {
			await navigator.clipboard.writeText(['volumes:', ...volumes.map((v) => `  - ${v.yours}${v.rest}`)].join('\n'));
			copied = true;
		} catch {
			error = 'The browser did not let us copy: select the lines instead.';
		}
	}
	$effect(() => {
		if (page.url.hash === '#media') open = 'media';
	});
	const scroll = (el: HTMLElement) => {
		if (page.url.hash === '#media') el.scrollIntoView({ block: 'center' });
	};
	const count = (n: number) => n.toLocaleString();
</script>

<div id="media" class="px-4 py-3 {isOpen ? 'bg-select' : ''}" {@attach scroll}>
	<div class="flex flex-wrap items-center gap-x-4 gap-y-2">
		<div class="min-w-0 flex-1 basis-28">
			<b class="font-semibold">Media files</b>
			<p class="text-sm text-muted">Finds films and episodes without a hard link. {status?.checking ? 'Checking the files…' : status?.active && status.checked_at ? `Checked ${ago(status.checked_at)}.` : 'Optional.'}</p>
		</div>
		{#if !status}<StatusChip tone="neutral" label={error ? 'Unknown' : 'Checking…'} />
		{:else if !status.active}<StatusChip tone="neutral" label="Not set up" />
		{:else}<StatusChip tone={found === status.folders.length ? 'ok' : 'warn'} label={found === status.folders.length ? `${found} folder${found === 1 ? '' : 's'} found` : `${found} of ${status.folders.length} folders found`} />{/if}
		{#if !isOpen}<button type="button" class="btn" aria-expanded="false" aria-label="{status?.active ? 'Edit' : 'Set up'} Media files" onclick={() => (open = 'media')}>{status?.active ? 'Edit' : 'Set up'}</button>{/if}
	</div>
	{#if error}<p class="mt-2 text-sm text-danger" role="alert">{error}</p>{/if}
	{#if isOpen && status}
		<div class="mt-3 max-w-3xl">
			{#if !status.active || lines}
				<p class="text-sm text-muted">Metadatarr can tell you which films and episodes have no hard link, so take their own space on the disk. For that it must see the files. It only reads their size and number of links, never what is in them, and never changes them.</p>
				{#if volumes.length}
					<p class="mt-3 text-sm">1. Add these lines to Metadatarr in your Docker Compose file. Replace the orange part with the folder on your server. The rest is the folder as Plex sees it: keep it.</p>
					<pre class="mt-2 overflow-x-auto rounded-lg border border-line bg-field p-3 font-mono text-sm">volumes:{#each volumes as v (v.rest)}{'\n'}  - <span class="text-warn">{v.yours}</span>{v.rest}{/each}</pre>
					<p class="mt-2 text-sm">2. Start Metadatarr again, then come back here.</p>
					<p class="mt-2 text-sm text-muted">Some network shares show every file as not linked. If yours does, remove the lines.</p>
				{:else}<p class="mt-3 text-sm">Choose a Plex server with a film or show library first.</p>{/if}
			{/if}
			{#if status.active}
				<ul class="mt-3 divide-y divide-line rounded-lg border border-line">
					{#each status.folders as f (f.library + f.path)}
						<li class="flex flex-wrap items-center gap-x-4 gap-y-1 px-3 py-2">
							<div class="min-w-0 flex-1 basis-40">
								<p class="font-mono text-sm [overflow-wrap:anywhere]">{f.path}</p>
								<p class="text-sm text-muted">{f.found ? `${count(f.files)} file${f.files === 1 ? '' : 's'}, ${count(f.unlinked)} without a hard link` : 'Not in the container: add it, then restart'}</p>
							</div>
							<StatusChip tone={f.found ? 'ok' : 'neutral'} label={f.found ? 'Found' : 'Not found'} />
						</li>
					{/each}
				</ul>
				<p class="mt-2 text-sm text-muted">Checked again after each scan. Files in a folder that is not found are left out: they are not flagged.</p>
			{/if}
			<div class="mt-3 flex flex-wrap items-center gap-2">
				<button type="button" class="btn btn-main" disabled={busy || status.checking} onclick={check}>{status.checking ? 'Checking…' : status.active ? 'Check the files now' : 'Check again'}</button>
				{#if status.active && status.unlinked}<a class="btn" href="/library?view=hardlink">See the {count(status.unlinked)} without a link</a>{/if}
				{#if status.active}<button type="button" class="btn" aria-expanded={lines} onclick={() => (lines = !lines)}>{lines ? 'Hide the setup lines' : 'Show the setup lines'}</button>{/if}
				{#if !status.active || lines}<button type="button" class="btn" disabled={!volumes.length} onclick={copy}>{copied ? 'Copied' : 'Copy the lines'}</button>{/if}
				<button type="button" class="btn border-transparent bg-transparent" onclick={() => { open = ''; lines = false; }}>Close</button>
			</div>
		</div>
	{/if}
</div>
