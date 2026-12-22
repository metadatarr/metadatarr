<script lang="ts">
	import { onDestroy } from 'svelte';
	import { api, bytes, type FileLink, type LinkRow } from '#lib/api.ts';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { linkStates } from '#lib/library.ts';

	// The item's files and whether they are hard linked (#287). Nothing is
	// written to the disk or to Plex.
	let { itemKey, links, onchange }: { itemKey: string; links: FileLink[]; onchange: (links: FileLink[]) => void } = $props();

	let busy = $state('');
	let error = $state('');
	let copied = $state('');
	let undo = $state<LinkRow[] | null>(null);
	let timer: ReturnType<typeof setTimeout> | undefined;
	onDestroy(() => clearTimeout(timer));

	const meta = (s: FileLink['state']) => linkStates.find((m) => m.value === s)!;
	const day = (iso?: string) => {
		const d = new Date(iso ?? '');
		return d.toDateString() === new Date().toDateString() ? 'today' : `on ${d.toLocaleDateString(undefined, { dateStyle: 'medium' })}`;
	};
	function explain(f: FileLink): string {
		switch (f.state) {
			case 'unlinked': return 'No other file shares its data. It was copied instead of hard linked, or its torrent is gone. To save the space, import it again with hard links on.';
			case 'linked': return `It shares its data with ${f.links - 1} other file${f.links > 2 ? 's' : ''} on the same disk.`;
			case 'ignored': return `You said so ${day(f.ignored_at)}. It is left out of “No hard link” until the file changes.`;
			case 'missing': return 'Plex lists this file, but it was not there at the last check. It may have been moved or renamed: scan the library in Plex, then here.';
			default: return f.folder ? `Metadatarr cannot see the folder ${f.folder}.` : 'Metadatarr could not read this file. Check that the container may go through its folders.';
		}
	}

	async function act(name: string, run: () => Promise<void>) {
		busy = name;
		error = '';
		try {
			await run();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	const check = () => act('check', async () => onchange((await api<{ links: FileLink[] }>('POST', `/api/items/${itemKey}/hardlinks/check`)).links));
	const ignore = (path: string, on: boolean) => act(path, async () => {
		const rows = [{ rating_key: itemKey, path }];
		await api('POST', '/api/hardlinks/ignore', { rows, ignore: on });
		onchange(links.map((f) => (f.path === path ? { ...f, state: on ? 'ignored' : 'unlinked', ignored_at: on ? new Date().toISOString() : undefined } : f)));
		clearTimeout(timer);
		undo = on ? rows : null;
		if (on) timer = setTimeout(() => (undo = null), 10_000);
	});
	const copy = (path: string) => act('copy', async () => {
		await navigator.clipboard.writeText(path);
		copied = path;
	});
</script>

<section class="panel divide-y divide-line" aria-labelledby="file-title">
	{#each links as f, i (f.path)}
		{@const m = meta(f.state)}
		<div class="px-4 py-3">
			<div class="flex flex-wrap items-center gap-2">
				{#if !i}<h3 id="file-title" class="text-lg">{links.length > 1 ? 'Files' : 'File'}</h3>{/if}
				<StatusChip tone={m.tone} label={m.label} />
				<span class="ml-auto font-mono text-xs text-muted">{bytes(f.size)}</span>
			</div>
			<p class="mt-1.5 font-mono text-sm [overflow-wrap:anywhere]">{f.path}</p>
			<p class="mt-1.5 text-sm text-muted">{explain(f)}</p>
			<div class="mt-2.5 flex flex-wrap gap-2">
				{#if f.state === 'unlinked'}<button type="button" class="btn" disabled={!!busy} onclick={() => ignore(f.path, true)}>No link needed</button>{/if}
				{#if f.state === 'ignored'}<button type="button" class="btn" disabled={!!busy} onclick={() => ignore(f.path, false)}>Flag it again</button>{/if}
				{#if f.state === 'unlinked' || f.state === 'missing'}<button type="button" class="btn" disabled={!!busy} onclick={check}>{busy === 'check' ? 'Checking…' : 'Check again'}</button>{/if}
				{#if f.state === 'unchecked'}<a class="btn" href="/settings/connections#media">Open the settings</a>{/if}
				<button type="button" class="btn" onclick={() => copy(f.path)}>{copied === f.path ? 'Copied' : 'Copy the path'}</button>
			</div>
		</div>
	{/each}
	{#if error}<p class="px-4 py-2 text-sm text-danger" role="alert">{error}</p>{/if}
</section>
{#if undo}
	<div role="status" class="panel fixed bottom-20 left-1/2 z-30 flex w-max max-w-[92%] -translate-x-1/2 items-center gap-4 px-4 py-2.5 shadow-xl md:bottom-12">
		<span>No longer flagged. Nothing changed on the disk.</span>
		<button type="button" class="min-h-11 font-semibold text-link underline md:min-h-8" onclick={() => ignore(undo![0].path, false)}>Undo</button>
	</div>
{/if}
