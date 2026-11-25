<script lang="ts">
	import { api, type WebhookInfo } from '#lib/api.ts';

	let info = $state<WebhookInfo | null>(null);
	let error = $state<string | null>(null);
	let copied = $state(false);
	let confirming = $state(false);

	const url = $derived(info ? window.location.origin + info.path : '');

	async function load(method = 'GET', path = '/api/webhooks/plex') {
		error = null;
		try {
			info = await api<WebhookInfo>(method, path);
		} catch (e) {
			error = (e as Error).message;
		}
	}

	async function copy() {
		try {
			await navigator.clipboard.writeText(url);
			copied = true;
			setTimeout(() => (copied = false), 2000);
		} catch {
			error = 'Could not copy: select the address and copy it by hand.';
		}
	}

	async function rotate() {
		confirming = false;
		await load('POST', '/api/webhooks/plex/rotate');
	}

	$effect(() => {
		load();
	});
</script>

<section class="mt-6 max-w-2xl card-sticker p-5">
	<h2 class="text-lg font-semibold">Plex webhook <span class="text-sm font-normal text-muted">(optional, Plex Pass)</span></h2>
	<p class="mt-1 text-sm text-muted">
		Keeps the audit fresh without full rescans: when Plex adds a movie, a show or an episode, Metadatarr
		rescans that item about 30 seconds later (events for one show are grouped). Paste this address in Plex,
		under <span class="font-medium">Settings → Webhooks</span>.
	</p>
	{#if info}
		<div class="mt-3 flex flex-wrap gap-2">
			<input readonly value={url} aria-label="Webhook address" onfocus={(e) => e.currentTarget.select()}
				class="min-w-0 flex-1 input-sticker px-3 py-1.5 font-mono text-xs" />
			<button class="btn-sticker px-3 py-1.5 text-sm" onclick={copy}>{copied ? 'Copied' : 'Copy'}</button>
		</div>
		<p class="mt-2 text-sm">
			<span class="font-medium">Last event:</span>
			{#if info.last_event && info.last_event_at}
				<span class="text-ok">{info.last_event}</span>
				<span class="text-muted">at {new Date(info.last_event_at).toLocaleString()}</span>
			{:else}
				<span class="text-muted">none received yet</span>
			{/if}
			{#if info.queued > 0}
				<span class="text-muted">· {info.queued} item{info.queued === 1 ? '' : 's'} waiting for a rescan</span>
			{/if}
			<button class="ml-1 text-link underline" onclick={() => load()}>Refresh</button>
		</p>
		<ul class="mt-3 list-disc pl-5 text-sm text-muted">
			<li>Plex must reach this address: if Metadatarr is behind <span class="font-mono">localhost</span> or
				another host only your browser knows, use one Plex can reach (e.g. the server's LAN address).</li>
			<li>The address contains a secret: anyone who has it can trigger rescans. Replace it if it leaks.</li>
			<li>Plex sends no webhook when artwork or text is edited by hand: scan the library again for those.</li>
			<li>Run a full scan of a library once before its webhooks are used.</li>
		</ul>
		<div class="mt-3">
			{#if confirming}
				<span class="text-sm">The current address will stop working.</span>
				<button class="ml-2 rounded-xl px-3 py-1.5 text-sm text-danger hover:bg-paper" onclick={rotate}>Replace it</button>
				<button class="rounded-xl px-3 py-1.5 text-sm hover:bg-paper" onclick={() => (confirming = false)}>Cancel</button>
			{:else}
				<button class="btn-sticker bg-card text-ink px-3 py-1.5 text-sm" onclick={() => (confirming = true)}>
					New secret
				</button>
			{/if}
		</div>
	{:else if !error}
		<p class="mt-3 text-sm text-muted">Loading…</p>
	{/if}
	{#if error}
		<p class="mt-3 text-sm text-danger">{error}</p>
	{/if}
</section>
