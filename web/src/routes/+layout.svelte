<script lang="ts">
	import '../app.css';
	import Login from '#lib/components/Login.svelte';
	import ServerSelect from '#lib/components/ServerSelect.svelte';
	import { logout, refreshSession, session } from '#lib/session.svelte.ts';

	let { children } = $props();

	$effect(() => {
		refreshSession();
	});
</script>

<div class="min-h-screen">
	<header class="flex items-center justify-between border-b border-slate-800 px-6 py-4">
		<div class="flex items-center gap-6">
			<a href="/" class="text-lg font-semibold tracking-tight">Metadatarr</a>
			{#if session.me?.authenticated && !session.me.setup_required}
				<nav class="flex gap-4 text-sm text-slate-300">
					<a href="/" class="hover:text-white">Libraries</a>
					<a href="/settings" class="hover:text-white">Settings</a>
				</nav>
			{/if}
		</div>
		{#if session.me?.authenticated}
			<div class="flex items-center gap-3 text-sm">
				{#if session.me.user?.thumb}
					<img src={session.me.user.thumb} alt="" class="h-7 w-7 rounded-full" />
				{/if}
				<span class="text-slate-300">{session.me.user?.username}</span>
				<button class="text-slate-400 hover:text-slate-200" onclick={logout}>Sign out</button>
			</div>
		{/if}
	</header>
	<main class="mx-auto max-w-5xl px-6 py-10">
		{#if session.error}
			<p class="text-rose-400">Backend unreachable: {session.error}</p>
		{:else if session.me === null}
			<p class="text-slate-400">Loading…</p>
		{:else if !session.me.authenticated}
			<Login setupRequired={session.me.setup_required} />
		{:else if session.me.setup_required}
			<ServerSelect />
		{:else}
			{@render children()}
		{/if}
	</main>
</div>
