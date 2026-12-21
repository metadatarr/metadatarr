<script lang="ts">
	import { page } from '$app/state';
	import { api, type WebhookInfo } from '#lib/api.ts';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { ago } from '#lib/time.ts';

	// The address Plex calls when it adds something, so that the item is rescanned.
	let info = $state<WebhookInfo | null>(null);
	let error = $state('');
	let copied = $state(false);
	let more = $state(page.url.hash === '#webhook');
	let replacing = $state(false);

	const url = $derived(info ? location.origin + info.path : '');

	async function load(method = 'GET', path = '/api/webhooks/plex') {
		error = '';
		try {
			info = await api<WebhookInfo>(method, path);
		} catch (e) {
			error = (e as Error).message;
		}
	}
	load();

	async function copy() {
		try {
			await navigator.clipboard.writeText(url);
			copied = true;
			setTimeout(() => (copied = false), 2000);
		} catch {
			more = true;
			error = 'The browser did not allow the copy: select the address and copy it by hand.';
		}
	}
	async function replace() {
		await load('POST', '/api/webhooks/plex/rotate');
		replacing = false;
	}
</script>

<section id="webhook" class="panel mt-4" aria-labelledby="webhook-title">
	<h2 id="webhook-title" class="border-b border-line px-4 py-2.5 text-base">Plex webhook</h2>
	<div class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
		<p class="min-w-0 flex-1 basis-52 text-sm text-muted">Rescans an item as soon as Plex adds it. Needs Plex Pass.</p>
		{#if info}
			{#if info.last_event_at}<StatusChip tone="ok" label="Last event {ago(info.last_event_at)}" title={info.last_event} />{:else}<StatusChip tone="neutral" label="No event yet" />{/if}
			<button type="button" class="btn" onclick={copy}>{copied ? 'Copied' : 'Copy address'}</button>
			<button type="button" class="btn" aria-expanded={more} onclick={() => (more = !more)}>{more ? 'Less' : 'How to set it up'}</button>
		{/if}
	</div>
	{#if info && more}
		<div class="border-t border-line px-4 py-3 text-sm">
			<input readonly value={url} aria-label="Webhook address" onfocus={(e) => e.currentTarget.select()} class="field w-full font-mono" />
			<ol class="mt-3 list-decimal space-y-1 pl-5">
				<li>Scan your libraries once here.</li>
				<li>In Plex, open Settings, then Webhooks, and paste the address.</li>
				<li>Add something to Plex: it is rescanned here about 30 seconds later.</li>
			</ol>
			<p class="mt-3 text-muted">Plex must be able to reach the address: use the server's address on your network rather than localhost. Plex sends nothing when a text or an image is edited by hand, so scan the library for those.</p>
			{#if info.queued}<p class="mt-2">{info.queued} item{info.queued === 1 ? '' : 's'} waiting for a rescan.</p>{/if}
			<div class="mt-3 flex flex-wrap items-center gap-2">
				{#if replacing}
					<span>The present address stops working in Plex.</span>
					<button type="button" class="btn btn-danger" onclick={replace}>Replace it</button>
					<button type="button" class="btn" onclick={() => (replacing = false)}>Keep it</button>
				{:else}
					<span class="text-muted">Anyone who has the address can start rescans.</span>
					<button type="button" class="btn" onclick={() => (replacing = true)}>New address…</button>
					<button type="button" class="btn" onclick={() => load()}>Refresh</button>
				{/if}
			</div>
		</div>
	{/if}
	{#if error}<p class="border-t border-line px-4 py-3 text-sm text-danger" role="alert">{error}</p>{/if}
</section>
