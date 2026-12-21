<script lang="ts">
	import { api, type ServerInfo } from '#lib/api.ts';
	import StatusChip from '#lib/components/StatusChip.svelte';
	import { refreshSession } from '#lib/session.svelte.ts';

	// The Plex servers of the signed-in account, to choose the one to audit.
	let { current, onchosen }: { current?: string; onchosen?: () => void } = $props();

	let servers = $state<ServerInfo[] | null>(null);
	let error = $state('');
	let choosing = $state('');

	async function load() {
		error = '';
		try {
			servers = (await api<{ servers: ServerInfo[] }>('GET', '/api/plex/servers')).servers;
		} catch (e) {
			error = (e as Error).message;
		}
	}
	load();

	async function choose(id: string) {
		choosing = id;
		error = '';
		try {
			await api('PUT', '/api/plex/server', { server_id: id });
			await refreshSession();
			onchosen?.();
		} catch (e) {
			error = (e as Error).message;
		} finally {
			choosing = '';
		}
	}
</script>

{#if servers?.length}
	<ul class="panel divide-y divide-line">
		{#each servers as s (s.id)}
			<li class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
				<div class="min-w-0 flex-1"><b class="font-semibold">{s.name}</b><p class="text-sm text-muted">Version {s.version}</p></div>
				<StatusChip tone={s.online ? 'ok' : 'neutral'} label={s.online ? 'Online' : 'Offline'} />
				{#if s.id === current}<span class="text-sm text-muted">In use</span>
				{:else}<button type="button" class="btn {current ? '' : 'btn-main'}" disabled={!!choosing} onclick={() => choose(s.id)}>{choosing === s.id ? 'Connecting…' : 'Use this server'}</button>{/if}
			</li>
		{/each}
	</ul>
{:else if servers}<p>This account owns no server. Sign in with the account that owns your Plex Media Server.</p>
{:else if !error}<p class="text-muted">Looking for your servers…</p>{/if}
{#if error}<p class="mt-3 text-danger" role="alert">{error}{#if !servers}. <button type="button" class="underline underline-offset-2" onclick={load}>Try again</button>{/if}</p>{/if}
