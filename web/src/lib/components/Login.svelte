<script lang="ts">
	import { api, ApiError } from '#lib/api.ts';
	import { refreshSession } from '#lib/session.svelte.ts';

	let { setupRequired }: { setupRequired: boolean } = $props();

	let busy = $state(false);
	let error = $state<string | null>(null);
	let fallbackUrl = $state<string | null>(null);

	const POLL_MS = 2000;
	const TIMEOUT_MS = 10 * 60 * 1000;

	async function signIn() {
		error = null;
		fallbackUrl = null;
		busy = true;
		// Open the popup synchronously in the click handler so browsers allow it.
		const popup = window.open('', 'plex-auth', 'width=600,height=720');
		try {
			const { auth_url } = await api<{ auth_url: string }>('POST', '/api/auth/plex/start');
			if (popup) popup.location.href = auth_url;
			else fallbackUrl = auth_url;

			const deadline = Date.now() + TIMEOUT_MS;
			while (Date.now() < deadline) {
				await new Promise((r) => setTimeout(r, POLL_MS));
				const res = await api<{ status: string }>('POST', '/api/auth/plex/poll');
				if (res.status === 'ok') {
					popup?.close();
					await refreshSession();
					return;
				}
			}
			error = 'Sign-in timed out. Please try again.';
		} catch (e) {
			if (e instanceof ApiError && (e.status === 403 || e.status === 410)) error = e.message;
			else error = `Sign-in failed: ${(e as Error).message}`;
		} finally {
			popup?.close();
			busy = false;
		}
	}
</script>

<div class="mx-auto mt-16 max-w-md rounded-xl border border-slate-800 bg-slate-900 p-8 text-center">
	<h1 class="text-2xl font-bold">Welcome to Metadatarr</h1>
	<p class="mt-3 text-sm text-slate-400">
		{#if setupRequired}
			Sign in with the Plex account that owns your server to get started.
		{:else}
			Sign in with the Plex account that administers this Metadatarr.
		{/if}
	</p>

	<button
		class="mt-6 w-full rounded-lg bg-amber-500 px-4 py-2.5 font-semibold text-slate-950 hover:bg-amber-400 disabled:opacity-60"
		onclick={signIn}
		disabled={busy}
	>
		{busy ? 'Waiting for Plex…' : 'Sign in with Plex'}
	</button>

	{#if fallbackUrl}
		<p class="mt-4 text-sm text-slate-300">
			Your browser blocked the popup.
			<a class="text-amber-400 underline" href={fallbackUrl} target="_blank" rel="noopener">
				Open the Plex sign-in page
			</a>, then come back here.
		</p>
	{/if}
	{#if error}
		<p class="mt-4 text-sm text-rose-400">{error}</p>
	{/if}
</div>
