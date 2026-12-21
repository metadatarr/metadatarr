<script lang="ts">
	import { onDestroy } from 'svelte';
	import { api } from '#lib/api.ts';
	import Dialog from '#lib/components/Dialog.svelte';
	import GetSubtitles from '#lib/components/GetSubtitles.svelte';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { langName } from '#lib/flags.ts';
	import type { Status } from '#lib/library.ts';
	import { clock } from '#lib/review.ts';

	// Import subtitle files (#253): files, a folder or a zip are matched to a show's
	// episodes, shown to be corrected, and uploaded to Plex as the episodes' own
	// tracks on the "Upload" click only.
	type Row = {
		id: string; name: string; cues: number; episode: string; code: string; title: string; reason: string;
		lang: string; name_lang: string; text_lang: string;
		status: 'ready' | 'held' | 'conflict' | 'unmatched' | 'skipped' | 'unreadable';
		warnings: string[]; action: string; actions: string[]; checked: boolean;
		existing: { id: number; kind: string; title: string; codec: string }[];
		sync: { score: number; offset_ms: number; against: string } | null;
		fit: { last_end: number; film: number; ok: boolean };
		result: { Status?: string; status?: string; error?: string };
	};
	type View = {
		id: string; state: 'preview' | 'uploading' | 'done'; scope: 'show' | 'season'; show_title: string; season: number;
		numbering: string; language: string; detected_lang: string; detected_in: number; files: number; ignored: number;
		rows: Row[]; episodes: { key: string; code: string; title: string }[]; counts: Record<string, number>;
		can_upload: boolean; uploaded: number; failed: number; skipped: number; translate_to: string;
		translate_items: { rating_key: string; lang: string; label: string }[]; episode_count: number;
	};

	let { scopeKey, importId = '', scopeTitle = '', onclose, ondone }: {
		scopeKey: string; importId?: string; scopeTitle?: string; onclose: () => void; ondone?: () => void;
	} = $props();

	let translating = $state(false);
	let view = $state<View | null>(null);
	let busy = $state('');
	let error = $state('');
	let over = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;
	onDestroy(() => clearTimeout(timer));

	const count = (key: string) => view?.counts[key] ?? 0;
	const langs = ['en', 'fr', 'es', 'de', 'it', 'pt', 'nl', 'ja'];
	const numberings = { episode: 'Episode number', absolute: 'Number in the whole show', order: 'Order of the files' };
	const actions: Record<string, string> = { upload: 'Upload it', skip: 'Leave it out', alongside: 'Add beside the old one', replace: 'Replace the old one' };
	const chips: Record<Row['status'], Status> = {
		ready: { tone: 'ok', label: 'Ready' }, held: { tone: 'warn', label: 'Look at it' }, conflict: { tone: 'danger', label: 'Same episode twice' },
		unmatched: { tone: 'warn', label: 'No episode' }, skipped: { tone: 'neutral', label: 'Left out' }, unreadable: { tone: 'danger', label: 'Not readable' }
	};
	const results: Record<string, Status> = { uploaded: { tone: 'ok', label: 'In Plex' }, failed: { tone: 'danger', label: 'Failed' } };
	const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`;
	const statusOf = (r: Row) => r.result?.Status ?? r.result?.status ?? '';

	async function send(files: File[]) {
		if (!files.length) return;
		busy = 'Reading the files…';
		error = '';
		const fd = new FormData();
		for (const f of files) fd.append('file', f, f.name);
		try {
			const res = await fetch(`/api/items/${scopeKey}/subtitles/import`, { method: 'POST', body: fd, credentials: 'same-origin' });
			const data = await res.json().catch(() => ({}));
			if (!res.ok) throw new Error(data.error ?? `HTTP ${res.status}`);
			view = data;
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	const pickFiles = (e: Event) => {
		const input = e.currentTarget as HTMLInputElement;
		send([...(input.files ?? [])]);
		input.value = '';
	};
	function drop(e: DragEvent) {
		e.preventDefault();
		over = false;
		send([...(e.dataTransfer?.files ?? [])]);
	}

	async function patch(body: unknown) {
		if (!view) return;
		error = '';
		try {
			view = await api<View>('PUT', `/api/subtitle-imports/${view.id}`, body);
		} catch (e) {
			error = (e as Error).message;
		}
	}
	const row = (id: string, p: Record<string, unknown>) => patch({ rows: { [id]: p } });

	async function upload() {
		if (!view) return;
		busy = 'Starting…';
		error = '';
		try {
			view = await api<View>('POST', `/api/subtitle-imports/${view.id}/upload`);
			poll();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			busy = '';
		}
	}
	async function poll() {
		clearTimeout(timer);
		if (!view) return;
		try {
			view = await api<View>('GET', `/api/subtitle-imports/${view.id}`);
		} catch (e) {
			error = (e as Error).message;
			return;
		}
		if (view.state === 'uploading') timer = setTimeout(poll, 1500);
		else ondone?.();
	}
	// svelte-ignore state_referenced_locally
	if (importId) {
		view = null;
		api<View>('GET', `/api/subtitle-imports/${importId}`)
			.then((v) => {
				view = v;
				if (v.state === 'uploading') poll();
			})
			.catch((e) => (error = (e as Error).message));
	}

	function close() {
		if (view && view.state === 'preview') api('DELETE', `/api/subtitle-imports/${view.id}`).catch(() => {});
		onclose();
	}
	const wanted = $derived(
		(view?.translate_items ?? []).map((x) => ({ rating_key: x.rating_key, lang: x.lang, state: 'missing' as const, label: `${scopeTitle || view?.show_title} ${x.label}` }))
	);
	const heading = $derived(view?.state === 'done' ? 'The files are in Plex' : view?.state === 'uploading' ? 'Uploading to Plex…' : 'Import subtitle files');
	const where = $derived(`${view?.show_title ?? scopeTitle}${view?.scope === 'season' ? `, season ${view.season}` : ''}`);
</script>

{#if translating}<GetSubtitles items={wanted} way="translate" {onclose} />
{:else}
	<Dialog title={heading} width={view ? 'md:w-[62rem]' : 'md:w-[36rem]'} onclose={close}>
		<p class="mb-3 text-muted">{where}</p>
		{#if !view && !importId}
			<div role="presentation" class="rounded-[10px] border border-dashed p-6 text-center {over ? 'border-accent bg-select' : 'border-line bg-paper'}"
				ondragover={(e) => { e.preventDefault(); over = true; }} ondragleave={() => (over = false)} ondrop={drop}>
				<p class="max-md:hidden">Drop the files, a folder or a .zip here</p>
				<div class="flex flex-wrap justify-center gap-2.5 md:mt-3">
					<label class="btn btn-main {busy ? 'pointer-events-none opacity-50' : ''}">{busy || 'Choose files…'}<input type="file" multiple accept=".srt,.ass,.ssa,.vtt,.zip" class="sr-only" disabled={!!busy} onchange={pickFiles} /></label>
					<label class="btn max-md:hidden">Choose a folder…<input type="file" multiple class="sr-only" disabled={!!busy} onchange={pickFiles} {...{ webkitdirectory: true }} /></label>
				</div>
			</div>
			<p class="mt-3 text-sm text-muted">.srt, .ass, .ssa or .vtt, up to 200 files and 30 MB. You see which file goes with which episode first: nothing goes to Plex yet.</p>
		{:else if !view}
			{#if !error}<p class="text-muted" role="status">Loading…</p>{/if}
		{:else if view.state === 'preview'}
			<div class="flex flex-wrap items-end gap-3">
				<label class="text-sm text-muted max-md:flex-1">Match by
					<select class="field mt-1 block w-full" value={view.numbering} onchange={(e) => patch({ numbering: e.currentTarget.value })}>
						{#each Object.entries(numberings) as [v, label] (v)}<option value={v}>{label}</option>{/each}
					</select></label>
				<label class="text-sm text-muted max-md:flex-1">Language of the files
					<select class="field mt-1 block w-full" value={view.language} onchange={(e) => patch({ language: e.currentTarget.value })}>
						<option value="">{view.detected_lang ? `${langName(view.detected_lang)}, seen in ${view.detected_in} of ${view.files}` : 'Read from each file'}</option>
						{#each langs as l (l)}<option value={l}>{langName(l)}</option>{/each}
					</select></label>
				<p class="ml-auto text-sm text-muted">{plural(view.files, 'file')}{view.ignored ? `, ${plural(view.ignored, 'other file')} left out` : ''}</p>
			</div>
			<ul class="mt-3 divide-y divide-line rounded-lg border border-line">
				{#each view.rows as r (r.id)}
					<li class="grid gap-x-4 gap-y-2 px-3 py-2.5 md:grid-cols-[minmax(0,1fr)_13rem_8rem_13rem] {r.status === 'skipped' ? 'opacity-60' : ''}">
						<div class="min-w-0">
							<p class="truncate font-mono text-sm" title={r.name}>{r.name}</p>
							<div class="mt-1 flex flex-wrap items-center gap-x-2.5 gap-y-1 text-sm text-muted"><StatusChip {...chips[r.status]} />
								{#if r.sync}<span title="Compared with {r.sync.against}">Sync {r.sync.score} %{r.sync.offset_ms ? `, moved by ${(r.sync.offset_ms / 1000).toFixed(1)} s` : ''}</span>{/if}
								{#if r.fit.film && !r.fit.ok}<span class="text-warn">Ends at {clock(r.fit.last_end)} of {clock(r.fit.film)}</span>{/if}</div>
							{#each r.warnings as w (w)}<p class="mt-1 text-sm text-warn">{w}</p>{/each}
							{#if r.status === 'held' || r.checked}<label class="mt-1 flex items-center gap-2 text-sm max-md:min-h-11"><input type="checkbox" class="size-4" checked={r.checked} onchange={(e) => row(r.id, { checked: e.currentTarget.checked })} />Upload it anyway</label>{/if}
						</div>
						{#if r.status === 'unreadable'}<p class="text-danger md:col-span-3">{r.reason}</p>
						{:else}
							<div class="min-w-0"><select class="field w-full" aria-label="Episode of {r.name}" value={r.status === 'skipped' && !r.episode ? 'skip' : r.episode} onchange={(e) => row(r.id, { episode: e.currentTarget.value })}>
									<option value="">Choose the episode</option>
									{#each view.episodes as ep (ep.key)}<option value={ep.key}>{ep.code} {ep.title}</option>{/each}
									<option value="skip">Leave this file out</option>
								</select>
								<p class="mt-1 text-xs text-muted">{r.reason}</p></div>
							<select class="field w-full self-start" aria-label="Language of {r.name}" value={r.lang} onchange={(e) => row(r.id, { lang: e.currentTarget.value })}>
								<option value="">Language?</option>
								{#each langs as l (l)}<option value={l}>{langName(l)}</option>{/each}
							</select>
							<div class="min-w-0">
								{#if r.actions.length}<select class="field w-full" aria-label="What to do with {r.name}" value={r.action} onchange={(e) => row(r.id, { action: e.currentTarget.value })}>
										{#each r.actions as a (a)}<option value={a}>{actions[a]}</option>{/each}
									</select>{/if}
								{#if r.existing.length}<p class="mt-1 text-xs text-muted">Plex has {langName(r.lang)} already{r.existing.every((t) => t.kind === 'embedded') ? ', in the video' : ''}</p>{/if}
							</div>
						{/if}
					</li>
				{/each}
			</ul>
			{#if count('conflict')}<p class="mt-3 text-danger" role="alert">{plural(count('conflict'), 'file')} on the same episode: change or leave out one.</p>{/if}
			<p class="mt-3 text-sm text-muted">Each file goes to Plex as the episode's own subtitle. What Plex plays does not change.</p>
		{:else}
			{#if view.state === 'done'}<p class="mb-3" role="status">{plural(view.uploaded, 'file')} uploaded{view.skipped ? `, ${view.skipped} left out` : ''}{view.failed ? `, ${view.failed} failed` : ''}.{view.uploaded ? ' They can now be translated, and used to check the timing of other subtitles.' : ''}</p>{/if}
			<ul class="divide-y divide-line rounded-lg border border-line">
				{#each view.rows.filter(statusOf) as r (r.id)}
					<li class="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2"><span class="w-16 font-mono text-sm text-muted">{r.code}</span><span class="min-w-0 flex-1 truncate">{r.name}</span>
						<StatusChip {...results[statusOf(r)] ?? { tone: 'run', label: 'Waiting' }} />
						{#if statusOf(r) === 'failed'}<p class="w-full text-sm text-danger">{r.result.error}</p>{/if}</li>
				{/each}
			</ul>
		{/if}
		{#if error}<p class="mt-3 text-danger" role="alert">{error}</p>{/if}
		{#snippet foot()}
			{#if !view || view.state === 'preview'}
				<button type="button" class="btn" onclick={close}>Cancel</button>
				{#if view}<button type="button" class="btn btn-main" disabled={!view.can_upload || !!busy} onclick={upload}>{busy || `Upload ${plural(count('ready'), 'subtitle')} to Plex`}</button>{/if}
			{:else}
				{#if view.state === 'done' && view.failed}<button type="button" class="btn" onclick={upload}>Try the failed ones again</button>{/if}
				{#if view.state === 'done' && view.uploaded && view.translate_to}
					<button type="button" class="btn" onclick={close}>Done</button>
					<button type="button" class="btn btn-main" onclick={() => (translating = true)}>Translate {view.uploaded === 1 ? 'it' : `these ${view.uploaded}`} to {langName(view.translate_to)}…</button>
				{:else}<button type="button" class="btn {view.state === 'done' ? 'btn-main' : ''}" onclick={close}>{view.state === 'done' ? 'Done' : 'Close'}</button>{/if}
			{/if}
		{/snippet}
	</Dialog>
{/if}
