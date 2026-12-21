<script lang="ts">
	import { onDestroy } from 'svelte';
	import { api } from '#lib/api.ts';
	import { flag, langName } from '#lib/flags.ts';
	import PlanSheet from '#lib/components/PlanSheet.svelte';

	// Import subtitle files (#253, storyboard 20a–20g): files, a folder or a zip are
	// chosen in the browser, matched to a show's or season's episodes, shown as a
	// preview to fix, and uploaded to Plex as the episodes' own tracks on the
	// "Upload" click only. The done screen opens the ✦ Translate plan.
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

	let plan = $state(false);
	let dialog = $state<HTMLDialogElement>();
	$effect(() => {
		if (dialog && !plan) dialog.showModal();
	});
	let view = $state<View | null>(null);
	let busy = $state('');
	let error = $state<string | null>(null);
	let over = $state(false);
	let timer: ReturnType<typeof setTimeout> | undefined;
	onDestroy(() => clearTimeout(timer));

	const tr = (key: string) => (view?.counts[key] ?? 0);
	const langs = ['en', 'fr', 'es', 'de', 'it', 'pt', 'nl', 'ja'];
	const numberings = $derived([
		{ v: 'episode', l: 'Episode number' },
		{ v: 'absolute', l: 'Absolute number' },
		{ v: 'order', l: 'Order of the files' }
	]);
	const mmss = (ms: number) => `${Math.floor(ms / 60000)}:${String(Math.floor(ms / 1000) % 60).padStart(2, '0')}`;
	const resultStatus = (r: Row) => r.result?.Status ?? r.result?.status ?? '';

	async function send(files: File[]) {
		if (!files.length) return;
		busy = 'Reading the files…';
		error = null;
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
		error = null;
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
		error = null;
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

	async function close() {
		if (view && view.state === 'preview') api('DELETE', `/api/subtitle-imports/${view.id}`).catch(() => {});
		dialog?.close();
		onclose();
	}
	const planItems = $derived(
		(view?.translate_items ?? []).map((x) => ({ rating_key: x.rating_key, lang: x.lang, state: 'missing' as const, label: `${scopeTitle || view?.show_title} ${x.label}` }))
	);
	const rowClass = (s: Row['status']) =>
		s === 'conflict' || s === 'unreadable' ? 'bg-cherry/20' : s === 'held' || s === 'unmatched' ? 'bg-sun/25' : s === 'skipped' ? 'opacity-60' : '';
</script>

{#if plan}
	<PlanSheet title="Translate the imported subtitles" subtitle={`${planItems.length} episodes of ${view?.show_title ?? ''}`} items={planItems} mode="translate" onclose={() => { plan = false; onclose(); }} />
{:else}
<dialog bind:this={dialog} onclose={onclose} class="m-auto w-[min(60rem,96vw)] card-sticker p-5 text-ink backdrop:bg-night/60" aria-labelledby="import-title">
	<h2 id="import-title" class="text-2xl font-semibold">
		{#if view?.state === 'done'}Import finished{:else if view?.state === 'uploading'}Uploading to Plex…{:else}Import subtitle files{/if}
		<span class="text-base font-normal text-muted">· {view?.show_title ?? scopeTitle}{view?.scope === 'season' ? ` · season ${view.season}` : ''}</span>
	</h2>

	<!-- svelte-ignore state_referenced_locally -->
	{#if !view && !importId}
		<!-- 20a: choose the files -->
		<p class="mt-2 text-sm text-muted">Choose the subtitle files of {scopeTitle || 'the season'}: several files, a folder or one .zip (.srt, .ass, .ssa, .vtt, up to 200 files and 30 MB). Nothing is sent to Plex yet.</p>
		<div role="presentation" class="mt-3 rounded-2xl border-2 border-dashed border-line p-6 text-center {over ? 'bg-sun/30' : 'bg-paper'}"
			ondragover={(e) => { e.preventDefault(); over = true; }} ondragleave={() => (over = false)} ondrop={drop}>
			<p class="font-semibold">Drop the files or the folder here</p>
			<div class="mt-3 flex flex-wrap justify-center gap-2">
				<label class="btn-sticker cursor-pointer bg-sun px-3 py-1.5 text-ink">Choose files…
					<input type="file" multiple accept=".srt,.ass,.ssa,.vtt,.zip" class="sr-only" onchange={pickFiles} />
				</label>
				<label class="btn-sticker cursor-pointer bg-card px-3 py-1.5 text-ink">Choose a folder…
					<input type="file" multiple class="sr-only" onchange={pickFiles} {...{ webkitdirectory: true }} />
				</label>
			</div>
		</div>
		{#if busy}<p class="mt-3 text-muted">{busy}</p>{/if}
	{:else if !view}
		{#if !error}<p class="mt-3 text-muted">Loading…</p>{/if}
	{:else if view.state === 'preview'}
		<!-- 20b–20e: the preview -->
		<div class="mt-3 flex flex-wrap items-end gap-3 text-sm">
			<label class="flex flex-col gap-0.5 font-semibold">Match by
				<select class="rounded-lg border-2 border-line bg-card px-2 py-1 font-normal" value={view.numbering} onchange={(e) => patch({ numbering: e.currentTarget.value })}>
					{#each numberings as n (n.v)}<option value={n.v}>{n.l}</option>{/each}
				</select>
			</label>
			<label class="flex flex-col gap-0.5 font-semibold">Language of the files
				<select class="rounded-lg border-2 border-line bg-card px-2 py-1 font-normal" value={view.language} onchange={(e) => patch({ language: e.currentTarget.value })}>
					<option value="">{view.detected_lang ? `${langName(view.detected_lang)} · detected in ${view.detected_in} of ${view.files}` : 'Detect for each file'}</option>
					{#each langs as l (l)}<option value={l}>{flag(l)} {langName(l)}</option>{/each}
				</select>
			</label>
			<span class="ml-auto text-muted">{view.files} file{view.files === 1 ? '' : 's'}{view.ignored ? ` · ${view.ignored} other file${view.ignored === 1 ? '' : 's'} left out` : ''}</span>
		</div>
		<div class="mt-3 max-h-[55vh] overflow-auto rounded-xl border-2 border-line">
			<table class="w-full text-left text-sm">
				<thead class="sticky top-0 bg-card text-xs text-muted"><tr><th class="p-2">File</th><th class="p-2">Episode</th><th class="p-2">Language</th><th class="p-2">Checks</th><th class="p-2">What to do</th></tr></thead>
				<tbody>
					{#each view.rows as r (r.id)}
						<tr class="border-t border-line/30 align-top {rowClass(r.status)}">
							<td class="max-w-56 p-2"><span class="block truncate font-mono text-xs" title={r.name}>{r.name}</span><span class="text-xs text-muted">{r.cues} lines</span></td>
							<td class="p-2">
								{#if r.status === 'unreadable'}<span class="text-danger">{r.reason}</span>
								{:else}
									<select class="max-w-48 rounded-lg border-2 border-line bg-card px-1 py-0.5" aria-label="Episode of {r.name}" value={r.status === 'skipped' && !r.episode ? 'skip' : r.episode}
										onchange={(e) => row(r.id, { episode: e.currentTarget.value })}>
										<option value="">— not matched —</option>
										{#each view.episodes as ep (ep.key)}<option value={ep.key}>{ep.code} {ep.title}</option>{/each}
										<option value="skip">Skip this file</option>
									</select>
									<span class="mt-0.5 block text-xs text-muted">{r.reason}</span>
								{/if}
							</td>
							<td class="p-2">
								<select class="rounded-lg border-2 border-line bg-card px-1 py-0.5" aria-label="Language of {r.name}" value={r.lang} onchange={(e) => row(r.id, { lang: e.currentTarget.value })}>
									<option value="">?</option>
									{#each langs as l (l)}<option value={l}>{flag(l)} {langName(l)}</option>{/each}
								</select>
							</td>
							<td class="p-2 text-xs">
								{#if r.fit.film}<span class={r.fit.ok ? '' : 'font-semibold text-danger'}>ends {mmss(r.fit.last_end)} of {mmss(r.fit.film)}</span><br />{/if}
								{#if r.sync}<span title="Scored against {r.sync.against}">sync {r.sync.score} %{r.sync.offset_ms ? ` · ${r.sync.offset_ms > 0 ? '+' : ''}${(r.sync.offset_ms / 1000).toFixed(1)} s fixed` : ''}</span><br />{/if}
								{#each r.warnings as w (w)}<span class="block text-danger">{w}</span>{/each}
								{#if r.status === 'held'}
									<label class="mt-0.5 flex items-center gap-1"><input type="checkbox" checked={r.checked} onchange={(e) => row(r.id, { checked: e.currentTarget.checked })} /> keep it anyway</label>
								{/if}
							</td>
							<td class="p-2 text-xs">
								{#if r.existing.length}<span class="mb-0.5 block text-muted">has {langName(r.lang)} already: {r.existing.map((t) => `${t.kind === 'embedded' ? 'Embedded' : 'External'} · ${t.codec.toUpperCase()}`).join(', ')}</span>{/if}
								{#if r.actions.length}
									<select class="rounded-lg border-2 border-line bg-card px-1 py-0.5" aria-label="Action for {r.name}" value={r.action} onchange={(e) => row(r.id, { action: e.currentTarget.value })}>
										{#each r.actions as a (a)}<option value={a}>{({ upload: 'Upload', skip: 'Skip', alongside: 'Add alongside', replace: 'Replace the old track' })[a]}</option>{/each}
									</select>
								{/if}
								<span class="mt-0.5 block font-semibold">{({ ready: 'ready', held: 'held', conflict: 'conflict', unmatched: 'not matched', skipped: 'skipped', unreadable: 'unreadable' })[r.status]}</span>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		{#if tr('conflict')}<p class="mt-2 text-sm text-danger" role="alert">{tr('conflict')} files are on the same episode: change or skip one.</p>{/if}
		<p class="mt-2 text-xs text-muted">Upload sends each ready file to Plex as the episode's own {view.language ? langName(view.language) : ''} track and leaves Plex's subtitle selection as it is.</p>
		<div class="mt-3 flex flex-wrap justify-end gap-2">
			<button type="button" class="btn-sticker bg-card px-4 py-1.5 text-ink" onclick={close}>Cancel</button>
			<button type="button" class="btn-sticker bg-sun px-4 py-1.5 font-semibold text-ink" disabled={!view.can_upload || !!busy} onclick={upload}>
				{busy || `Upload ${tr('ready')} subtitle${tr('ready') === 1 ? '' : 's'} to Plex`}</button>
		</div>
	{:else}
		<!-- 20f: upload progress and the done screen -->
		<ul class="mt-3 max-h-[45vh] overflow-auto text-sm">
			{#each view.rows.filter((r) => resultStatus(r)) as r (r.id)}
				<li class="flex items-center gap-2 border-b border-line/20 py-1">
					<span class="w-16 font-mono text-xs text-muted">{r.code}</span><span class="min-w-0 flex-1 truncate">{r.name}</span>
					<span class="text-xs font-semibold {resultStatus(r) === 'failed' ? 'text-danger' : ''}">{resultStatus(r) === 'uploaded' ? '✓ uploaded' : resultStatus(r) === 'failed' ? `failed: ${r.result.error}` : 'waiting…'}</span>
				</li>
			{/each}
		</ul>
		{#if view.state === 'done'}
			<p class="mt-3">{view.uploaded} uploaded · {view.skipped} skipped · {view.failed} failed. They are now these episodes' reference.</p>
		{/if}
		<div class="mt-3 flex flex-wrap justify-end gap-2">
			{#if view.state === 'done' && view.failed}<button type="button" class="btn-sticker bg-card px-4 py-1.5 text-ink" onclick={upload}>Retry the failed</button>{/if}
			<button type="button" class="btn-sticker bg-card px-4 py-1.5 text-ink" onclick={close}>{view.state === 'done' ? 'Done' : 'Close'}</button>
			{#if view.state === 'done' && view.uploaded && view.translate_to}
				<button type="button" class="btn-sticker bg-sun px-4 py-1.5 font-semibold text-ink" onclick={() => { dialog?.close(); plan = true; }}>
					✦ Translate these {view.uploaded} into {langName(view.translate_to)}…</button>
			{/if}
		</div>
	{/if}
	{#if error}<p class="mt-3 text-sm text-danger" role="alert">{error}</p>{/if}
	{#if !view || view.state === 'preview'}
		{#if !view}<div class="mt-3 flex justify-end"><button type="button" class="btn-sticker bg-card px-4 py-1.5 text-ink" onclick={close}>Cancel</button></div>{/if}
	{/if}
</dialog>
{/if}
