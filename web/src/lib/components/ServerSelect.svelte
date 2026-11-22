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
	<p class="mt-2 text-sm text-muted">
		Only servers owned by your account are listed. Metadatarr tests every connection and keeps the
		best one, preferring local over remote over relay. Your account becomes this instance's admin.
	</p>

	{#if loadError}
		<p class="mt-6 text-sm text-danger">{loadError}</p>
		<button class="mt-2 text-sm text-link underline" onclick={load}>Retry</button>
	{:else if servers === null}
		<p class="mt-6 text-muted">Loading servers…</p>
	{:else if servers.length === 0}
		<p class="mt-6 text-ink">
			No server owned by this account was found. Sign in with the account that owns your Plex Media
			Server.
		</p>
	{:else}
		<ul class="mt-6 space-y-3">
			{#each servers as s (s.id)}
				<li class="flex items-center justify-between card-sticker p-4">
					<div>
						<div class="font-semibold">
							<span class={s.online ? 'text-ok' : 'text-muted'}>●</span>
							{s.name}
						</div>
						<div class="text-xs text-muted">
							v{s.version} · {s.connections} connection{s.connections === 1 ? '' : 's'}
						</div>
					</div>
					<button
						class="btn-sticker px-3 py-1.5 text-sm"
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
		<p class="mt-4 text-sm text-danger">{selectError}</p>
	{/if}
</div>
