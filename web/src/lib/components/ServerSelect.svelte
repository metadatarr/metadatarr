<script lang="ts">
	import { api, type ServerInfo } from '#lib/api.ts';
	import { refreshSession } from '#lib/session.svelte.ts';

	let servers = $state<ServerInfo[] | null>(null);
	let loadError = $state<string | null>(null);
	let selecting = $state<string | null>(null);
	let selectError = $state<string | null>(null);

	async function load() {
		loadError = null;
		servers = null;
		try {
			servers = (await api<{ servers: ServerInfo[] }>('GET', '/api/plex/servers')).servers;
		} catch (e) {
			loadError = (e as Error).message;
		}
	}

	async function choose(id: string) {
		selecting = id;
		selectError = null;
		try {
			await api('PUT', '/api/plex/server', { server_id: id });
			await refreshSession();
		} catch (e) {
			selectError = (e as Error).message;
		} finally {
			selecting = null;
		}
	}

	$effect(() => {
		load();
	});
</script>

<div class="mx-auto mt-12 max-w-xl">
	<h1 class="text-2xl font-bold">Choose your Plex server</h1>
	<p class="mt-2 text-sm text-slate-400">
		Only servers owned by your account are listed. Metadatarr tests every connection and keeps the
		best one, preferring local over remote over relay. Your account becomes this instance's admin.
	</p>

	{#if loadError}
		<p class="mt-6 text-sm text-rose-400">{loadError}</p>
		<button class="mt-2 text-sm text-amber-400 underline" onclick={load}>Retry</button>
	{:else if servers === null}
		<p class="mt-6 text-slate-400">Loading servers…</p>
	{:else if servers.length === 0}
		<p class="mt-6 text-slate-300">
			No server owned by this account was found. Sign in with the account that owns your Plex Media
			Server.
		</p>
	{:else}
		<ul class="mt-6 space-y-3">
			{#each servers as s (s.id)}
				<li class="flex items-center justify-between rounded-lg border border-slate-800 p-4">
					<div>
						<div class="font-semibold">
							<span class={s.online ? 'text-emerald-400' : 'text-slate-500'}>●</span>
							{s.name}
						</div>
						<div class="text-xs text-slate-400">
							v{s.version} · {s.connections} connection{s.connections === 1 ? '' : 's'}
						</div>
					</div>
					<button
						class="rounded-lg bg-amber-500 px-3 py-1.5 text-sm font-semibold text-slate-950 hover:bg-amber-400 disabled:opacity-60"
						disabled={selecting !== null}
						onclick={() => choose(s.id)}
					>
						{selecting === s.id ? 'Testing connections…' : 'Use this server'}
					</button>
				</li>
			{/each}
		</ul>
	{/if}

	{#if selectError}
		<p class="mt-4 text-sm text-rose-400">{selectError}</p>
	{/if}
</div>
